use super::change::{Change, Node};
use super::path::Seg;
use std::str::FromStr;
use yaml_edit::{AsYaml, Mapping, ScalarValue, Sequence, YamlBuilder, YamlFile, YamlNode};

enum Built {
    Scalar(ScalarValue),
    Mapping(Mapping),
    Sequence(Sequence),
}

impl Built {
    fn yaml(&self) -> &dyn AsYaml {
        match self {
            Self::Scalar(s) => s,
            Self::Mapping(m) => m,
            Self::Sequence(s) => s,
        }
    }
}

fn build(value: &Node, flow: bool) -> Built {
    Built::Scalar(match value {
        Node::Null => ScalarValue::null(),
        Node::Bool(b) => (*b).into(),
        Node::Int(i) => (*i).into(),
        Node::Float(f) => (*f).into(),
        Node::Text(s) if s.contains('\n') => ScalarValue::literal(s.as_str()),
        Node::Text(s) => ScalarValue::string(s.as_str()),
        Node::List(items) => {
            let seq = if flow {
                Sequence::new_flow()
            } else {
                Sequence::new()
            };
            for item in items {
                seq.push(build(item, flow).yaml());
            }
            return Built::Sequence(seq);
        }
        Node::Map(entries) => {
            let map = if flow {
                Mapping::new_flow()
            } else {
                Mapping::new()
            };
            for (key, item) in entries {
                map.set(key.as_str(), build(item, flow).yaml());
            }
            return Built::Mapping(map);
        }
    })
}

fn flow(node: &YamlNode) -> bool {
    node.as_mapping().is_some_and(Mapping::is_flow_style)
        || node.as_sequence().is_some_and(Sequence::is_flow_style)
}

fn index(seg: &Seg) -> Option<usize> {
    match seg {
        Seg::Index(i) => Some(*i),
        Seg::Key(_) => None,
    }
}

fn child(node: &YamlNode, seg: &Seg) -> Option<YamlNode> {
    if let (Some(map), Seg::Key(key)) = (node.as_mapping(), seg) {
        map.get(key.as_str())
    } else {
        node.as_sequence()?.get(index(seg)?)
    }
}

fn locate(root: &YamlNode, path: &[Seg]) -> Option<YamlNode> {
    path.iter()
        .try_fold(root.clone(), |node, seg| child(&node, seg))
}

fn set_list(seq: &Sequence, items: &[Node]) -> Option<()> {
    let old: Vec<_> = seq.values().collect();
    let in_flow = seq.is_flow_style();
    let same = |(old, new): (&YamlNode, &Node)| yaml_edit::yaml_eq(old, build(new, in_flow).yaml());
    let start = old.iter().zip(items).take_while(|pair| same(*pair)).count();
    let tail = old[start..]
        .iter()
        .rev()
        .zip(items[start..].iter().rev())
        .take_while(|pair| same(*pair))
        .count();
    let old_end = old.len() - tail;
    let new_end = items.len() - tail;
    let shared_end = old_end.min(new_end);
    for i in start..shared_end {
        if !same((&old[i], &items[i])) {
            seq.set(i, build(&items[i], in_flow || flow(&old[i])).yaml())
                .then_some(())?;
        }
    }
    for i in (shared_end..old_end).rev() {
        seq.remove(i)?;
    }
    for (i, value) in items[shared_end..new_end].iter().enumerate() {
        seq.insert(shared_end + i, build(value, in_flow).yaml());
    }
    Some(())
}

fn set(parent: &YamlNode, path: &[Seg], value: &Node) -> Option<()> {
    let (seg, rest) = path.split_first()?;
    let existing = child(parent, seg);
    if !rest.is_empty()
        && let Some(existing) = existing
    {
        return set(&existing, rest, value);
    }
    if rest.is_empty()
        && let (Some(seq), Node::List(items)) =
            (existing.as_ref().and_then(YamlNode::as_sequence), value)
    {
        return set_list(seq, items);
    }
    let in_flow = flow(parent) || existing.as_ref().is_some_and(flow);
    let mut replacement = build(value, in_flow);
    for seg in rest.iter().rev() {
        let Seg::Key(key) = seg else { return None };
        let map = if in_flow {
            Mapping::new_flow()
        } else {
            Mapping::new()
        };
        map.set(key.as_str(), replacement.yaml());
        replacement = Built::Mapping(map);
    }
    if let (Some(map), Seg::Key(key)) = (parent.as_mapping(), seg) {
        map.set(key.as_str(), replacement.yaml());
        Some(())
    } else {
        let seq = parent.as_sequence()?;
        let i = index(seg)?;
        if rest.is_empty() && i == seq.len() {
            seq.push(replacement.yaml());
            Some(())
        } else {
            seq.set(i, replacement.yaml()).then_some(())
        }
    }
}

