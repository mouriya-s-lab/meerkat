use super::{
    change::{Change, EditError, Node, node_of},
    path::{KeyPath, Seg},
};
use crate::{config::Reader, views::ProblemView};
use serde::{Deserialize, Serialize};
use serde_yaml_ng::Value;
use ts_rs::TS;

#[derive(Debug, Clone, PartialEq)]
pub struct FileSpec {
    pub sections: Vec<SectionSpec>,
}
#[derive(Debug, Clone, PartialEq)]
pub struct SectionSpec {
    pub id: &'static str,
    pub fields: Vec<FieldSpec>,
}
#[derive(Debug, Clone, PartialEq)]
pub struct FieldSpec {
    pub path: KeyPath,
    pub label: &'static str,
    pub spec: Spec,
    pub excludes: Option<&'static str>,
}
#[derive(Debug, Clone, PartialEq)]
pub enum Spec {
    Toggle,
    Number {
        min: Option<f64>,
        max: Option<f64>,
        step: f64,
        integer: bool,
    },
    Text {
        mono: bool,
    },
    Multiline {
        language: &'static str,
    },
    Select {
        options: Vec<&'static str>,
    },
    Chips,
    Flags {
        options: Vec<&'static str>,
    },
    Color,
    Swatches {
        tokens: Vec<&'static str>,
        light: KeyPath,
        dark: KeyPath,
    },
    Group {
        fields: Vec<FieldSpec>,
    },
    Table {
        columns: Vec<FieldSpec>,
        template: Node,
    },
    Map {
        columns: Vec<FieldSpec>,
        template: Node,
    },
    Cards {
        keyed: bool,
        title: Option<KeyPath>,
        fields: Vec<FieldSpec>,
        template: Node,
        collapsible: bool,
    },
}

impl FieldSpec {
    pub fn label(mut self, label: &'static str) -> Self {
        self.label = label;
        self
    }

    pub fn excludes(mut self, sibling: &'static str) -> Self {
        self.excludes = Some(sibling);
        self
    }
}
fn field(path: &'static str, spec: Spec) -> FieldSpec {
    FieldSpec {
        path: KeyPath::parse(path),
        label: path.rsplit('.').next().unwrap_or(path),
        spec,
        excludes: None,
    }
}
pub fn section(id: &'static str, fields: Vec<FieldSpec>) -> SectionSpec {
    SectionSpec { id, fields }
}
pub fn toggle(path: &'static str) -> FieldSpec {
    field(path, Spec::Toggle)
}
pub fn number(
    path: &'static str,
    min: Option<f64>,
    max: Option<f64>,
    step: f64,
    integer: bool,
) -> FieldSpec {
    field(
        path,
        Spec::Number {
            min,
            max,
            step,
            integer,
        },
    )
}
pub fn text(path: &'static str, mono: bool) -> FieldSpec {
    field(path, Spec::Text { mono })
}
pub fn multiline(path: &'static str, language: &'static str) -> FieldSpec {
    field(path, Spec::Multiline { language })
}
pub fn select(path: &'static str, options: &[&'static str]) -> FieldSpec {
    field(
        path,
        Spec::Select {
            options: options.to_vec(),
        },
    )
}
pub fn chips(path: &'static str) -> FieldSpec {
    field(path, Spec::Chips)
}
pub fn flags(path: &'static str, options: &[&'static str]) -> FieldSpec {
    field(
        path,
        Spec::Flags {
            options: options.to_vec(),
        },
    )
}
pub fn color(path: &'static str) -> FieldSpec {
    field(path, Spec::Color)
}
pub fn swatches(path: &'static str, tokens: &[&'static str], light: &str, dark: &str) -> FieldSpec {
    field(
        path,
        Spec::Swatches {
            tokens: tokens.to_vec(),
            light: KeyPath::parse(light),
            dark: KeyPath::parse(dark),
        },
    )
}
pub fn group(path: &'static str, fields: Vec<FieldSpec>) -> FieldSpec {
    field(path, Spec::Group { fields })
}
pub fn table(path: &'static str, columns: Vec<FieldSpec>, template: Node) -> FieldSpec {
    field(path, Spec::Table { columns, template })
}
pub fn map(path: &'static str, columns: Vec<FieldSpec>, template: Node) -> FieldSpec {
    field(path, Spec::Map { columns, template })
}
pub fn cards(
    path: &'static str,
    keyed: bool,
    title: Option<&str>,
    fields: Vec<FieldSpec>,
    template: Node,
    collapsible: bool,
) -> FieldSpec {
    field(
        path,
        Spec::Cards {
            keyed,
            title: title.map(KeyPath::parse),
            fields,
            template,
            collapsible,
        },
    )
}
#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct SettingsSection {
    pub id: String,
    pub fields: Vec<SettingsField>,
}
#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct SettingsField {
    pub path: String,
    pub label: String,
    pub present: bool,
    pub control: SettingsControl,
    pub issues: Vec<SettingsIssue>,
}
#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(tag = "kind", rename_all = "camelCase")]
pub enum SettingsControl {
    Toggle {
        value: Option<bool>,
    },
    Number {
        value: Option<f64>,
        min: Option<f64>,
        max: Option<f64>,
        step: f64,
        integer: bool,
    },
    Text {
        value: Option<String>,
        mono: bool,
    },
    Multiline {
        value: Option<String>,
        language: String,
    },
    Select {
        value: Option<String>,
        options: Vec<String>,
    },
    Chips {
        values: Vec<String>,
    },
    Flags {
        options: Vec<String>,
        selected: Vec<String>,
    },
    Color {
        value: Option<String>,
    },
    Swatches {
        rows: Vec<SettingsSwatchRow>,
    },
    Group {
        fields: Vec<SettingsField>,
    },
    Table {
        columns: Vec<SettingsColumn>,
        rows: Vec<SettingsRow>,
    },
    Cards {
        items: Vec<SettingsCard>,
        collapsible: bool,
    },
    Key {
        value: String,
    },
    Unsupported {
        yaml: String,
    },
}
#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct SettingsSwatchRow {
    pub token: String,
    pub light: SettingsField,
    pub dark: SettingsField,
}
#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct SettingsColumn {
    pub label: String,
}
#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct SettingsRow {
    pub path: String,
    pub cells: Vec<SettingsField>,
}
#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct SettingsCard {
    pub path: String,
    pub title: String,
    pub fields: Vec<SettingsField>,
}
#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct SettingsIssue {
    pub reader: SettingsReader,
    pub file: String,
    pub key: String,
    pub message: ProblemView,
}
#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub enum SettingsReader {
    Council,
    Guardians,
    Meerkat,
    Dispatch,
}
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, TS)]
#[serde(tag = "kind", rename_all = "camelCase")]
pub enum SettingsEdit {
    Set { path: String, value: SettingsScalar },
    SetList { path: String, values: Vec<String> },
    Rename { path: String, to: String },
    Add { path: String },
    Remove { path: String },
}
#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, TS)]
#[serde(tag = "kind", rename_all = "camelCase")]
pub enum SettingsScalar {
    Bool { value: bool },
    Number { value: f64 },
    Text { value: String },
    Null,
}

