use crate::config::schema::MEERKAT_FILE;
use crate::settings::change::Node;
use crate::settings::form::{
    FieldSpec, FileSpec, chips, flags, map, number, section, select, text, toggle,
};

const READERS: &[&str] = &["council", "guardians", "meerkat", "dispatch"];

fn positive_u32(path: &'static str) -> FieldSpec {
    number(path, Some(1.0), Some(f64::from(u32::MAX)), 1.0, true)
}

pub fn spec(path: &str) -> Option<FileSpec> {
    if path != MEERKAT_FILE {
        return None;
    }
    Some(FileSpec {
        sections: vec![
            section(
                "configRepo",
                vec![
                    text("config.repo", true),
                    text("config.branch", true),
                    map(
                        "config.readers",
                        vec![flags("", READERS).label("readers")],
                        Node::List(vec![Node::Text("meerkat".into())]),
                    ),
                ],
            ),
            section(
                "macosEndpoints",
                vec![
                    text("targets.macos.githubApi", true),
                    text("targets.macos.council", true),
                    text("targets.macos.guardians", true),
                    text("targets.macos.dispatch", true),
                ],
            ),
            section(
                "webEndpoints",
                vec![
                    text("targets.web.githubApi", true),
                    text("targets.web.council", true),
                    text("targets.web.guardians", true),
                    text("targets.web.dispatch", true),
                ],
            ),
            section(
                "refreshAttention",
                vec![
                    positive_u32("refreshSeconds"),
                    positive_u32("attention.sessionFailureHours"),
                    number(
                        "attention.rateLimitPercent",
                        Some(0.0),
                        Some(100.0),
                        1.0,
                        true,
                    ),
                ],
            ),
            section(
                "digest",
                vec![
                    chips("digest.keepTools"),
                    chips("digest.foldTools"),
                    toggle("digest.showAssistantText"),
                    positive_u32("digest.maxBytes"),
                ],
            ),
            section(
                "filters",
                vec![toggle("filters.hideDecided"), toggle("filters.humanOnly")],
            ),
            section(
                "appearance",
                vec![select("appearance", &["system", "light", "dark"])],
            ),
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
    use crate::settings::form::{
        SettingsControl as Control, SettingsEdit, SettingsSection, build, change_of,
    };

    const EXAMPLE: &str = include_str!("../../../../../../../config.example/meerkat/meerkat.yaml");

    fn control<'a>(sections: &'a [SettingsSection], path: &str) -> &'a Control {
        &sections
            .iter()
            .flat_map(|section| &section.fields)
            .find(|field| field.path == path)
            .unwrap()
            .control
    }

    fn reader_flags<'a>(
        sections: &'a [SettingsSection],
        prefix: &str,
    ) -> (&'a str, &'a [String], &'a [String]) {
        let Control::Table { rows, .. } = control(sections, "config.readers") else {
            panic!("expected a reader map");
        };
        let row = rows
            .iter()
            .find(|row| matches!(&row.cells[0].control, Control::Key { value } if value == prefix))
            .unwrap();
        let flags = &row.cells[1];
        let Control::Flags { options, selected } = &flags.control else {
            panic!("expected reader flags");
        };
        (&flags.path, options, selected)
    }

    #[test]
    fn example_renders_console_controls() {
        let doc = parse_doc(Format::Yaml, EXAMPLE).unwrap();
        let sections = build(&spec(MEERKAT_FILE).unwrap(), &doc);
        for section in &sections {
            assert_ne!(section.id, "other");
            for field in &section.fields {
                assert!(
                    field.present && !matches!(field.control, Control::Unsupported { .. }),
                    "{}",
                    field.path
                );
                if let Control::Table { rows, .. } = &field.control {
                    for cell in rows.iter().flat_map(|row| &row.cells) {
                        assert!(
                            cell.present && !matches!(cell.control, Control::Unsupported { .. }),
                            "{}",
                            cell.path
                        );
                    }
                }
            }
        }
        let (_, options, selected) = reader_flags(&sections, "council/");
        assert_eq!(options, READERS);
        assert_eq!(selected, ["council"]);
        assert!(
            matches!(control(&sections, "targets.web.githubApi"), Control::Text { value: Some(url), mono: true } if url == "http://127.0.0.1:8088/gh")
        );
        assert!(matches!(
            control(&sections, "attention.rateLimitPercent"),
            Control::Number {
                value: Some(10.0),
                min: Some(0.0),
                max: Some(100.0),
                step: 1.0,
                integer: true
            }
        ));
        assert!(
            matches!(control(&sections, "appearance"), Control::Select { value: Some(value), options } if value == "system" && options == &["system", "light", "dark"])
        );
    }

    #[test]
    fn reader_flags_edit_round_trips() {
        let spec = spec(MEERKAT_FILE).unwrap();
        let doc = parse_doc(Format::Yaml, EXAMPLE).unwrap();
        let before = build(&spec, &doc);
        let (path, _, _) = reader_flags(&before, "meerkat/");
        let edit = SettingsEdit::SetList {
            path: path.into(),
            values: vec!["meerkat".into(), "dispatch".into()],
        };
        let change = change_of(Some(&spec), &doc, &edit).unwrap();
        let edited = apply(Format::Yaml, EXAMPLE, &change).unwrap();
        let after = build(&spec, &parse_doc(Format::Yaml, &edited.text).unwrap());
        assert_eq!(reader_flags(&after, "meerkat/").2, ["meerkat", "dispatch"]);
        assert_eq!(reader_flags(&after, "dispatch/").2, ["dispatch"]);
    }
}
