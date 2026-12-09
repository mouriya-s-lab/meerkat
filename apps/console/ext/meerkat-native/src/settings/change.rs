use super::path::{KeyPath, Seg};
use serde_yaml_ng::{Mapping, Value};

#[derive(Debug, Clone, PartialEq)]
pub enum Node {
    Null,
    Bool(bool),
    Int(i64),
    Float(f64),
    Text(String),
    List(Vec<Node>),
    Map(Vec<(String, Node)>),
}

#[derive(Debug, Clone, PartialEq)]
pub enum Change {
    Set {
        path: KeyPath,
        value: Node,
    },
    Remove {
        path: KeyPath,
    },
    Insert {
        path: KeyPath,
        index: Option<usize>,
        value: Node,
    },
    Rename {
        path: KeyPath,
        to: String,
    },
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Format {
    Yaml,
    Json,
    Text,
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Applied {
    pub text: String,
    pub minimal: bool,
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub enum EditError {
    Parse(String),
    Missing(KeyPath),
    Shape { path: KeyPath, found: String },
    Exists { path: KeyPath },
    NotStructured,
}

pub fn node_of(value: &Value) -> Node {
    match value {
        Value::Null => Node::Null,
        Value::Bool(b) => Node::Bool(*b),
        Value::Number(n) => n
            .as_i64()
            .map(Node::Int)
            .unwrap_or_else(|| Node::Float(n.as_f64().unwrap())),
        Value::String(s) => Node::Text(s.clone()),
        Value::Sequence(items) => Node::List(items.iter().map(node_of).collect()),
        Value::Mapping(map) => Node::Map(
            map.iter()
                .map(|(k, v)| {
                    (
                        match k {
                            Value::String(s) => s.clone(),
                            key => serde_yaml_ng::to_string(key).unwrap().trim_end().to_owned(),
                        },
                        node_of(v),
                    )
                })
                .collect(),
        ),
        Value::Tagged(tag) => node_of(&tag.value),
    }
}

pub fn value_of(node: &Node) -> Value {
    match node {
        Node::Null => Value::Null,
        Node::Bool(b) => Value::Bool(*b),
        Node::Int(i) => Value::Number((*i).into()),
        Node::Float(f) => Value::Number((*f).into()),
        Node::Text(s) => Value::String(s.clone()),
        Node::List(items) => Value::Sequence(items.iter().map(value_of).collect()),
        Node::Map(map) => Value::Mapping(
            map.iter()
                .map(|(k, v)| (Value::String(k.clone()), value_of(v)))
                .collect(),
        ),
    }
}

pub fn parse_doc(format: Format, text: &str) -> Result<Value, String> {
    match format {
        Format::Text => return Err("not a structured document".into()),
        Format::Yaml if text.trim().is_empty() => return Ok(Value::Mapping(Mapping::new())),
        Format::Yaml => {}
        Format::Json => {
            serde_json::from_str::<serde::de::IgnoredAny>(text).map_err(|e| e.to_string())?;
        }
    }
    serde_yaml_ng::from_str(text).map_err(|e| e.to_string())
}

pub fn apply(format: Format, text: &str, change: &Change) -> Result<Applied, EditError> {
    if format == Format::Text {
        return Err(EditError::NotStructured);
    }
    let mut expected = parse_doc(format, text).map_err(EditError::Parse)?;
    apply_value(&mut expected, change)?;
    let minimal = match format {
        Format::Json => super::json::edit(text, change),
        Format::Yaml => super::yaml::edit(text, change),
        Format::Text => return Err(EditError::NotStructured),
    };
    if let Some(text) = minimal
        && parse_doc(format, &text).is_ok_and(|v| v == expected)
    {
        return Ok(Applied {
            text,
            minimal: true,
        });
    }
    let text = match format {
        Format::Json => {
            let mut text = serde_json::to_string_pretty(&expected)
                .map_err(|e| EditError::Parse(e.to_string()))?;
            text.push('\n');
            text
        }
        Format::Yaml => {
            serde_yaml_ng::to_string(&expected).map_err(|e| EditError::Parse(e.to_string()))?
        }
        Format::Text => return Err(EditError::NotStructured),
    };
    Ok(Applied {
        text,
        minimal: false,
    })
}

fn shape(value: &Value, path: &[Seg]) -> EditError {
    let kind = match value {
        Value::Null => "null",
        Value::Bool(_) => "boolean",
        Value::Number(_) => "number",
        Value::String(_) => "string",
        Value::Sequence(_) => "sequence",
        Value::Mapping(_) => "mapping",
        Value::Tagged(_) => "tagged value",
    };
    EditError::Shape {
        path: KeyPath(path.to_vec()),
        found: kind.into(),
    }
}

pub fn apply_value(value: &mut Value, change: &Change) -> Result<(), EditError> {
    let path = match change {
        Change::Set { path, .. }
        | Change::Remove { path }
        | Change::Insert { path, .. }
        | Change::Rename { path, .. } => path,
    };
    mutate(value, change, path, 0)
}

fn mutate(
    current: &mut Value,
    change: &Change,
    path: &KeyPath,
    depth: usize,
) -> Result<(), EditError> {
    if current.is_null() {
        let container = match (path.segs().get(depth), change) {
            (Some(Seg::Key(_)), Change::Set { .. } | Change::Insert { .. }) => {
                Some(Value::Mapping(Mapping::new()))
            }
            (None, Change::Insert { .. }) => Some(Value::Sequence(Vec::new())),
            _ => None,
        };
        if let Some(mut fresh) = container {
            mutate(&mut fresh, change, path, depth)?;
            *current = fresh;
            return Ok(());
        }
    }
    let Some(seg) = path.segs().get(depth) else {
        match change {
            Change::Set { value, .. } => *current = value_of(value),
            Change::Insert { index, value, .. } => {
                let Value::Sequence(items) = current else {
                    return Err(shape(current, path.segs()));
                };
                let i = index.unwrap_or(items.len());
                if i > items.len() {
                    return Err(EditError::Missing(path.index(i)));
                }
                items.insert(i, value_of(value));
            }
            Change::Remove { .. } | Change::Rename { .. } => {
                return Err(EditError::Missing(path.clone()));
            }
        }
        return Ok(());
    };
    let next = depth + 1;
    let last = next == path.segs().len();
    let missing = || EditError::Missing(KeyPath(path.segs()[..next].to_vec()));
    match seg {
        Seg::Key(key) => {
            let Value::Mapping(map) = current else {
                return Err(shape(current, &path.segs()[..depth]));
            };
            if last {
                match change {
                    Change::Remove { .. } => {
                        return map
                            .shift_remove(key.as_str())
                            .map(|_| ())
                            .ok_or_else(missing);
                    }
                    Change::Rename { to, .. } => {
                        if !map.contains_key(key.as_str()) {
                            return Err(missing());
                        }
                        if map.contains_key(to.as_str()) {
                            return Err(EditError::Exists {
                                path: KeyPath(path.segs()[..depth].to_vec()).key(to),
                            });
                        }
                        let entries = std::mem::take(map);
                        for (k, v) in entries {
                            map.insert(
                                if k.as_str() == Some(key) {
                                    Value::String(to.clone())
                                } else {
                                    k
                                },
                                v,
                            );
                        }
                        return Ok(());
                    }
                    Change::Set { .. } | Change::Insert { .. } => {}
                }
            }
            if let Some(child) = map.get_mut(key.as_str()) {
                return mutate(child, change, path, next);
            }
            let mut child = match change {
                Change::Remove { .. } | Change::Rename { .. } => return Err(missing()),
                Change::Insert { .. } if last => Value::Sequence(Vec::new()),
                Change::Set { .. } | Change::Insert { .. } => Value::Mapping(Mapping::new()),
            };
            mutate(&mut child, change, path, next)?;
            map.insert(Value::String(key.clone()), child);
        }
        Seg::Index(i) => {
            let Value::Sequence(items) = current else {
                return Err(shape(current, &path.segs()[..depth]));
            };
            if last
                && let Change::Set { value, .. } = change
                && *i == items.len()
            {
                items.push(value_of(value));
                return Ok(());
            }
            if *i >= items.len() {
                return Err(match change {
                    Change::Set { .. } => shape(current, &path.segs()[..next]),
                    Change::Insert { .. } | Change::Remove { .. } | Change::Rename { .. } => {
                        missing()
                    }
                });
            }
            if last {
                match change {
                    Change::Remove { .. } => {
                        items.remove(*i);
                        return Ok(());
                    }
                    Change::Rename { .. } => return Err(shape(current, &path.segs()[..depth])),
                    Change::Set { .. } | Change::Insert { .. } => {}
                }
            }
            mutate(&mut items[*i], change, path, next)?;
        }
    }
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;
    fn path(s: &str) -> KeyPath {
        KeyPath::parse(s)
    }
    fn set(s: &str, value: Node) -> Change {
        Change::Set {
            path: path(s),
            value,
        }
    }
    fn remove(s: &str) -> Change {
        Change::Remove { path: path(s) }
    }
    fn insert(s: &str, i: Option<usize>, v: i64) -> Change {
        Change::Insert {
            path: path(s),
            index: i,
            value: Node::Int(v),
        }
    }
    fn rename(s: &str, to: &str) -> Change {
        Change::Rename {
            path: path(s),
            to: to.into(),
        }
    }

    #[test]
    fn set_builds_mappings_and_appends_at_len() {
        let mut v = parse_doc(Format::Yaml, " \n").unwrap();
        apply_value(&mut v, &set("a.b", Node::List(vec![]))).unwrap();
        apply_value(&mut v, &set("a.b[0]", Node::Float(1.0))).unwrap();
        assert_eq!(serde_json::to_string(&v).unwrap(), r#"{"a":{"b":[1.0]}}"#);
        apply_value(&mut v, &set("a.b[0]", Node::Int(2))).unwrap();
        assert_eq!(node_of(&v["a"]["b"][0]), Node::Int(2));
    }
    #[test]
    fn insert_and_remove_sequence_items_and_keys() {
        let mut v = parse_doc(Format::Yaml, "{before: true, after: null}").unwrap();
        apply_value(&mut v, &insert("list", None, 2)).unwrap();
        apply_value(&mut v, &insert("list", Some(0), 1)).unwrap();
        apply_value(&mut v, &remove("list[1]")).unwrap();
        apply_value(&mut v, &remove("before")).unwrap();
        assert_eq!(
            serde_json::to_string(&v).unwrap(),
            r#"{"after":null,"list":[1]}"#
        );
    }
    #[test]
    fn rename_preserves_entry_order() {
        let mut v = parse_doc(Format::Json, r#"{"z":0,"x":1,"c":2}"#).unwrap();
        apply_value(&mut v, &rename("x", "a")).unwrap();
        assert_eq!(serde_json::to_string(&v).unwrap(), r#"{"z":0,"a":1,"c":2}"#);
    }
    #[test]
    fn invalid_changes_report_typed_errors_without_mutation() {
        let original = parse_doc(Format::Yaml, "{a: false, b: [1]}").unwrap();
        let mut v = original.clone();
        for change in [
            set("a.key", Node::Null),
            set("b.key", Node::Null),
            set("b[2]", Node::Null),
            set("[0]", Node::Null),
            insert("a", None, 1),
        ] {
            assert!(matches!(
                apply_value(&mut v, &change),
                Err(EditError::Shape { .. })
            ));
        }
        for change in [
            remove("b[1]"),
            remove("x"),
            rename("x", "z"),
            insert("absent.list", Some(1), 2),
        ] {
            assert!(matches!(
                apply_value(&mut v, &change),
                Err(EditError::Missing(_))
            ));
        }
        assert_eq!(
            apply_value(&mut v, &rename("a", "b")),
            Err(EditError::Exists { path: path("b") })
        );
        assert_eq!(v, original);
        assert_eq!(
            apply(Format::Text, "plain", &remove("x")),
            Err(EditError::NotStructured)
        );
    }
    #[test]
    fn null_containers_are_created_on_write() {
        let mut doc = parse_doc(Format::Yaml, "archive: null\nitems: null\n").unwrap();
        apply_value(&mut doc, &set("archive.decisions", Node::Bool(true))).unwrap();
        apply_value(&mut doc, &insert("items", None, 7)).unwrap();
        assert_eq!(
            doc,
            parse_doc(Format::Yaml, "archive: {decisions: true}\nitems: [7]\n").unwrap()
        );
    }
    #[test]
    fn editing_through_yaml_alias_falls_back() {
        let applied = apply(
            Format::Yaml,
            "base: &base {n: 1}\ncopy: *base\n",
            &set("copy.n", Node::Int(2)),
        )
        .unwrap();
        assert!(!applied.minimal);
        assert_eq!(
            parse_doc(Format::Yaml, &applied.text).unwrap(),
            parse_doc(Format::Yaml, "base: {n: 1}\ncopy: {n: 2}\n").unwrap()
        );
    }
}