pub fn edit(text: &str, change: &Change) -> Option<String> {
    let file = YamlFile::from_str(text).ok()?;
    if file.documents().nth(1).is_some() {
        return None;
    }
    let doc = file.ensure_document();
    let root = YamlNode::from_syntax(doc.value_node()?)?;
    match change {
        Change::Set { path, value } if path.segs().is_empty() => {
            let built = YamlBuilder::scalar(build(value, flow(&root)).yaml()).build();
            let old = root.as_node()?;
            let new = built.document()?.value_node()?;
            old.parent()?
                .splice_children(old.index()..old.index() + 1, [new.into()]);
        }
        Change::Set { path, value } => set(&root, path.segs(), value)?,
        Change::Remove { path } => {
            let (seg, path) = path.segs().split_last()?;
            let parent = locate(&root, path)?;
            if let (Some(map), Seg::Key(key)) = (parent.as_mapping(), seg) {
                map.remove(key.as_str())?;
            } else {
                parent.as_sequence()?.remove(index(seg)?)?;
            }
        }
        Change::Insert { path, index, value } => {
            if let Some(node) = locate(&root, path.segs()) {
                let seq = node.as_sequence()?;
                let built = build(value, seq.is_flow_style());
                match index {
                    Some(i) => seq.insert(*i, built.yaml()),
                    None => seq.push(built.yaml()),
                }
            } else {
                set(&root, path.segs(), &Node::List(vec![value.clone()]))?;
            }
        }
        Change::Rename { path, to } => {
            let (Seg::Key(key), parent) = path.segs().split_last()? else {
                return None;
            };
            let parent = locate(&root, parent)?;
            let map = parent.as_mapping()?;
            if to != key && map.contains_key(to.as_str()) {
                return None;
            }
            map.rename_key(key.as_str(), to.as_str()).then_some(())?;
        }
    }
    Some(file.to_string())
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::settings::change::{Format, apply};
    use crate::settings::path::KeyPath;

    const MEERKAT: &str = include_str!("../../../../../../config.example/meerkat/meerkat.yaml");
    const COUNCIL: &str = include_str!("../../../../../../config.example/council/council.yaml");
    const SEATS: &str = include_str!("../../../../../../config.example/council/seats.yaml");

    fn text(s: &str) -> Node {
        Node::Text(s.into())
    }
    fn list(items: &[&str]) -> Node {
        Node::List(items.iter().map(|s| text(s)).collect())
    }
    fn set(path: &str, value: Node) -> Change {
        Change::Set {
            path: KeyPath::parse(path),
            value,
        }
    }
    fn insert(path: &str, i: usize, value: Node) -> Change {
        Change::Insert {
            path: KeyPath::parse(path),
            index: Some(i),
            value,
        }
    }
    fn remove(path: &str) -> Change {
        Change::Remove {
            path: KeyPath::parse(path),
        }
    }
    #[track_caller]
    fn check(source: &str, change: Change, old: &str, new: &str) {
        assert_eq!(source.matches(old).count(), 1, "fixture fragment {old:?}");
        let result = apply(Format::Yaml, source, &change).unwrap();
        assert!(result.minimal, "fallback for {change:?}");
        assert_eq!(result.text, source.replacen(old, new, 1), "{change:?}");
    }

    #[test]
    fn meerkat_settings() {
        check(
            MEERKAT,
            set("refreshSeconds", Node::Int(45)),
            "refreshSeconds: 30",
            "refreshSeconds: 45",
        );
        check(
            MEERKAT,
            set("filters.humanOnly", Node::Bool(true)),
            "humanOnly: false",
            "humanOnly: true",
        );
        check(
            MEERKAT,
            set("targets.web.council", text("https://test.example/council")),
            "http://127.0.0.1:8088/council",
            "https://test.example/council",
        );
        check(
            MEERKAT,
            set("attention.newKey", Node::Int(7)),
            "rateLimitPercent: 10\n",
            "rateLimitPercent: 10\n  newKey: 7\n",
        );
        check(
            MEERKAT,
            Change::Rename {
                path: KeyPath::parse("config.readers.dispatch/"),
                to: "delivery/".into(),
            },
            "dispatch/: [dispatch]",
            "delivery/: [dispatch]",
        );
    }

    #[test]
    fn digest_lists() {
        check(
            MEERKAT,
            set("digest.foldTools", list(&["read", "grep", "glob", "find"])),
            "    - glob\n",
            "    - glob\n    - find\n",
        );
        check(
            MEERKAT,
            insert("digest.keepTools", 2, text("meerkat_find")),
            "    - meerkat_ruling\n",
            "    - meerkat_find\n    - meerkat_ruling\n",
        );
        check(
            MEERKAT,
            remove("digest.keepTools[2]"),
            "    - meerkat_ruling\n",
            "",
        );
    }

    #[test]
    fn council_settings() {
        check(
            COUNCIL,
            set("agenda.first", Node::Int(3)),
            "{ prefix: D, first: 1 }",
            "{ prefix: D, first: 3 }",
        );
        check(
            COUNCIL,
            set("resume", text("{{.Ref}}")),
            "resume: fork",
            "resume: '{{.Ref}}'",
        );
        check(
            COUNCIL,
            set("implIssue.title", text("{{.Ref}}")),
            "title: \"{{.Row.Deliver.Title}}\"",
            "title: '{{.Ref}}'",
        );
        check(
            COUNCIL,
            set("archive", text("done")),
            "archive: null",
            "archive: done",
        );
    }

    #[test]
    fn reply_literal_chomping() {
        for (body, expected) in [
            ("first\nsecond", "|-\n    first\n    second\n"),
            ("first\nsecond\n", "|\n    first\n    second\n"),
            ("first\nsecond\n\n", "|+\n    first\n    second\n\n"),
        ] {
            check(
                COUNCIL,
                set("reply.body", text(body)),
                "|\n    议题 {{.Ref}}（议程 {{.Agenda}}）已定案。\n\n    {{.Text}}\n\n    {{.Table}}\n",
                expected,
            );
        }
    }

    #[test]
    fn council_seats() {
        check(
            SEATS,
            set("seats[2].rights", list(&["vote", "veto", "arbitrate"])),
            "[vote, veto]",
            "[vote, veto, arbitrate]",
        );
        let seat = Node::Map(vec![
            ("id".into(), text("NewSeat")),
            ("rights".into(), list(&["vote"])),
        ]);
        check(
            SEATS,
            insert("seats", 2, seat),
            "  - id: Argon\n",
            "  - id: NewSeat\n    rights:\n    - vote\n  - id: Argon\n",
        );
        check(
            SEATS,
            remove("seats[1]"),
            "  - id: ClaudeHigh\n    prompt: omp/prompts/ClaudeHigh.md\n    tools: [read, grep, glob]\n    model: futureppo-pool/minimax-m3.1-flash\n    rights: [vote]\n",
            "",
        );
    }

    #[test]
    fn string_spellings_remain_strings() {
        for s in [
            "yes", "no", "on", "null", "~", "1.0", "010", "", " x", "x ", "a: b", "a #b", "{{x}}",
            "-x", "?x", ":x", ",x", "[x", "]x", "{x", "}x", "#x", "&x", "*x", "!x", "|x", ">x",
            "'x", "\"x", "%x", "@x", "`x",
        ] {
            let result =
                apply(Format::Yaml, "value: old # note\n", &set("value", text(s))).unwrap();
            assert!(
                result.minimal
                    && (result.text.starts_with("value: '")
                        || result.text.starts_with("value: \"")),
                "{s:?}: {result:?}"
            );
            assert!(result.text.ends_with(" # note\n"));
            assert_eq!(
                serde_yaml_ng::from_str::<serde_yaml_ng::Value>(&result.text).unwrap()["value"]
                    .as_str(),
                Some(s)
            );
        }
    }

    #[test]
    fn edit_collection_entries() {
        check(
            "items: [ 'read',  grep ] # tools\n",
            set("items", list(&["read", "grep", "find"])),
            "grep ]",
            "grep,  find ]",
        );
        check(
            "items:\n  - 'read' # keep\n  - grep\n",
            set("items", list(&["read", "grep", "find"])),
            "  - grep\n",
            "  - grep\n  - find\n",
        );
        check(
            "---\nold # keep\n",
            set("", Node::Bool(true)),
            "old",
            "true",
        );
        check(
            "items: [read, grep]\n",
            insert("items", 1, text("find")),
            "[read, grep]",
            "[read, find, grep]",
        );
        check(
            "items: [read, grep]\n",
            set("items[1]", text("find")),
            "[read, grep]",
            "[read, find]",
        );
        check(
            "a: 1 # keep\nb: 2 # remove\nc: 3\n",
            remove("b"),
            "b: 2 # remove\n",
            "",
        );
        check(
            "a: 1\n",
            set("missing.parent.child", Node::Float(1.0)),
            "a: 1\n",
            "a: 1\nmissing:\n  parent:\n    child: 1.0\n",
        );
    }
}
