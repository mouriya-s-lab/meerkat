use crate::config::theme::{ColorToken, FontToken, LengthToken, THEME_FILE};
use crate::settings::form::{FileSpec, group, section, swatches, text};

pub fn spec(path: &str) -> Option<FileSpec> {
    if path != THEME_FILE {
        return None;
    }
    let mut surface = Vec::new();
    let mut ink = Vec::new();
    let mut status = Vec::new();
    let mut diff = Vec::new();
    let mut dag = Vec::new();
    for name in ColorToken::ALL.map(ColorToken::name) {
        let family = name.split('-').next().unwrap();
        let tokens = match (name, family) {
            ("border-strong", _) | (_, "ink") => &mut ink,
            (_, "fail" | "warn" | "ok" | "run" | "wait" | "done" | "human") => &mut status,
            (_, "diff") => &mut diff,
            ("canvas-dot", _) => &mut dag,
            _ => &mut surface,
        };
        tokens.push(name);
    }
    let palette = |id, tokens: &[&'static str]| {
        section(
            id,
            vec![swatches("", tokens, "cssVars.light", "cssVars.dark").label(id)],
        )
    };
    let editors = |id, fields| section(id, vec![group("cssVars.theme", fields).label(id)]);
    let fonts = FontToken::ALL.map(|t| text(t.name(), true));
    let (dag_layout, lengths) = LengthToken::ALL
        .into_iter()
        .map(|t| text(t.name(), true))
        .partition(|field| field.label.starts_with("dag-"));
    Some(FileSpec {
        sections: vec![
            palette("surface", &surface),
            palette("ink", &ink),
            palette("status", &status),
            palette("diff", &diff),
            palette("dag", &dag),
            editors("fonts", fonts.into()),
            editors("lengths", lengths),
            editors("dagLayout", dag_layout),
        ],
    })
}

pub fn template(_path: &str) -> Option<&'static str> {
    None
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::settings::change::{Format, apply, parse_doc};
    use crate::settings::form::{SettingsControl, SettingsEdit, SettingsScalar, build, change_of};
    use std::collections::BTreeMap;

    const EXAMPLE: &str = include_str!("../../../../../../../config.example/meerkat/theme.json");

    #[test]
    fn example_renders_every_token_exactly_once() {
        let doc = parse_doc(Format::Json, EXAMPLE).unwrap();
        let sections = build(&spec(THEME_FILE).unwrap(), &doc);
        let mut locations = BTreeMap::new();
        for section in &sections {
            assert_ne!(section.id, "other");
            for field in &section.fields {
                match &field.control {
                    SettingsControl::Swatches { rows } => {
                        for row in rows {
                            let name = row.token.as_str();
                            assert!(
                                locations.insert(name, section.id.as_str()).is_none(),
                                "duplicate {name}"
                            );
                            for (mode, cell) in [("light", &row.light), ("dark", &row.dark)] {
                                assert_eq!(cell.path, format!("cssVars.{mode}.{name}"));
                                let SettingsControl::Color { value: Some(value) } = &cell.control
                                else {
                                    panic!("{}", cell.path)
                                };
                                assert_eq!(
                                    Some(value.as_str()),
                                    doc["cssVars"][mode][name].as_str()
                                );
                            }
                        }
                    }
                    SettingsControl::Group { fields } => {
                        for cell in fields {
                            let name = cell.label.as_str();
                            assert!(
                                locations.insert(name, section.id.as_str()).is_none(),
                                "duplicate {name}"
                            );
                            assert_eq!(cell.path, format!("cssVars.theme.{name}"));
                            let SettingsControl::Text {
                                value: Some(value),
                                mono: true,
                            } = &cell.control
                            else {
                                panic!("{}", cell.path)
                            };
                            assert_eq!(
                                Some(value.as_str()),
                                doc["cssVars"]["theme"][name].as_str()
                            );
                        }
                    }
                    control => panic!("unexpected theme control: {control:?}"),
                }
            }
        }
        for name in ColorToken::ALL.map(ColorToken::name) {
            assert!(matches!(
                locations[name],
                "surface" | "ink" | "status" | "diff" | "dag"
            ));
        }
        for (name, id) in [
            ("card-foreground", "surface"),
            ("destructive", "surface"),
            ("border-strong", "ink"),
            ("ink-2", "ink"),
            ("human-subtle", "status"),
            ("diff-del-text", "diff"),
            ("canvas-dot", "dag"),
        ] {
            assert_eq!(locations[name], id);
        }
        for name in FontToken::ALL.map(FontToken::name) {
            assert_eq!(locations[name], "fonts");
        }
        for name in LengthToken::ALL.map(LengthToken::name) {
            assert_eq!(
                locations[name],
                if name.starts_with("dag-") {
                    "dagLayout"
                } else {
                    "lengths"
                }
            );
        }
        assert_eq!(
            locations.len(),
            ColorToken::ALL.len() + FontToken::ALL.len() + LengthToken::ALL.len()
        );
    }

    #[test]
    fn dark_swatch_edit_round_trips_without_changing_light() {
        let spec = spec(THEME_FILE).unwrap();
        let doc = parse_doc(Format::Json, EXAMPLE).unwrap();
        let edit = SettingsEdit::Set {
            path: "cssVars.dark.canvas-dot".into(),
            value: SettingsScalar::Text {
                value: "#123456".into(),
            },
        };
        let change = change_of(Some(&spec), &doc, &edit).unwrap();
        let applied = apply(Format::Json, EXAMPLE, &change).unwrap();
        let updated = parse_doc(Format::Json, &applied.text).unwrap();
        let sections = build(&spec, &updated);
        let dag = sections.iter().find(|s| s.id == "dag").unwrap();
        let SettingsControl::Swatches { rows } = &dag.fields[0].control else {
            panic!("expected DAG swatches")
        };
        let row = rows.iter().find(|r| r.token == "canvas-dot").unwrap();
        assert_eq!(
            row.dark.control,
            SettingsControl::Color {
                value: Some("#123456".into())
            }
        );
        assert_eq!(
            row.light.control,
            SettingsControl::Color {
                value: Some(
                    doc["cssVars"]["light"]["canvas-dot"]
                        .as_str()
                        .unwrap()
                        .into()
                )
            }
        );
    }
}
