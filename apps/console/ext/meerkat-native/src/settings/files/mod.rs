mod console;
mod council;
mod delivery;
mod guardians;
mod shared;
mod theme;

use super::{change::Format, form::FileSpec};
use serde::{Deserialize, Serialize};
use ts_rs::TS;

#[derive(Debug, Clone, Copy, PartialEq, Eq, PartialOrd, Ord, Hash, Serialize, Deserialize, TS)]
#[serde(rename_all = "camelCase")]
pub enum SettingsCategoryId {
    Console,
    Repos,
    Council,
    Guardians,
    Delivery,
    Appearance,
    Other,
}

crate::js_serde!(SettingsCategoryId);
use SettingsCategoryId::*;

pub const CATEGORIES: [(SettingsCategoryId, &[&str]); 6] = [
    (Console, &["meerkat/meerkat.yaml"]),
    (Repos, &["shared/repos.yaml", "shared/project.yaml"]),
    (
        Council,
        &[
            "council/council.yaml",
            "council/seats.yaml",
            "council/tally.yaml",
            "council/proxy-readers.yaml",
            "council/runtime.yaml",
            "council/goals.yaml",
        ],
    ),
    (
        Guardians,
        &[
            "guardians/guardians.yaml",
            "guardians/bases.yaml",
            "guardians/routing.yaml",
            "guardians/runtime.yaml",
            "guardians/goals.yaml",
        ],
    ),
    (Delivery, &["dispatch/delivery.yaml"]),
    (Appearance, &["meerkat/theme.json"]),
];

pub fn category_of(path: &str) -> SettingsCategoryId {
    CATEGORIES
        .iter()
        .find(|(_, files)| files.contains(&path))
        .map_or(Other, |(id, _)| *id)
}

pub fn format_of(path: &str) -> Format {
    match category_of(path) {
        Other => Format::Text,
        Appearance => Format::Json,
        Console | Repos | Council | Guardians | Delivery => Format::Yaml,
    }
}

pub fn language_of(path: &str) -> &'static str {
    match std::path::Path::new(path)
        .extension()
        .and_then(|ext| ext.to_str())
    {
        Some("yaml" | "yml") => "yaml",
        Some("json") => "json",
        Some("md") => "markdown",
        _ => "text",
    }
}

pub fn spec_of(path: &str) -> Option<FileSpec> {
    match category_of(path) {
        Console => console::spec(path),
        Repos => shared::spec(path),
        Appearance => theme::spec(path),
        Council => council::spec(path),
        Guardians => guardians::spec(path),
        Delivery => delivery::spec(path),
        Other => None,
    }
}

pub fn template_of(path: &str) -> Option<&'static str> {
    match category_of(path) {
        Console => console::template(path),
        Repos => shared::template(path),
        Appearance => theme::template(path),
        Council => council::template(path),
        Guardians => guardians::template(path),
        Delivery => delivery::template(path),
        Other => None,
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn classification_and_raw_language() {
        for (category, paths) in [
            (Console, &["meerkat/meerkat.yaml"][..]),
            (Repos, &["shared/repos.yaml", "shared/project.yaml"]),
            (
                Council,
                &[
                    "council/council.yaml",
                    "council/seats.yaml",
                    "council/tally.yaml",
                    "council/proxy-readers.yaml",
                    "council/runtime.yaml",
                    "council/goals.yaml",
                ],
            ),
            (
                Guardians,
                &[
                    "guardians/guardians.yaml",
                    "guardians/bases.yaml",
                    "guardians/routing.yaml",
                    "guardians/runtime.yaml",
                    "guardians/goals.yaml",
                ],
            ),
            (Delivery, &["dispatch/delivery.yaml"]),
        ] {
            for &path in paths {
                assert_eq!(
                    (category_of(path), format_of(path), language_of(path)),
                    (category, Format::Yaml, "yaml"),
                    "{path}"
                );
            }
        }
        for (path, expected) in [
            ("meerkat/theme.json", (Appearance, Format::Json, "json")),
            ("council/omp/config.yml", (Other, Format::Text, "yaml")),
            ("README.md", (Other, Format::Text, "markdown")),
            ("stacks/x.yaml", (Other, Format::Text, "yaml")),
            ("LICENSE", (Other, Format::Text, "text")),
        ] {
            assert_eq!(
                (category_of(path), format_of(path), language_of(path)),
                expected,
                "{path}"
            );
        }
    }
}