impl From<Reader> for SettingsReader {
    fn from(reader: Reader) -> Self {
        match reader {
            Reader::Council => Self::Council,
            Reader::Guardians => Self::Guardians,
            Reader::Meerkat => Self::Meerkat,
            Reader::Dispatch => Self::Dispatch,
        }
    }
}
crate::js_out!(
    SettingsSection,
    SettingsField,
    SettingsControl,
    SettingsSwatchRow,
    SettingsColumn,
    SettingsRow,
    SettingsCard,
    SettingsIssue,
    SettingsReader
);
crate::js_serde!(SettingsEdit, SettingsScalar);

use SettingsControl as Control;

fn at<'a>(doc: Option<&'a Value>, path: &KeyPath) -> Option<&'a Value> {
    path.segs().iter().try_fold(doc?, |value, seg| match seg {
        Seg::Key(k) => value.get(k.as_str()),
        Seg::Index(i) => value.get(*i),
    })
}

fn output(path: &KeyPath, label: &str, present: bool, control: Control) -> SettingsField {
    SettingsField {
        path: path.to_string(),
        label: label.into(),
        present,
        control,
        issues: Vec::new(),
    }
}

fn unsupported(value: &Value) -> Control {
    Control::Unsupported {
        yaml: serde_yaml_ng::to_string(value).unwrap_or_else(|_| format!("{value:?}")),
    }
}

fn words(options: &[&str]) -> Vec<String> {
    options.iter().map(|s| (*s).into()).collect()
}

fn scalar_text(value: &Value) -> Option<String> {
    match value {
        Value::String(s) => Some(s.clone()),
        Value::Number(n) => Some(n.to_string()),
        Value::Bool(b) => Some(b.to_string()),
        Value::Null => Some("null".into()),
        Value::Mapping(_) | Value::Sequence(_) | Value::Tagged(_) => None,
    }
}

fn render_fields(fields: &[FieldSpec], base: &KeyPath, doc: Option<&Value>) -> Vec<SettingsField> {
    fields
        .iter()
        .map(|f| render(&f.spec, &base.join(&f.path), f.label, at(doc, &f.path)))
        .collect()
}

