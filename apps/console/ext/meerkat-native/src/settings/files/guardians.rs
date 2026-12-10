use crate::settings::{
    change::Node,
    form::{FileSpec, cards, chips, flags, group, multiline, number, section, table, text, toggle},
};

const MEERKAT_TOOLS: &[&str] = &[
    "meerkat_base_ready",
    "meerkat_return_facts",
    "meerkat_reply",
    "meerkat_replace",
    "meerkat_escalate",
];

fn object<const N: usize>(fields: [(&str, Node); N]) -> Node {
    Node::Map(fields.into_iter().map(|(k, v)| (k.into(), v)).collect())
}

fn string(s: &str) -> Node {
    Node::Text(s.into())
}

pub fn spec(path: &str) -> Option<FileSpec> {
    let positive = |path| number(path, Some(1.0), None, 1.0, true);
    let sections = match path {
        "guardians/guardians.yaml" => vec![
            section(
                "guardians",
                vec![table(
                    "guardians",
                    vec![
                        text("id", true),
                        text("description", false),
                        text("prompt", true),
                        chips("tools"),
                    ],
                    object([
                        ("id", string("new-guardian")),
                        ("description", string("Repository guardian")),
                        ("prompt", string("omp/prompts/product-opus.md")),
                        ("tools", Node::List(vec![string("read")])),
                    ]),
                )],
            ),
            section(
                "launchLink",
                vec![
                    text("launchLink.base", true),
                    text("launchLink.frontend.kind", true),
                ],
            ),
        ],
        "guardians/bases.yaml" => vec![section(
            "bases",
            vec![table(
                "bases",
                vec![
                    text("guardian", true),
                    text("repo", true),
                    text("branch", true),
                    chips("models"),
                    text("focus", false),
                ],
                object([
                    ("guardian", string("product-opus")),
                    ("repo", string("owner/name")),
                    ("branch", string("main")),
                    ("models", Node::List(vec![string("model")])),
                ]),
            )],
        )],
        "guardians/routing.yaml" => vec![section(
            "routing",
            vec![table(
                "routes",
                vec![
                    text("repo", true),
                    text("guardian", true).excludes("guardians"),
                    chips("guardians").excludes("guardian"),
                    text("tiers.simple", true),
                    text("tiers.complex", true),
                ],
                object([
                    ("repo", string("owner/name")),
                    ("guardian", string("product-opus")),
                    (
                        "tiers",
                        object([("simple", string("model")), ("complex", string("model"))]),
                    ),
                ]),
            )],
        )],
        "guardians/runtime.yaml" => vec![section(
            "runtime",
            vec![
                text("listen", true),
                text("sessionsDir", true),
                text("checkoutsDir", true),
                group(
                    "omp",
                    vec![
                        text("bin", true),
                        text("agentDir", true),
                        text("extension", true),
                        chips("extensions"),
                        positive("readyTimeoutSeconds"),
                        positive("exitGraceSeconds"),
                    ],
                ),
                group(
                    "agy",
                    vec![
                        text("bin", true),
                        text("dataDir", true),
                        positive("readyTimeoutSeconds"),
                        positive("exitGraceSeconds"),
                        toggle("allowSummaryFallback"),
                    ],
                ),
                positive("maxContinuePrompts"),
                positive("sessionTimeoutSeconds"),
                positive("maxConcurrentWarmups"),
                positive("maxConcurrentProxies"),
                positive("maxConcurrentQueries"),
            ],
        )],
        "guardians/goals.yaml" => vec![section(
            "goals",
            vec![
                cards(
                    "",
                    true,
                    None,
                    vec![
                        flags("tools", MEERKAT_TOOLS),
                        multiline("opening", "text"),
                        multiline("continue", "text"),
                    ],
                    object([
                        ("tools", Node::List(vec![string("meerkat_reply")])),
                        ("opening", string("Answer the question.")),
                        ("continue", string("Continue until you can reply.")),
                    ]),
                    true,
                )
                .label("goals"),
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
macro_rules! example {
    ($name:literal) => {
        include_str!(concat!(
            env!("CARGO_MANIFEST_DIR"),
            "/../../../../config.example/guardians/",
            $name,
            ".yaml"
        ))
    };
}

#[cfg(test)]
fn fixture(path: &str) -> Option<&'static str> {
    Some(match path {
        "guardians/guardians.yaml" => example!("guardians"),
        "guardians/bases.yaml" => example!("bases"),
        "guardians/routing.yaml" => example!("routing"),
        "guardians/runtime.yaml" => example!("runtime"),
        "guardians/goals.yaml" => example!("goals"),
        _ => return None,
    })
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::settings::{
        change::{Format, apply},
        form::{
            SettingsControl as C, SettingsEdit, SettingsField, SettingsScalar, build, change_of,
            excluded_by,
        },
    };
    use serde_yaml_ng::Value;
    use std::collections::BTreeMap;

    type Fields<'a> = BTreeMap<&'a str, &'a C>;

    fn collect<'a>(field: &'a SettingsField, all: &mut Fields<'a>) {
        all.insert(&field.path, &field.control);
        match &field.control {
            C::Table { rows, .. } => rows
                .iter()
                .flat_map(|r| &r.cells)
                .for_each(|f| collect(f, all)),
            C::Cards { items, .. } => items
                .iter()
                .flat_map(|i| &i.fields)
                .for_each(|f| collect(f, all)),
            C::Group { fields } => fields.iter().for_each(|f| collect(f, all)),
            C::Text { .. }
            | C::Toggle { .. }
            | C::Key { .. }
            | C::Flags { .. }
            | C::Number { .. }
            | C::Multiline { .. }
            | C::Chips { .. } => (),
            other => panic!("unexpected control at {}: {other:?}", field.path),
        }
    }

    fn exercise(
        file: &str,
        path: &str,
        edit: SettingsEdit,
        expected: C,
        check: impl FnOnce(&Fields),
    ) {
        let spec = spec(file).unwrap();
        assert!(template(file).is_none());
        let source = fixture(file).unwrap();
        let doc: Value = serde_yaml_ng::from_str(source).unwrap();
        let fields = |doc: &Value| {
            let sections = build(&spec, doc);
            assert!(sections.iter().all(|s| s.id != "other"));
            sections
        };
        let before = fields(&doc);
        let mut all = Fields::new();
        before
            .iter()
            .flat_map(|s| &s.fields)
            .for_each(|f| collect(f, &mut all));
        check(&all);
        let change = change_of(Some(&spec), &doc, &edit).unwrap();
        let after = apply(Format::Yaml, source, &change).unwrap();
        let rebuilt = fields(&serde_yaml_ng::from_str(&after.text).unwrap());
        let mut all = Fields::new();
        rebuilt
            .iter()
            .flat_map(|s| &s.fields)
            .for_each(|f| collect(f, &mut all));
        assert_eq!(all[path], &expected);
    }

    fn plain(s: &str, mono: bool) -> C {
        C::Text {
            value: Some(s.into()),
            mono,
        }
    }
    fn set(path: &str, s: &str) -> SettingsEdit {
        SettingsEdit::Set {
            path: path.into(),
            value: SettingsScalar::Text { value: s.into() },
        }
    }
    fn count(n: f64) -> C {
        C::Number {
            value: Some(n),
            min: Some(1.0),
            max: None,
            step: 1.0,
            integer: true,
        }
    }

    #[test]
    fn guardian_tools_and_launch_link() {
        let p = "guardians[0].tools";
        exercise(
            "guardians/guardians.yaml",
            p,
            SettingsEdit::SetList {
                path: p.into(),
                values: vec!["custom".into()],
            },
            C::Chips {
                values: vec!["custom".into()],
            },
            |f| {
                assert_eq!(f["guardians[0].id"], &plain("product-opus", true));
                assert_eq!(
                    f["guardians[0].prompt"],
                    &plain("omp/prompts/product-opus.md", true)
                );
                assert_eq!(f["launchLink.base"], &plain("http://127.0.0.1:47591", true));
                assert_eq!(f["launchLink.frontend.kind"], &plain("tern", true));
            },
        );
    }

    #[test]
    fn base_models_and_optional_focus() {
        let p = "bases[1].focus";
        exercise(
            "guardians/bases.yaml",
            p,
            set(p, "Tests"),
            plain("Tests", false),
            |f| {
                assert_eq!(f["bases[1].guardian"], &plain("product-opus", true));
                assert_eq!(f["bases[1].branch"], &plain("main", true));
                assert_eq!(
                    f["bases[1].models"],
                    &C::Chips {
                        values: vec!["futureppo-pool/minimax-m3.1-flash".into()]
                    }
                );
                assert_eq!(
                    f[p],
                    &C::Text {
                        value: None,
                        mono: false
                    }
                );
            },
        );
    }

    #[test]
    fn route_nested_tiers() {
        let p = "routes[0].tiers.complex";
        exercise(
            "guardians/routing.yaml",
            p,
            set(p, "another/model"),
            plain("another/model", true),
            |f| {
                assert_eq!(
                    f["routes[0].repo"],
                    &plain("mouriya-s-lab/meerkat-e2e-code", true)
                );
                assert_eq!(f["routes[0].guardian"], &plain("product-opus", true));
                assert_eq!(
                    f["routes[0].tiers.simple"],
                    &plain("futureppo-pool/minimax-m3.1-flash", true)
                );
                assert_eq!(f[p], f["routes[0].tiers.simple"]);
            },
        );
    }

    fn routes_after(source: &str, edit: SettingsEdit) -> Value {
        let file = "guardians/routing.yaml";
        let spec = spec(file).unwrap();
        let doc: Value = serde_yaml_ng::from_str(source).unwrap();
        let change = change_of(Some(&spec), &doc, &edit).unwrap();
        let mut text = apply(Format::Yaml, source, &change).unwrap().text;
        if let Some(remove) = excluded_by(Some(&spec), &doc, &edit) {
            text = apply(Format::Yaml, &text, &remove).unwrap().text;
        }
        serde_yaml_ng::from_str(&text).unwrap()
    }

    #[test]
    fn a_route_names_one_guardian_or_a_list_never_both() {
        let source = fixture("guardians/routing.yaml").unwrap();
        let doc: Value = serde_yaml_ng::from_str(source).unwrap();
        let mut all = Fields::new();
        let sections = build(&spec("guardians/routing.yaml").unwrap(), &doc);
        sections.iter().flat_map(|s| &s.fields).for_each(|f| collect(f, &mut all));
        assert_eq!(all["routes[0].guardians"], &C::Chips { values: Vec::new() });
        let listed = routes_after(
            source,
            SettingsEdit::SetList {
                path: "routes[0].guardians".into(),
                values: vec!["product-opus".into(), "design-sonnet".into()],
            },
        );
        assert_eq!(listed["routes"][0].get("guardian"), None);
        assert_eq!(listed["routes"][0]["guardians"][1], Value::from("design-sonnet"));
        assert_eq!(listed["routes"][1]["guardian"], Value::from("product-opus"));
        let back = routes_after(&serde_yaml_ng::to_string(&listed).unwrap(), set("routes[0].guardian", "solo"));
        assert_eq!(back["routes"][0].get("guardians"), None);
        assert_eq!(back["routes"][0]["guardian"], Value::from("solo"));
        let cleared = routes_after(source, SettingsEdit::SetList { path: "routes[0].guardians".into(), values: Vec::new() });
        assert_eq!(cleared["routes"][0]["guardian"], Value::from("product-opus"));
    }

    #[test]
    fn runtime_agy_and_concurrency_limits_are_editable_when_absent() {
        let p = "agy.dataDir";
        exercise(
            "guardians/runtime.yaml",
            p,
            set(p, "/var/lib/agy"),
            plain("/var/lib/agy", true),
            |f| {
                assert_eq!(f["agy.bin"], &C::Text { value: None, mono: true });
                assert_eq!(f["agy.allowSummaryFallback"], &C::Toggle { value: None });
                assert_eq!(f["maxConcurrentProxies"], &C::Number { value: None, min: Some(1.0), max: None, step: 1.0, integer: true });
                assert_eq!(f["maxConcurrentQueries"], &C::Number { value: None, min: Some(1.0), max: None, step: 1.0, integer: true });
            },
        );
        let p = "agy.allowSummaryFallback";
        exercise(
            "guardians/runtime.yaml",
            p,
            SettingsEdit::Set { path: p.into(), value: SettingsScalar::Bool { value: true } },
            C::Toggle { value: Some(true) },
            |_| {},
        );
        let p = "maxConcurrentQueries";
        exercise(
            "guardians/runtime.yaml",
            p,
            SettingsEdit::Set { path: p.into(), value: SettingsScalar::Number { value: 6.0 } },
            count(6.0),
            |_| {},
        );
        let p = "omp.extensions";
        exercise(
            "guardians/runtime.yaml",
            p,
            SettingsEdit::SetList {
                path: p.into(),
                values: vec!["/opt/omp-pool-router/index.ts".into()],
            },
            C::Chips {
                values: vec!["/opt/omp-pool-router/index.ts".into()],
            },
            |f| {
                assert_eq!(f[p], &C::Chips { values: Vec::new() });
            },
        );
    }

    #[test]
    fn runtime_positive_integers() {
        let p = "omp.readyTimeoutSeconds";
        exercise(
            "guardians/runtime.yaml",
            p,
            SettingsEdit::Set {
                path: p.into(),
                value: SettingsScalar::Number { value: 1.0 },
            },
            count(1.0),
            |f| {
                for (path, n) in [
                    (p, 120.),
                    ("omp.exitGraceSeconds", 30.),
                    ("sessionTimeoutSeconds", 1800.),
                    ("maxContinuePrompts", 50.),
                    ("maxConcurrentWarmups", 2.),
                ] {
                    assert_eq!(f[path], &count(n));
                }
            },
        );
    }

    #[test]
    fn goals_keyed_templates_and_tools() {
        let p = "proxy.opening";
        let body = "Read {{.Repo}}.\nAnswer {{.Question}}.";
        exercise(
            "guardians/goals.yaml",
            p,
            set(p, body),
            C::Multiline {
                value: Some(body.into()),
                language: "text".into(),
            },
            |f| {
                assert!(matches!(
                    f[""],
                    C::Cards {
                        collapsible: true,
                        ..
                    }
                ));
                for (goal, selected) in [
                    ("base", vec!["meerkat_base_ready"]),
                    ("proxy", vec!["meerkat_return_facts"]),
                    (
                        "query",
                        vec!["meerkat_reply", "meerkat_replace", "meerkat_escalate"],
                    ),
                ] {
                    assert!(
                        matches!(f[format!("{goal}.tools").as_str()], C::Flags { options, selected: values } if options == MEERKAT_TOOLS && values == &selected)
                    );
                    for key in ["opening", "continue"] {
                        assert!(
                            matches!(f[format!("{goal}.{key}").as_str()], C::Multiline { value: Some(_), language } if language == "text")
                        );
                    }
                }
            },
        );
    }
}
