use crate::settings::{
    change::Node,
    form::{
        FieldSpec, FileSpec, cards, chips, flags, group, multiline, number, section, select, text,
        toggle,
    },
};

fn positive(path: &'static str) -> FieldSpec {
    number(path, Some(1.0), None, 1.0, true)
}

fn council() -> FileSpec {
    FileSpec {
        sections: vec![
            section(
                "agenda",
                vec![
                    text("agenda.prefix", false),
                    positive("agenda.first"),
                    positive("maxConcurrentPanels"),
                    select("resume", &["fork", "fresh"]),
                ],
            ),
            section(
                "launchLink",
                vec![
                    text("launchLink.base", true),
                    text("launchLink.frontend.kind", false),
                ],
            ),
            section(
                "archive",
                vec![group(
                    "archive",
                    vec![text("decisions", true), text("votes", true)],
                )],
            ),
            section(
                "implIssue",
                vec![
                    multiline("implIssue.title", "text"),
                    multiline("implIssue.body", "text"),
                ],
            ),
            section("reply", vec![multiline("reply.body", "text")]),
        ],
    }
}

fn item<const N: usize>(entries: [(&str, Node); N]) -> Node {
    Node::Map(
        entries
            .into_iter()
            .map(|(key, value)| (key.into(), value))
            .collect(),
    )
}

fn words(values: &[&str]) -> Node {
    Node::List(values.iter().map(|s| Node::Text((*s).into())).collect())
}

fn seats() -> FileSpec {
    FileSpec {
        sections: vec![section(
            "seats",
            vec![cards(
                "seats",
                false,
                Some("id"),
                vec![
                    text("id", false),
                    text("model", true),
                    flags("rights", &["draft", "vote", "veto", "arbitrate"]),
                    text("prompt", true),
                    chips("tools"),
                ],
                item([
                    ("id", Node::Text("NewSeat".into())),
                    ("model", Node::Text("model".into())),
                    ("rights", words(&["vote"])),
                    ("prompt", Node::Text("omp/prompts/Coordination.md".into())),
                    ("tools", words(&["read"])),
                ]),
                false,
            )],
        )],
    }
}

fn tally() -> FileSpec {
    FileSpec {
        sections: vec![
            section(
                "threshold",
                vec![
                    positive("threshold.numerator"),
                    positive("threshold.denominator"),
                    positive("maxRounds"),
                ],
            ),
            section("categories", vec![chips("categories")]),
            section("veto", vec![chips("veto.seats"), chips("veto.categories")]),
            section("arbitration", vec![text("arbitration.seat", false)]),
        ],
    }
}

fn proxy_readers() -> FileSpec {
    FileSpec {
        sections: vec![section(
            "proxyReaders",
            vec![cards(
                "seats",
                false,
                Some("seat"),
                vec![
                    text("seat", false),
                    text("default", true),
                    chips("others"),
                    flags("content", &["code", "design", "omp"]),
                    text("note", false),
                ],
                item([
                    ("seat", Node::Text("NewSeat".into())),
                    ("default", Node::Text("model".into())),
                    ("others", words(&[])),
                    ("content", words(&["code"])),
                    ("note", Node::Text("Read repository code".into())),
                ]),
                false,
            )],
        )],
    }
}

fn runtime() -> FileSpec {
    FileSpec {
        sections: vec![
            section(
                "app",
                vec![
                    text("app.listen", true),
                    text("app.webhookSecretFile", true),
                    text("app.daemonURL", true),
                ],
            ),
            section(
                "daemon",
                vec![
                    text("daemon.listen", true),
                    positive("daemon.rebuildIntervalSeconds"),
                    positive("daemon.shutdownTimeoutSeconds"),
                ],
            ),
            section(
                "sessions",
                vec![
                    text("sessionsDir", true),
                    text("checkoutDir", true),
                    text("guardiansURL", true),
                    positive("maxContinuePrompts"),
                    positive("sessionTimeoutSeconds"),
                ],
            ),
            section(
                "omp",
                vec![
                    text("omp.executable", true),
                    text("omp.agentDir", true),
                    text("omp.extension", true),
                    chips("omp.extensions"),
                    positive("omp.readyTimeoutSeconds"),
                    positive("omp.exitGraceSeconds"),
                ],
            ),
            section(
                "agy",
                vec![
                    text("agy.bin", true),
                    text("agy.dataDir", true),
                    positive("agy.readyTimeoutSeconds"),
                    positive("agy.exitGraceSeconds"),
                    toggle("agy.allowSummaryFallback"),
                ],
            ),
        ],
    }
}