fn render(spec: &Spec, path: &KeyPath, label: &str, value: Option<&Value>) -> SettingsField {
    let value = value.filter(|v| {
        !(v.is_null()
            && matches!(
                spec,
                Spec::Group { .. }
                    | Spec::Map { .. }
                    | Spec::Table { .. }
                    | Spec::Cards { .. }
                    | Spec::Chips
                    | Spec::Flags { .. }
            ))
    });
    let control = control(spec, path, value)
        .unwrap_or_else(|| unsupported(value.expect("shape mismatch requires a value")));
    output(path, label, value.is_some(), control)
}

fn collection<T>(
    value: Option<&Value>,
    path: &KeyPath,
    keyed: bool,
    mut item: impl FnMut(KeyPath, Option<&str>, usize, &Value) -> Option<T>,
) -> Option<Vec<T>> {
    let Some(v) = value else {
        return Some(Vec::new());
    };
    if keyed {
        v.as_mapping()?
            .iter()
            .enumerate()
            .map(|(i, (key, v))| {
                let k = key.as_str()?;
                item(path.key(k), Some(k), i, v)
            })
            .collect()
    } else {
        v.as_sequence()?
            .iter()
            .enumerate()
            .map(|(i, v)| item(path.index(i), None, i, v))
            .collect()
    }
}

fn item_fields(
    fields: &[FieldSpec],
    path: &KeyPath,
    key: Option<&str>,
    v: &Value,
) -> Vec<SettingsField> {
    let mut cells = Vec::with_capacity(fields.len() + usize::from(key.is_some()));
    if let Some(k) = key {
        cells.push(output(path, "key", true, Control::Key { value: k.into() }));
    }
    cells.extend(
        fields
            .iter()
            .map(|f| render(&f.spec, &path.join(&f.path), f.label, at(Some(v), &f.path))),
    );
    cells
}

fn control(spec: &Spec, path: &KeyPath, value: Option<&Value>) -> Option<Control> {
    let string = || match value {
        None | Some(Value::Null) => Some(None),
        Some(v) => Some(Some(v.as_str()?.into())),
    };
    let list = || match value {
        None => Some(Vec::new()),
        Some(v) => v
            .as_sequence()?
            .iter()
            .map(|v| v.as_str().map(str::to_owned))
            .collect(),
    };
    Some(match spec {
        Spec::Toggle => Control::Toggle {
            value: match value {
                None => None,
                Some(v) => Some(v.as_bool()?),
            },
        },
        Spec::Number {
            min,
            max,
            step,
            integer,
        } => Control::Number {
            value: match value {
                None => None,
                Some(v) => Some(v.as_f64()?),
            },
            min: *min,
            max: *max,
            step: *step,
            integer: *integer,
        },
        Spec::Text { mono } => Control::Text {
            value: string()?,
            mono: *mono,
        },
        Spec::Multiline { language } => Control::Multiline {
            value: string()?,
            language: (*language).into(),
        },
        Spec::Select { options } => Control::Select {
            value: string()?,
            options: words(options),
        },
        Spec::Color => Control::Color { value: string()? },
        Spec::Chips => Control::Chips { values: list()? },
        Spec::Flags { options } => Control::Flags {
            options: words(options),
            selected: list()?,
        },
        Spec::Group { fields } => {
            if let Some(v) = value {
                v.as_mapping()?;
            }
            Control::Group {
                fields: render_fields(fields, path, value),
            }
        }
        Spec::Swatches {
            tokens,
            light,
            dark,
        } => {
            if let Some(v) = value {
                v.as_mapping()?;
            }
            let swatch = |side: &KeyPath, token: &str| {
                let rel = side.key(token);
                render(&Spec::Color, &path.join(&rel), token, at(value, &rel))
            };
            Control::Swatches {
                rows: tokens
                    .iter()
                    .map(|&token| SettingsSwatchRow {
                        token: token.into(),
                        light: swatch(light, token),
                        dark: swatch(dark, token),
                    })
                    .collect(),
            }
        }
        Spec::Table { columns, .. } | Spec::Map { columns, .. } => {
            let keyed = matches!(spec, Spec::Map { .. });
            let rows = collection(value, path, keyed, |p, key, _, v| {
                if !keyed || columns.iter().all(|c| !c.path.segs().is_empty()) {
                    v.as_mapping()?;
                }
                Some(SettingsRow {
                    cells: item_fields(columns, &p, key, v),
                    path: p.to_string(),
                })
            })?;
            let columns = keyed
                .then_some("key")
                .into_iter()
                .chain(columns.iter().map(|f| f.label))
                .map(|label| SettingsColumn {
                    label: label.into(),
                })
                .collect();
            Control::Table { columns, rows }
        }
        Spec::Cards {
            keyed,
            title,
            fields,
            collapsible,
            ..
        } => {
            let items = collection(value, path, *keyed, |p, key, i, v| {
                v.as_mapping()?;
                Some(SettingsCard {
                    path: p.to_string(),
                    title: key
                        .map(str::to_owned)
                        .or_else(|| scalar_text(at(Some(v), title.as_ref()?)?))
                        .unwrap_or_else(|| (i + 1).to_string()),
                    fields: item_fields(fields, &p, key, v),
                })
            })?;
            Control::Cards {
                items,
                collapsible: *collapsible,
            }
        }
    })
}

