use super::change::{Change, Node, value_of};
use super::path::Seg;
use serde::de::{DeserializeOwned, IgnoredAny};
use std::ops::Range;

type Span = Range<usize>;

struct Entry {
    key: Option<(String, Span)>,
    value: Span,
}

impl Entry {
    fn start(&self) -> usize {
        self.key
            .as_ref()
            .map_or(self.value.start, |(_, span)| span.start)
    }
}

fn token<T: DeserializeOwned>(text: &str, start: usize) -> Option<(T, usize)> {
    let mut stream = serde_json::Deserializer::from_str(&text[start..]).into_iter::<T>();
    let value = stream.next()?.ok()?;
    Some((value, start + stream.byte_offset()))
}

fn skip(text: &str, pos: usize) -> usize {
    pos + text.as_bytes()[pos..]
        .iter()
        .take_while(|b| b.is_ascii_whitespace())
        .count()
}

fn entries(text: &str, start: usize) -> Option<Vec<Entry>> {
    let close = match text.as_bytes()[start] {
        b'{' => b'}',
        b'[' => b']',
        _ => return None,
    };
    let mut pos = skip(text, start + 1);
    let mut entries = Vec::new();
    while text.as_bytes()[pos] != close {
        let key = if close == b'}' {
            let (key, end) = token::<String>(text, pos)?;
            let span = pos..end;
            pos = skip(text, skip(text, end) + 1);
            Some((key, span))
        } else {
            None
        };
        let (_, end) = token::<IgnoredAny>(text, pos)?;
        entries.push(Entry {
            key,
            value: pos..end,
        });
        pos = skip(text, end);
        if text.as_bytes()[pos] == b',' {
            pos = skip(text, pos + 1);
        }
    }
    Some(entries)
}

fn locate(entries: &[Entry], seg: &Seg) -> Option<usize> {
    match seg {
        Seg::Key(name) => entries
            .iter()
            .position(|e| e.key.as_ref().is_some_and(|(key, _)| key == name)),
        Seg::Index(i) => entries.get(*i).filter(|e| e.key.is_none()).map(|_| *i),
    }
}

fn descend(text: &str, mut start: usize, path: &[Seg]) -> Option<usize> {
    for seg in path {
        let items = entries(text, start)?;
        start = items[locate(&items, seg)?].value.start;
    }
    Some(start)
}

fn splice(text: &str, span: Span, replacement: &str) -> String {
    let mut out = String::with_capacity(text.len() - span.len() + replacement.len());
    out.push_str(&text[..span.start]);
    out.push_str(replacement);
    out.push_str(&text[span.end..]);
    out
}

fn compact(value: &Node) -> Option<String> {
    serde_json::to_string(&value_of(value)).ok()
}

fn insert(
    text: &str,
    start: usize,
    items: &[Entry],
    index: usize,
    fragment: String,
) -> Option<String> {
    if index > items.len() {
        return None;
    }
    let Some(last) = items.last() else {
        let at = start + 1;
        let space = &text[at..skip(text, at)];
        let fragment = if space.contains('\n') {
            format!("{space}  {fragment}")
        } else {
            fragment
        };
        return Some(splice(text, at..at, &fragment));
    };
    let sibling = items.get(index).unwrap_or(last);
    let before = &text[..sibling.start()];
    let line = before.rsplit('\n').next()?;
    let indent = &line[..line.len() - line.trim_start_matches([' ', '\t']).len()];
    let object = text.as_bytes()[start] == b'{';
    let grouped =
        items.len() > 1 && !text[items[items.len() - 2].value.end..last.start()].contains('\n');
    let newline = if before[..before.len() - line.len()].ends_with("\r\n") {
        "\r\n"
    } else {
        "\n"
    };
    let separator = if object && !grouped || !object && line == indent {
        format!(",{newline}{indent}")
    } else {
        ", ".into()
    };
    let (at, fragment) = if index == items.len() {
        (last.value.end, format!("{separator}{fragment}"))
    } else {
        (sibling.start(), format!("{fragment}{separator}"))
    };
    Some(splice(text, at..at, &fragment))
}

