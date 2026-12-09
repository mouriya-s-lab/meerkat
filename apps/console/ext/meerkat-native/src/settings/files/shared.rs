use crate::config::schema::{PROJECT_FILE, REPOS_FILE};
use crate::settings::{
    change::Node,
    form::{FieldSpec, FileSpec, chips, group, map, number, section, table, text},
};

fn select_field(path: &'static str) -> FieldSpec {
    group(
        path,
        vec![
            text("name", false),
            map(
                "options",
                vec![text("", false).label("label")],
                Node::Text("New option".into()),
            ),
        ],
    )
}

pub fn spec(path: &str) -> Option<FileSpec> {
    let sections = match path {
        REPOS_FILE => vec![
            section(
                "agenda",
                vec![
                    text("agenda.repo", true),
                    text("agenda.project.owner", false),
                    number(
                        "agenda.project.number",
                        Some(1.0),
                        Some(f64::from(u32::MAX)),
                        1.0,
                        true,
                    ),
                ],
            ),
            section(
                "repos",
                vec![
                    table(
                        "code",
                        vec![text("repo", true), text("cwd", true)],
                        Node::Map(vec![
                            ("repo".into(), Node::Text("owner/repo".into())),
                            ("cwd".into(), Node::Text(".".into())),
                        ]),
                    ),
                    chips("design"),
                    chips("omp"),
                ],
            ),
        ],
        PROJECT_FILE => vec![section(
            "fields",
            vec![
                select_field("fields.status"),
                select_field("fields.kind"),
                group("fields.agenda", vec![text("name", false)]),
                select_field("fields.proposer"),
            ],
        )],
        _ => return None,
    };
    Some(FileSpec { sections })
}

pub fn template(_path: &str) -> Option<&'static str> {
    None
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::settings::{
        change::{Format, apply, parse_doc},
        form::{
            SettingsControl as Control, SettingsEdit, SettingsField, SettingsScalar,
            SettingsSection, build, change_of,
        },
    };

    fn check_fields(fields: &[SettingsField]) {
        for field in fields {
            match &field.control {
                Control::Group { fields } => check_fields(fields),
                Control::Table { rows, .. } => {
                    for row in rows {
                        check_fields(&row.cells);
                    }
                }
                Control::Key { .. }
                | Control::Text { .. }
                | Control::Number { .. }
                | Control::Chips { .. } => (),
                other => panic!("unexpected control at {}: {other:?}", field.path),
            }
            assert!(field.present, "missing {}", field.path);
        }
    }

    fn form(file: &str, edit: Option<SettingsEdit>) -> Vec<SettingsSection> {
        let spec = spec(file).unwrap();
        let yaml = match file {
            REPOS_FILE => include_str!("../../../../../../../config.example/shared/repos.yaml"),
            PROJECT_FILE => include_str!("../../../../../../../config.example/shared/project.yaml"),
            _ => panic!("no shared example for {file}"),
        };
        let mut doc = parse_doc(Format::Yaml, yaml).unwrap();
        if let Some(edit) = edit {
            let change = change_of(Some(&spec), &doc, &edit).unwrap();
            let edited = apply(Format::Yaml, yaml, &change).unwrap();
            doc = parse_doc(Format::Yaml, &edited.text).unwrap();
        }
        let sections = build(&spec, &doc);
        for section in &sections {
            assert_ne!(section.id, "other");
            check_fields(&section.fields);
        }
        sections
    }

    fn text_value(field: &SettingsField, mono: bool) -> &str {
        let Control::Text {
            value: Some(value),
            mono: actual,
        } = &field.control
        else {
            panic!("expected text at {}", field.path)
        };
        assert_eq!(*actual, mono);
        value
    }

    #[test]
    fn repos_renders_example_and_edits_project_number() {
        let original = form(REPOS_FILE, None);
        let agenda = &original[0].fields;
        assert_eq!(
            text_value(&agenda[0], true),
            "mouriya-s-lab/meerkat-e2e-agenda"
        );
        assert_eq!(text_value(&agenda[1], false), "mouriya-s-lab");
        assert!(matches!(
            agenda[2].control,
            Control::Number {
                value: Some(1.0),
                min: Some(1.0),
                integer: true,
                ..
            }
        ));
        let Control::Table { rows, .. } = &original[1].fields[0].control else {
            panic!("expected code repos table")
        };
        assert_eq!(
            text_value(&rows[0].cells[0], true),
            "mouriya-s-lab/meerkat-e2e-code"
        );
        assert!(text_value(&rows[0].cells[1], true).ends_with("/meerkat-e2e-code"));
        assert!(
            matches!(&original[1].fields[1].control, Control::Chips { values } if values == &["mouriya-s-lab/meerkat-e2e-design"])
        );
        assert!(
            matches!(&original[1].fields[2].control, Control::Chips { values } if values.is_empty())
        );
        let edited = form(
            REPOS_FILE,
            Some(SettingsEdit::Set {
                path: agenda[2].path.clone(),
                value: SettingsScalar::Number { value: 42.0 },
            }),
        );
        assert!(matches!(
            edited[0].fields[2].control,
            Control::Number {
                value: Some(42.0),
                ..
            }
        ));
    }

    fn children(field: &SettingsField) -> &[SettingsField] {
        let Control::Group { fields } = &field.control else {
            panic!("expected project field group")
        };
        fields
    }

    fn option_label<'a>(field: &'a SettingsField, key: &str) -> &'a SettingsField {
        let Control::Table { rows, .. } = &children(field)[1].control else {
            panic!("expected options map")
        };
        let row = rows
            .iter()
            .find(|row| matches!(&row.cells[0].control, Control::Key { value } if value == key))
            .unwrap();
        assert_eq!(row.cells[1].label, "label");
        &row.cells[1]
    }

    #[test]
    fn project_renders_example_and_edits_option_label() {
        let original = form(PROJECT_FILE, None);
        let fields = &original[0].fields;
        let label = option_label(&fields[0], "inProgress");
        assert_eq!(text_value(label, false), "In Progress");
        assert_eq!(
            text_value(option_label(&fields[1], "implementation"), false),
            "Implementation"
        );
        let [name] = children(&fields[2]) else {
            panic!("agenda has only a name")
        };
        assert_eq!(text_value(name, false), "Agenda");
        assert_eq!(
            text_value(option_label(&fields[3], "guardians"), false),
            "Guardians"
        );
        let edited = form(
            PROJECT_FILE,
            Some(SettingsEdit::Set {
                path: label.path.clone(),
                value: SettingsScalar::Text {
                    value: "Under way".into(),
                },
            }),
        );
        assert_eq!(
            text_value(option_label(&edited[0].fields[0], "inProgress"), false),
            "Under way"
        );
    }
}