fn mapping_fields(
    doc: &Value,
    path: &KeyPath,
    include: impl Fn(&str) -> bool,
) -> Option<Vec<SettingsField>> {
    let mut result = Vec::new();
    for (k, v) in doc.as_mapping()? {
        let k = k.as_str()?;
        if include(k) {
            result.push(derived(v, &path.key(k), k));
        }
    }
    Some(result)
}

fn derived(v: &Value, path: &KeyPath, label: &str) -> SettingsField {
    let control = match v {
        Value::Null => Control::Text {
            value: None,
            mono: false,
        },
        Value::Bool(b) => Control::Toggle { value: Some(*b) },
        Value::Number(n) => Control::Number {
            value: n.as_f64(),
            min: None,
            max: None,
            step: if n.is_f64() { 0.1 } else { 1.0 },
            integer: !n.is_f64(),
        },
        Value::String(s) if s.contains(['\n', '\r']) => Control::Multiline {
            value: Some(s.clone()),
            language: "text".into(),
        },
        Value::String(s) => Control::Text {
            value: Some(s.clone()),
            mono: false,
        },
        Value::Mapping(_) => mapping_fields(v, path, |_| true)
            .map_or_else(|| unsupported(v), |fields| Control::Group { fields }),
        Value::Sequence(items) if !items.is_empty() && items.iter().all(Value::is_mapping) => {
            let cards = items
                .iter()
                .enumerate()
                .map(|(i, v)| {
                    let p = path.index(i);
                    Some(SettingsCard {
                        path: p.to_string(),
                        title: ["id", "name", "repo", "guardian"]
                            .iter()
                            .find_map(|k| scalar_text(v.get(*k)?))
                            .unwrap_or_else(|| (i + 1).to_string()),
                        fields: mapping_fields(v, &p, |_| true)?,
                    })
                })
                .collect::<Option<Vec<_>>>();
            cards.map_or_else(
                || unsupported(v),
                |items| Control::Cards {
                    items,
                    collapsible: true,
                },
            )
        }
        Value::Sequence(items) => items
            .iter()
            .map(scalar_text)
            .collect::<Option<Vec<_>>>()
            .map_or_else(|| unsupported(v), |values| Control::Chips { values }),
        Value::Tagged(_) => unsupported(v),
    };
    output(path, label, true, control)
}

fn other(doc: &Value, include: impl Fn(&str) -> bool) -> SettingsSection {
    let root = KeyPath::root();
    let fields =
        mapping_fields(doc, &root, include).unwrap_or_else(|| vec![derived(doc, &root, "")]);
    SettingsSection {
        id: "other".into(),
        fields,
    }
}

pub fn derive(doc: &Value) -> Vec<SettingsSection> {
    vec![other(doc, |_| true)]
}

fn models(f: &FieldSpec, key: &str) -> bool {
    match f.path.segs().first() {
        Some(Seg::Key(k)) => k == key,
        Some(Seg::Index(_)) => false,
        None => match &f.spec {
            Spec::Group { fields } => fields.iter().any(|child| models(child, key)),
            Spec::Swatches {
                light,
                dark,
                tokens,
            } => [light, dark].iter().any(|p| match p.segs().first() {
                Some(Seg::Key(k)) => k == key,
                Some(Seg::Index(_)) => false,
                None => tokens.contains(&key),
            }),
            Spec::Table { .. }
            | Spec::Map { .. }
            | Spec::Cards { .. }
            | Spec::Toggle
            | Spec::Number { .. }
            | Spec::Text { .. }
            | Spec::Multiline { .. }
            | Spec::Select { .. }
            | Spec::Chips
            | Spec::Flags { .. }
            | Spec::Color => true,
        },
    }
}

pub fn build(spec: &FileSpec, doc: &Value) -> Vec<SettingsSection> {
    let root = KeyPath::root();
    let mut sections: Vec<_> = spec
        .sections
        .iter()
        .map(|s| SettingsSection {
            id: s.id.into(),
            fields: render_fields(&s.fields, &root, Some(doc)),
        })
        .collect();
    if doc.is_mapping()
        || !spec
            .sections
            .iter()
            .flat_map(|s| &s.fields)
            .any(|f| f.path == root)
    {
        let rest = other(doc, |k| {
            !spec
                .sections
                .iter()
                .flat_map(|s| &s.fields)
                .any(|f| models(f, k))
        });
        if !rest.fields.is_empty() {
            sections.push(rest);
        }
    }
    sections
}