fn goals() -> FileSpec {
    FileSpec {
        sections: vec![section(
            "goals",
            vec![
                cards(
                    "",
                    true,
                    None,
                    vec![
                        chips("goalTools"),
                        multiline("opening", "text"),
                        multiline("resume", "text"),
                        multiline("continue", "text"),
                    ],
                    item([
                        ("goalTools", words(&["meerkat_draft"])),
                        (
                            "opening",
                            Node::Text("Draft a decision table for {{.Ref}}.".into()),
                        ),
                        (
                            "resume",
                            Node::Text("Resume the draft for {{.Ref}}.".into()),
                        ),
                        (
                            "continue",
                            Node::Text("Call meerkat_draft to submit the table.".into()),
                        ),
                    ]),
                    true,
                )
                .label("goals"),
            ],
        )],
    }
}

pub fn spec(path: &str) -> Option<FileSpec> {
    Some(match path {
        "council/council.yaml" => council(),
        "council/seats.yaml" => seats(),
        "council/tally.yaml" => tally(),
        "council/proxy-readers.yaml" => proxy_readers(),
        "council/runtime.yaml" => runtime(),
        "council/goals.yaml" => goals(),
        _ => return None,
    })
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
            SettingsControl as C, SettingsEdit as E, SettingsField, SettingsScalar as S, build,
            change_of,
        },
    };
    use std::collections::BTreeMap;

    type Fields = BTreeMap<String, SettingsField>;

    fn index(field: SettingsField, out: &mut Fields) {
        match &field.control {
            C::Group { fields } => fields.iter().cloned().for_each(|f| index(f, out)),
            C::Cards { items, .. } => items
                .iter()
                .flat_map(|i| &i.fields)
                .cloned()
                .for_each(|f| index(f, out)),
            C::Text { .. }
            | C::Toggle { .. }
            | C::Multiline { .. }
            | C::Number { .. }
            | C::Select { .. }
            | C::Flags { .. }
            | C::Chips { .. }
            | C::Key { .. } => (),
            control => panic!("unexpected control at {}: {control:?}", field.path),
        }
        out.insert(field.path.clone(), field);
    }

    fn render(name: &str, edit: Option<E>) -> Fields {
        let path = format!("council/{name}.yaml");
        let spec = spec(&path).unwrap();
        macro_rules! example {
            ($name:literal) => {
                include_str!(concat!(
                    "../../../../../../../config.example/council/",
                    $name,
                    ".yaml"
                ))
            };
        }
        let raw = match name {
            "council" => example!("council"),
            "seats" => example!("seats"),
            "tally" => example!("tally"),
            "proxy-readers" => example!("proxy-readers"),
            "runtime" => example!("runtime"),
            "goals" => example!("goals"),
            _ => panic!("unknown example: {name}"),
        };
        let mut doc = parse_doc(Format::Yaml, raw).unwrap();
        if let Some(edit) = edit {
            let change = change_of(Some(&spec), &doc, &edit).unwrap();
            doc = parse_doc(
                Format::Yaml,
                &apply(Format::Yaml, raw, &change).unwrap().text,
            )
            .unwrap();
        }
        let mut fields = Fields::new();
        for section in build(&spec, &doc) {
            assert_ne!(section.id, "other", "{path}");
            section
                .fields
                .into_iter()
                .for_each(|f| index(f, &mut fields));
        }
        fields
    }

    fn set(path: &str, value: S) -> Option<E> {
        Some(E::Set {
            path: path.into(),
            value,
        })
    }

    fn string(value: &str) -> S {
        S::Text {
            value: value.into(),
        }
    }
    fn txt(value: &str, mono: bool) -> C {
        C::Text {
            value: Some(value.into()),
            mono,
        }
    }
    fn count(value: f64) -> C {
        C::Number {
            value: Some(value),
            min: Some(1.0),
            max: None,
            step: 1.0,
            integer: true,
        }
    }

    #[test]
    fn council_renders_and_enables_archive() {
        let fields = render("council", None);
        assert_eq!(fields["agenda.prefix"].control, txt("D", false));
        assert_eq!(fields["agenda.first"].control, count(1.0));
        assert_eq!(fields["maxConcurrentPanels"].control, count(2.0));
        assert!(
            matches!(&fields["resume"].control, C::Select { value: Some(v), options } if v == "fork" && options == &["fork", "fresh"])
        );
        for key in ["archive.decisions", "archive.votes"] {
            assert!(!fields[key].present);
            assert_eq!(
                fields[key].control,
                C::Text {
                    value: None,
                    mono: true
                }
            );
        }
        let changed = render(
            "council",
            set("archive.decisions", string("records/decisions")),
        );
        assert_eq!(
            changed["archive.decisions"].control,
            txt("records/decisions", true)
        );
    }

    #[test]
    fn seat_cards_edit_rights() {
        let fields = render("seats", None);
        assert!(
            matches!(&fields["seats"].control, C::Cards { items, .. } if items[0].title == "Coordination")
        );
        assert_eq!(fields["seats[0].id"].control, txt("Coordination", false));
        assert_eq!(
            fields["seats[0].prompt"].control,
            txt("omp/prompts/Coordination.md", true)
        );
        assert!(
            matches!(&fields["seats[0].rights"].control, C::Flags { selected, options } if selected == &["draft", "vote"] && options == &["draft", "vote", "veto", "arbitrate"])
        );
        let path = "seats[0].rights";
        let changed = render(
            "seats",
            Some(E::SetList {
                path: path.into(),
                values: vec!["draft".into()],
            }),
        );
        assert!(
            matches!(&changed[path].control, C::Flags { selected, .. } if selected == &["draft"])
        );
    }

    #[test]
    fn tally_edits_threshold() {
        let fields = render("tally", None);
        assert_eq!(fields["threshold.numerator"].control, count(3.0));
        assert_eq!(fields["threshold.denominator"].control, count(4.0));
        assert!(
            matches!(&fields["veto.seats"].control, C::Chips { values } if values == &["Argon"])
        );
        assert_eq!(fields["arbitration.seat"].control, txt("LeadMentor", false));
        let changed = render(
            "tally",
            set("threshold.numerator", S::Number { value: 2.0 }),
        );
        assert_eq!(changed["threshold.numerator"].control, count(2.0));
    }

    #[test]
    fn proxy_reader_cards_edit_models() {
        let fields = render("proxy-readers", None);
        assert!(
            matches!(&fields["seats"].control, C::Cards { items, .. } if items[2].title == "Argon")
        );
        assert_eq!(
            fields["seats[2].default"].control,
            txt("futureppo-pool/minimax-m3.1-flash", true)
        );
        assert!(
            matches!(&fields["seats[2].others"].control, C::Chips { values } if values.is_empty())
        );
        assert!(
            matches!(&fields["seats[2].content"].control, C::Flags { options, selected } if options == &["code", "design", "omp"] && selected == &["design"])
        );
        let changed = render(
            "proxy-readers",
            set("seats[2].default", string("another/model")),
        );
        assert_eq!(
            changed["seats[2].default"].control,
            txt("another/model", true)
        );
    }

    #[test]
    fn runtime_edits_session_limits() {
        let fields = render("runtime", None);
        assert_eq!(fields["app.listen"].control, txt("127.0.0.1:7420", true));
        assert_eq!(fields["daemon.rebuildIntervalSeconds"].control, count(60.0));
        assert_eq!(fields["omp.exitGraceSeconds"].control, count(30.0));
        assert!(!fields["omp.extensions"].present);
        assert_eq!(fields["omp.extensions"].control, C::Chips { values: Vec::new() });
        let with_ext = render(
            "runtime",
            Some(E::SetList {
                path: "omp.extensions".into(),
                values: vec!["/opt/omp-pool-router/index.ts".into()],
            }),
        );
        assert!(with_ext["omp.extensions"].present);
        assert_eq!(
            with_ext["omp.extensions"].control,
            C::Chips {
                values: vec!["/opt/omp-pool-router/index.ts".into()]
            }
        );
        let changed = render(
            "runtime",
            set("sessionTimeoutSeconds", S::Number { value: 600.0 }),
        );
        assert_eq!(changed["sessionTimeoutSeconds"].control, count(600.0));
    }

    #[test]
    fn runtime_offers_the_optional_agy_section() {
        let fields = render("runtime", None);
        assert!(!fields["agy.bin"].present);
        assert_eq!(fields["agy.dataDir"].control, C::Text { value: None, mono: true });
        assert_eq!(fields["agy.allowSummaryFallback"].control, C::Toggle { value: None });
        let changed = render("runtime", set("agy.readyTimeoutSeconds", S::Number { value: 90.0 }));
        assert!(changed["agy.readyTimeoutSeconds"].present);
        assert_eq!(changed["agy.readyTimeoutSeconds"].control, count(90.0));
        let toggled = render("runtime", set("agy.allowSummaryFallback", S::Bool { value: true }));
        assert_eq!(toggled["agy.allowSummaryFallback"].control, C::Toggle { value: Some(true) });
        assert!(!toggled["agy.bin"].present);
    }

    #[test]
    fn goal_cards_edit_prompts_by_session_kind() {
        let fields = render("goals", None);
        assert!(
            matches!(&fields[""].control, C::Cards { items, collapsible: true } if items.iter().map(|i| i.title.as_str()).collect::<Vec<_>>() == ["draft", "vote", "revise", "arbitrate"])
        );
        for (kind, tool) in [
            ("draft", "meerkat_draft"),
            ("vote", "meerkat_vote"),
            ("revise", "meerkat_draft"),
            ("arbitrate", "meerkat_ruling"),
        ] {
            assert!(
                matches!(&fields[&format!("{kind}.goalTools")].control, C::Chips {values} if values == &[tool])
            );
            for body in ["opening", "continue", "resume"] {
                assert!(
                    matches!(&fields[&format!("{kind}.{body}")].control, C::Multiline { value: Some(v), language } if v.contains(tool) && language == "text")
                );
            }
        }
        let message = "Continue reviewing.\nThen vote.";
        let changed = render("goals", set("vote.continue", string(message)));
        assert_eq!(
            changed["vote.continue"].control,
            C::Multiline {
                value: Some(message.into()),
                language: "text".into()
            }
        );
    }
}
