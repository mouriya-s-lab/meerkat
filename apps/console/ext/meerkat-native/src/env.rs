use nsh_core::prelude::*;
use serde::{Deserialize, Serialize};
use ts_rs::TS;

use crate::target::Target;

#[derive(Debug, Clone, Copy, PartialEq, Eq, Default, Serialize, Deserialize, TS)]
#[serde(rename_all = "camelCase")]
pub enum Lang {
    Zh,
    #[default]
    En,
}

crate::js_serde!(Lang);

const LOCALE_VARIABLES: [&str; 3] = ["LC_ALL", "LC_MESSAGES", "LANG"];

fn starts_with_ignore_case(text: &str, prefix: &str) -> bool {
    text.get(..prefix.len()).is_some_and(|head| head.eq_ignore_ascii_case(prefix))
}

impl Lang {
    pub fn resolve(var: impl Fn(&str) -> Option<String>, languages: &[impl AsRef<str>]) -> Lang {
        if let Some(explicit) = var("OMOMP_LANG") {
            match explicit.trim().to_ascii_lowercase().as_str() {
                "zh" => return Lang::Zh,
                "en" => return Lang::En,
                _ => {}
            }
        }
        let locale = LOCALE_VARIABLES
            .into_iter()
            .filter_map(&var)
            .find(|value| !value.trim().is_empty());
        if let Some(locale) = locale {
            return if starts_with_ignore_case(locale.trim(), "zh") { Lang::Zh } else { Lang::En };
        }
        let first = |prefix: &str| {
            languages
                .iter()
                .position(|language| starts_with_ignore_case(language.as_ref().trim(), prefix))
        };
        match (first("zh"), first("en")) {
            (Some(zh), Some(en)) if zh < en => Lang::Zh,
            (Some(_), None) => Lang::Zh,
            _ => Lang::En,
        }
    }
}

#[cfg(not(target_arch = "wasm32"))]
fn env_var(name: &str) -> Option<String> {
    std::env::var(name).ok()
}

#[cfg(target_arch = "wasm32")]
fn env_var(_: &str) -> Option<String> {
    None
}

pub const AUTH_TOKEN_VAR: &str = "MEERKAT_AUTH_TOKEN";

pub fn operator_token() -> Option<String> {
    env_var(AUTH_TOKEN_VAR)
        .map(|token| token.trim().to_owned())
        .filter(|token| !token.is_empty())
}

#[module]
pub struct Env;

#[module]
impl Env {
    pub fn target() -> Target {
        Target::here()
    }

    pub fn lang(languages: Vec<String>) -> Lang {
        Lang::resolve(env_var, &languages)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn resolve(env: &[(&str, &str)], languages: &[&str]) -> Lang {
        Lang::resolve(
            |name| env.iter().find(|(key, _)| *key == name).map(|(_, value)| (*value).to_owned()),
            languages,
        )
    }

    #[test]
    fn lang_environment_vectors() {
        assert_eq!(resolve(&[("OMOMP_LANG", " ZH ")], &[]), Lang::Zh);
        assert_eq!(resolve(&[("OMOMP_LANG", "zh-CN"), ("LANG", "en_US.UTF-8")], &[]), Lang::En);
        assert_eq!(resolve(&[("LC_ALL", ""), ("LC_MESSAGES", "zh_CN.UTF-8")], &[]), Lang::Zh);
        assert_eq!(resolve(&[("LC_ALL", "C"), ("LANG", "zh_CN.UTF-8")], &[]), Lang::En);
        assert_eq!(resolve(&[], &[]), Lang::En);
        assert_eq!(resolve(&[("LANG", "en_US.UTF-8")], &[]), Lang::En);
    }

    #[test]
    fn lang_graphical_app_vectors() {
        assert_eq!(resolve(&[], &["zh-Hans-CN", "en-US"]), Lang::Zh);
        assert_eq!(resolve(&[], &["ja-JP", "zh-CN"]), Lang::Zh);
        assert_eq!(resolve(&[], &["en-US", "zh-CN"]), Lang::En);
        assert_eq!(resolve(&[("LANG", "en_US.UTF-8")], &["zh-Hans-CN"]), Lang::En);
        assert_eq!(resolve(&[], &["zh-CN"]), Lang::Zh);
        assert_eq!(resolve(&[], &["fr-FR"]), Lang::En);
    }

    #[test]
    fn lang_traditional_chinese_reads_chinese() {
        assert_eq!(resolve(&[], &["zh-Hant-JP", "ja-JP"]), Lang::Zh);
    }
}