type IssueTarget<'a> = ((usize, bool), &'a mut Vec<SettingsIssue>);

fn target<'a>(f: &'a mut SettingsField, key: &KeyPath, best: &mut Option<IssueTarget<'a>>) {
    let path = KeyPath::parse(&f.path);
    if !path.covers(key) {
        return;
    }
    let rank = (path.segs().len(), !matches!(f.control, Control::Key { .. }));
    if best.as_ref().is_none_or(|(current, _)| rank >= *current) {
        *best = Some((rank, &mut f.issues));
    }
    let mut child = |f| target(f, key, best);
    match &mut f.control {
        Control::Group { fields } => fields.iter_mut().for_each(child),
        Control::Table { rows, .. } => rows.iter_mut().flat_map(|r| &mut r.cells).for_each(child),
        Control::Cards { items, .. } => {
            items.iter_mut().flat_map(|c| &mut c.fields).for_each(child)
        }
        Control::Swatches { rows } => {
            for r in rows {
                child(&mut r.light);
                child(&mut r.dark);
            }
        }
        Control::Toggle { .. }
        | Control::Number { .. }
        | Control::Text { .. }
        | Control::Multiline { .. }
        | Control::Select { .. }
        | Control::Chips { .. }
        | Control::Flags { .. }
        | Control::Color { .. }
        | Control::Key { .. }
        | Control::Unsupported { .. } => (),
    }
}

pub fn attach(sections: &mut [SettingsSection], issues: Vec<SettingsIssue>) -> Vec<SettingsIssue> {
    let mut rest = Vec::new();
    for issue in issues {
        let key = KeyPath::parse(&issue.key);
        let mut best = None;
        for f in sections.iter_mut().flat_map(|s| &mut s.fields) {
            target(f, &key, &mut best);
        }
        if let Some((_, dest)) = best {
            dest.push(issue);
        } else {
            rest.push(issue);
        }
    }
    rest
}

fn lookup<'a>(fields: &'a [FieldSpec], path: &[Seg]) -> Option<&'a FieldSpec> {
    fields.iter().find_map(|f| {
        let rest = path.strip_prefix(f.path.segs())?;
        let children = match &f.spec {
            Spec::Group { fields } => lookup(fields, rest),
            Spec::Map { columns, .. }
            | Spec::Cards {
                keyed: true,
                fields: columns,
                ..
            } => match rest.split_first() {
                Some((Seg::Key(_), tail)) => lookup(columns, tail),
                _ => None,
            },
            Spec::Table { columns, .. }
            | Spec::Cards {
                keyed: false,
                fields: columns,
                ..
            } => match rest.split_first() {
                Some((Seg::Index(_), tail)) => lookup(columns, tail),
                _ => None,
            },
            Spec::Toggle
            | Spec::Number { .. }
            | Spec::Text { .. }
            | Spec::Multiline { .. }
            | Spec::Select { .. }
            | Spec::Chips
            | Spec::Flags { .. }
            | Spec::Color
            | Spec::Swatches { .. } => None,
        };
        children.or_else(|| rest.is_empty().then_some(f))
    })
}

pub fn excluded_by(spec: Option<&FileSpec>, doc: &Value, edit: &SettingsEdit) -> Option<Change> {
    let (path, filled) = match edit {
        SettingsEdit::Set { path, value } => (
            path,
            match value {
                SettingsScalar::Null => false,
                SettingsScalar::Text { value } => !value.is_empty(),
                SettingsScalar::Bool { .. } | SettingsScalar::Number { .. } => true,
            },
        ),
        SettingsEdit::SetList { path, values } => (path, !values.is_empty()),
        SettingsEdit::Rename { .. } | SettingsEdit::Add { .. } | SettingsEdit::Remove { .. } => return None,
    };
    let path = KeyPath::parse(path);
    let sibling = spec?
        .sections
        .iter()
        .find_map(|s| lookup(&s.fields, path.segs()))?
        .excludes?;
    let (parent, _) = path.parent()?;
    let sibling = parent.key(sibling);
    (filled && at(Some(doc), &sibling).is_some()).then_some(Change::Remove { path: sibling })
}

fn blank(node: &mut Node) {
    match node {
        Node::Null => (),
        Node::Text(s) => s.clear(),
        Node::Int(n) => *n = 0,
        Node::Float(n) => *n = 0.0,
        Node::Bool(b) => *b = false,
        Node::Map(entries) => entries.iter_mut().for_each(|(_, n)| blank(n)),
        Node::List(items) => items.iter_mut().for_each(blank),
    }
}