pub fn edit(text: &str, change: &Change) -> Option<String> {
    serde_json::from_str::<IgnoredAny>(text).ok()?;
    let root = skip(text, 0);
    let path = match change {
        Change::Set { path, value } if path.segs().is_empty() => {
            return Some(splice(text, root..text.trim_end().len(), &compact(value)?));
        }
        Change::Set { path, .. } | Change::Remove { path } | Change::Rename { path, .. } => path,
        Change::Insert { path, index, value } => {
            let start = descend(text, root, path.segs())?;
            if text.as_bytes()[start] != b'[' {
                return None;
            }
            let items = entries(text, start)?;
            return insert(
                text,
                start,
                &items,
                index.unwrap_or(items.len()),
                compact(value)?,
            );
        }
    };
    let (seg, parent) = path.segs().split_last()?;
    let start = descend(text, root, parent)?;
    let items = entries(text, start)?;
    let pos = locate(&items, seg);
    match change {
        Change::Set { value, .. } => {
            let fragment = compact(value)?;
            if let Some(i) = pos {
                return Some(splice(text, items[i].value.clone(), &fragment));
            }
            let Seg::Key(key) = seg else {
                return None;
            };
            if text.as_bytes()[start] != b'{' {
                return None;
            }
            insert(
                text,
                start,
                &items,
                items.len(),
                format!("{}: {fragment}", serde_json::to_string(key).ok()?),
            )
        }
        Change::Remove { .. } => {
            let i = pos?;
            let item = &items[i];
            let span = if let Some(next) = items.get(i + 1) {
                item.start()..next.start()
            } else if i > 0 {
                items[i - 1].value.end..item.value.end
            } else {
                item.start()..item.value.end
            };
            Some(splice(text, span, ""))
        }
        Change::Rename { to, .. } => {
            if items
                .iter()
                .any(|e| e.key.as_ref().is_some_and(|(key, _)| key == to))
            {
                return None;
            }
            let (_, span) = items[pos?].key.as_ref()?;
            Some(splice(text, span.clone(), &serde_json::to_string(to).ok()?))
        }
        Change::Insert { .. } => unreachable!(),
    }
}

#[cfg(test)]
mod tests {
    use super::super::change::{EditError, Format, apply};
    use super::super::path::KeyPath;
    use super::*;
    const THEME: &str = include_str!("../../tests/fixtures/config/meerkat/theme.json");
    fn set(path: &str, value: Node) -> Change {
        Change::Set {
            path: KeyPath::parse(path),
            value,
        }
    }
    fn minimal(text: &str, change: Change) -> String {
        let applied = apply(Format::Json, text, &change).unwrap();
        assert!(applied.minimal);
        applied.text
    }
    #[test]
    fn theme_set_changes_only_light_fail_value() {
        let actual = minimal(
            THEME,
            set("cssVars.light.fail", Node::Text("#123456".into())),
        );
        assert_eq!(
            actual,
            THEME.replace(r##""fail": "#d93036""##, r##""fail": "#123456""##)
        );
        assert_ne!(actual, THEME);
    }
    #[test]
    fn missing_tokens_follow_neighbor_layout() {
        let light = minimal(THEME, set("cssVars.light.extra", Node::Int(1)));
        assert_eq!(
            light,
            THEME.replace(
                r##""canvas-dot": "#e4e4e7""##,
                "\"canvas-dot\": \"#e4e4e7\",\n      \"extra\": 1"
            )
        );
        let inline = r#"{"z": true, "k": 3}"#;
        assert_eq!(
            minimal(inline, set("extra", Node::Int(1))),
            r#"{"z": true, "k": 3, "extra": 1}"#
        );
    }
    #[test]
    fn rename_and_remove_preserve_other_tokens() {
        let input = r#"{ "é\"" : 1.0e0, "other":2 }"#;
        let renamed = minimal(
            input,
            Change::Rename {
                path: KeyPath::root().key("é\""),
                to: "x\\y".into(),
            },
        );
        assert_eq!(renamed, r#"{ "x\\y" : 1.0e0, "other":2 }"#);
        assert_eq!(
            minimal(
                &renamed,
                Change::Remove {
                    path: KeyPath::parse("other")
                }
            ),
            r#"{ "x\\y" : 1.0e0 }"#
        );
    }
    #[test]
    fn array_edits_preserve_neighbors() {
        let path = KeyPath::root();
        let edited = minimal(
            "[1, 2.0]",
            Change::Insert {
                path: path.clone(),
                index: Some(0),
                value: Node::Int(3),
            },
        );
        assert_eq!(edited, "[3, 1, 2.0]");
        assert_eq!(
            minimal(
                &edited,
                Change::Remove {
                    path: path.index(0)
                }
            ),
            "[1, 2.0]"
        );
        assert_eq!(
            minimal("[1, 2.0]", set("[0]", Node::Text("line\nend".into()))),
            r#"["line\nend", 2.0]"#
        );
    }
    #[test]
    fn malformed_json_is_not_edited() {
        let change = set("x", Node::Null);
        for text in ["{x: 1}", r#"{"x":0,}"#, r#"{"x":0} extra"#] {
            assert!(matches!(
                apply(Format::Json, text, &change),
                Err(EditError::Parse(_))
            ));
            assert_eq!(edit(text, &change), None);
        }
    }
    #[test]
    fn missing_parent_fallback_keeps_original_order() {
        let applied = apply(
            Format::Json,
            r#"{"z":1,"b":2}"#,
            &set("a.x", Node::Bool(true)),
        )
        .unwrap();
        assert!(!applied.minimal);
        assert_eq!(
            applied.text,
            "{\n  \"z\": 1,\n  \"b\": 2,\n  \"a\": {\n    \"x\": true\n  }\n}\n"
        );
    }
}