fn add(spec: Option<&Spec>, doc: Option<&Value>, path: KeyPath) -> Result<Change, EditError> {
    let (keyed, value) = match spec {
        Some(Spec::Table { template, .. }) => (false, template.clone()),
        Some(Spec::Map { template, .. }) => (true, template.clone()),
        Some(Spec::Cards {
            keyed, template, ..
        }) => (*keyed, template.clone()),
        Some(
            Spec::Group { .. }
            | Spec::Number { .. }
            | Spec::Toggle
            | Spec::Color
            | Spec::Text { .. }
            | Spec::Multiline { .. }
            | Spec::Select { .. }
            | Spec::Chips
            | Spec::Flags { .. }
            | Spec::Swatches { .. },
        )
        | None => match doc {
            Some(Value::Sequence(items)) => {
                let mut node = items.last().map_or(Node::Null, node_of);
                blank(&mut node);
                (false, node)
            }
            Some(Value::Mapping(_)) => (true, Node::Null),
            None => return Err(EditError::Missing(path)),
            Some(v) => {
                return Err(EditError::Shape {
                    path,
                    found: serde_yaml_ng::to_string(v).unwrap_or_default(),
                });
            }
        },
    };
    Ok(if keyed {
        let mut k = "new".to_owned();
        let mut i = 2;
        while doc.is_some_and(|v| v.get(&k).is_some()) {
            k = format!("new-{i}");
            i += 1;
        }
        Change::Set {
            path: path.key(&k),
            value,
        }
    } else {
        Change::Insert {
            path,
            index: None,
            value,
        }
    })
}

pub fn change_of(
    spec: Option<&FileSpec>,
    doc: &Value,
    edit: &SettingsEdit,
) -> Result<Change, EditError> {
    let describe = |p: &KeyPath| {
        spec?
            .sections
            .iter()
            .find_map(|s| lookup(&s.fields, p.segs()))
            .map(|f| &f.spec)
    };
    Ok(match edit {
        SettingsEdit::Set { path, value } => {
            let path = KeyPath::parse(path);
            let value = match value {
                SettingsScalar::Bool { value } => Node::Bool(*value),
                SettingsScalar::Text { value } => Node::Text(value.clone()),
                SettingsScalar::Null => Node::Null,
                SettingsScalar::Number { value } => {
                    let integer =
                        matches!(describe(&path), Some(Spec::Number { integer: true, .. }))
                            || (value.fract() == 0.0
                                && at(Some(doc), &path).is_some_and(|v| v.is_i64() || v.is_u64()));
                    if integer {
                        Node::Int(*value as i64)
                    } else {
                        Node::Float(*value)
                    }
                }
            };
            Change::Set { path, value }
        }
        SettingsEdit::SetList { path, values } => Change::Set {
            path: KeyPath::parse(path),
            value: Node::List(values.iter().cloned().map(Node::Text).collect()),
        },
        SettingsEdit::Remove { path } => Change::Remove {
            path: KeyPath::parse(path),
        },
        SettingsEdit::Rename { path, to } => Change::Rename {
            path: KeyPath::parse(path),
            to: to.clone(),
        },
        SettingsEdit::Add { path } => {
            let path = KeyPath::parse(path);
            return add(describe(&path), at(Some(doc), &path), path);
        }
    })
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::settings::change::{Format, apply};

    const CONSOLE: &str = include_str!("../../../../../../config.example/meerkat/meerkat.yaml");
    const COUNCIL: &str = include_str!("../../../../../../config.example/council/council.yaml");
    const SEATS: &str = include_str!("../../../../../../config.example/council/seats.yaml");
    fn yaml(s: &str) -> Value {
        serde_yaml_ng::from_str(s).unwrap()
    }
    fn described(fields: Vec<FieldSpec>) -> FileSpec {
        FileSpec {
            sections: vec![section("example", fields)],
        }
    }
    fn console_spec() -> FileSpec {
        described(vec![
            toggle("filters.hideDecided"),
            number("refreshSeconds", Some(5.0), None, 1.0, true),
            select("appearance", &["system", "light", "dark"]),
            map(
                "config.readers",
                vec![flags("", &["council", "guardians", "meerkat", "dispatch"]).label("readers")],
                Node::List(vec![]),
            ),
            chips("digest.keepTools"),
        ])
    }
    fn get<'a>(fields: &'a [SettingsField], path: &str) -> &'a SettingsField {
        fields
            .iter()
            .find(|f| f.path == path)
            .unwrap_or_else(|| panic!("missing {path}"))
    }
    fn children(field: &SettingsField) -> &[SettingsField] {
        let Control::Group { fields } = &field.control else {
            panic!("expected group at {}", field.path)
        };
        fields
    }
    fn rows(field: &SettingsField) -> &[SettingsRow] {
        let Control::Table { rows, .. } = &field.control else {
            panic!("expected table at {}", field.path)
        };
        rows
    }
    fn issue(key: &str) -> SettingsIssue {
        SettingsIssue {
            reader: SettingsReader::Council,
            file: "example.yaml".into(),
            key: key.into(),
            message: ProblemView::UnknownToken,
        }
    }

    #[test]
    fn build_console_keeps_uncovered_top_level_keys() {
        let sections = build(&console_spec(), &yaml(CONSOLE));
        let f = &sections[0].fields;
        let toggle = get(f, "filters.hideDecided");
        assert!(toggle.present);
        assert_eq!(toggle.label, "hideDecided");
        assert_eq!(toggle.control, Control::Toggle { value: Some(true) });
        assert_eq!(
            get(f, "refreshSeconds").control,
            Control::Number {
                value: Some(30.0),
                min: Some(5.0),
                max: None,
                step: 1.0,
                integer: true
            }
        );
        assert_eq!(
            get(f, "appearance").control,
            Control::Select {
                value: Some("system".into()),
                options: words(&["system", "light", "dark"])
            }
        );
        assert!(
            matches!(&get(f, "digest.keepTools").control, Control::Chips { values } if values.first().unwrap() == "meerkat_draft")
        );
        let r = &rows(get(f, "config.readers"))[0];
        assert_eq!(r.path, "config.readers.council/");
        assert_eq!(r.cells[0].path, r.path);
        assert_eq!(
            r.cells[0].control,
            Control::Key {
                value: "council/".into()
            }
        );
        assert_eq!(r.cells[1].path, r.path);
        assert_eq!(r.cells[1].label, "readers");
        assert!(
            matches!(&r.cells[1].control, Control::Flags { selected, options } if selected == &["council"] && options.contains(&"guardians".into()))
        );
        assert_eq!(sections[1].id, "other");
        assert_eq!(
            sections[1]
                .fields
                .iter()
                .map(|f| f.path.as_str())
                .collect::<Vec<_>>(),
            ["targets", "attention"]
        );
    }

    #[test]
    fn null_archive_renders_as_an_absent_descriptor_group() {
        let spec = described(vec![group("archive", vec![text("repo", true)])]);
        let sections = build(&spec, &yaml(COUNCIL));
        let archive = get(&sections[0].fields, "archive");
        assert!(!archive.present);
        let repo = get(children(archive), "archive.repo");
        assert!(!repo.present);
        assert_eq!(
            repo.control,
            Control::Text {
                value: None,
                mono: true
            }
        );
    }
    #[test]
    fn derive_council_field_shapes() {
        let sections = derive(&yaml(COUNCIL));
        let f = &sections[0].fields;
        let agenda = children(get(f, "agenda"));
        assert!(
            matches!(&get(agenda, "agenda.prefix").control, Control::Text { value: Some(s), .. } if s == "D")
        );
        assert!(matches!(
            get(agenda, "agenda.first").control,
            Control::Number {
                value: Some(1.0),
                integer: true,
                ..
            }
        ));
        assert!(
            matches!(&get(children(get(f, "implIssue")), "implIssue.body").control, Control::Multiline { value: Some(s), language } if language == "text" && s.contains('\n'))
        );
        let archive = get(f, "archive");
        assert!(archive.present);
        assert!(matches!(archive.control, Control::Text { value: None, .. }));
        assert!(matches!(
            get(children(get(f, "launchLink")), "launchLink.frontend").control,
            Control::Group { .. }
        ));
    }

    #[test]
    fn attach_chooses_deepest_field_across_controls() {
        let mut sections = derive(&yaml(CONSOLE));
        let spec = described(vec![cards(
            "seats",
            false,
            Some("id"),
            vec![flags("rights", &["vote", "veto"])],
            Node::Map(vec![]),
            true,
        )]);
        sections.extend(build(&spec, &yaml(SEATS)));
        let rest = attach(
            &mut sections,
            vec![
                issue("targets.web.council"),
                issue("seats[2].rights[1]"),
                issue("unknown"),
            ],
        );
        assert_eq!(rest, [issue("unknown")]);
        let targets = children(get(&sections[0].fields, "targets"));
        let web = children(get(targets, "targets.web"));
        assert_eq!(
            get(web, "targets.web.council").issues,
            [issue("targets.web.council")]
        );
        let Control::Cards { items, .. } = &get(&sections[1].fields, "seats").control else {
            panic!()
        };
        assert_eq!(
            (items[2].path.as_str(), items[2].title.as_str()),
            ("seats[2]", "Argon")
        );
        assert_eq!(
            get(&items[2].fields, "seats[2].rights").issues,
            [issue("seats[2].rights[1]")]
        );
    }

    fn edit(spec: Option<&FileSpec>, text: &str, e: SettingsEdit) -> String {
        let change = change_of(spec, &yaml(text), &e).unwrap();
        apply(Format::Yaml, text, &change).unwrap().text
    }

    #[test]
    fn edits_round_trip_through_apply_and_build() {
        let spec = console_spec();
        let mut source = CONSOLE.to_owned();
        for e in [
            SettingsEdit::Set {
                path: "refreshSeconds".into(),
                value: SettingsScalar::Number { value: 42.0 },
            },
            SettingsEdit::SetList {
                path: "config.readers.council/".into(),
                values: words(&["dispatch", "meerkat"]),
            },
            SettingsEdit::Rename {
                path: "config.readers.council/".into(),
                to: "my.key".into(),
            },
            SettingsEdit::Add {
                path: "config.readers".into(),
            },
            SettingsEdit::Add {
                path: "config.readers".into(),
            },
            SettingsEdit::Remove {
                path: "config.readers.new".into(),
            },
        ] {
            source = edit(Some(&spec), &source, e);
        }
        let doc = yaml(&source);
        assert_eq!(doc["refreshSeconds"].as_i64(), Some(42));
        assert_eq!(doc["targets"], yaml(CONSOLE)["targets"]);
        let sections = build(&spec, &doc);
        assert!(matches!(
            get(&sections[0].fields, "refreshSeconds").control,
            Control::Number {
                value: Some(42.0),
                ..
            }
        ));
        let rows = rows(get(&sections[0].fields, "config.readers"));
        assert_eq!(rows[0].path, r#"config.readers["my.key"]"#);
        assert_eq!(
            rows[0].cells[0].control,
            Control::Key {
                value: "my.key".into()
            }
        );
        assert!(
            matches!(&rows[0].cells[1].control, Control::Flags { selected, .. } if selected == &["dispatch", "meerkat"])
        );
        assert!(!rows.iter().any(|r| r.path == "config.readers.new"));
        assert!(rows.iter().any(|r| r.path == "config.readers.new-2" && matches!(&r.cells[1].control, Control::Flags { selected, .. } if selected.is_empty())));
    }

    #[test]
    fn nested_item_descriptors_supply_integer_and_template() {
        let spec = described(vec![cards(
            "cards",
            true,
            None,
            vec![table(
                "rows",
                vec![map(
                    "counts",
                    vec![number("", None, None, 1.0, true)],
                    Node::Int(17),
                )],
                Node::Map(vec![]),
            )],
            Node::Map(vec![]),
            false,
        )]);
        let source = "cards: { one: {rows: [{counts: {before: 2.5}}]} }\n";
        let changed = edit(
            Some(&spec),
            source,
            SettingsEdit::Set {
                path: "cards.one.rows[0].counts.before".into(),
                value: SettingsScalar::Number { value: 3.0 },
            },
        );
        let changed = edit(
            Some(&spec),
            &changed,
            SettingsEdit::Add {
                path: "cards.one.rows[0].counts".into(),
            },
        );
        assert_eq!(
            yaml(&changed)["cards"]["one"]["rows"][0]["counts"],
            yaml("{before: 3, new: 17}")
        );
        let sections = build(&spec, &yaml(&changed));
        let Control::Cards { items, .. } = &sections[0].fields[0].control else {
            panic!()
        };
        assert_eq!(items[0].fields[0].path, "cards.one");
        assert_eq!(
            items[0].fields[0].control,
            Control::Key {
                value: "one".into()
            }
        );
        let new = edit(
            None,
            "items: [{id: a, n: 3, opts: [true]}]",
            SettingsEdit::Add {
                path: "items".into(),
            },
        );
        assert_eq!(
            yaml(&new)["items"][1],
            yaml("{id: '', n: 0, opts: [false]}")
        );
    }

    #[test]
    fn swatches_and_value_cells_receive_their_own_issues() {
        let spec = described(vec![
            swatches("palette", &["a.b"], "light", "dark"),
            map("readers", vec![flags("", &["web"])], Node::List(vec![])),
        ]);
        let mut sections = build(
            &spec,
            &yaml("palette: {dark: {a.b: '#000000'}}\nreaders: {some: [web]}"),
        );
        let dark = r#"palette.dark["a.b"]"#;
        assert!(attach(&mut sections, vec![issue(dark), issue("readers.some[0]")]).is_empty());
        let Control::Swatches { rows: swatches } = &sections[0].fields[0].control else {
            panic!()
        };
        assert_eq!(swatches[0].dark.issues, [issue(dark)]);
        assert!(!swatches[0].light.present);
        assert_eq!(swatches[0].light.control, Control::Color { value: None });
        let cells = &rows(&sections[0].fields[1])[0].cells;
        assert!(cells[0].issues.is_empty());
        assert_eq!(cells[1].issues, [issue("readers.some[0]")]);
    }
}
