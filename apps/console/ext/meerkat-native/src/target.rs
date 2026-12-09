use serde::{Deserialize, Serialize};
use ts_rs::TS;

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize, TS)]
#[serde(rename_all = "camelCase")]
pub enum Platform {
    Macos,
    Web,
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize, TS)]
#[serde(tag = "kind", rename_all = "camelCase")]
pub enum ConfigSource {
    Dir { path: String },
    Url { base: String },
    Unset,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize, TS)]
#[serde(rename_all = "camelCase")]
pub enum Credential {
    GhCli,
    None,
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct Target {
    pub platform: Platform,
    pub source: ConfigSource,
    pub credential: Credential,
}

crate::js_serde!(Platform, ConfigSource, Credential, Target);

impl Target {
    pub fn checkout(&self) -> Option<std::path::PathBuf> {
        match (self.platform, &self.source) {
            (Platform::Macos, ConfigSource::Dir { path }) => Some(std::path::PathBuf::from(path)),
            (Platform::Macos, ConfigSource::Url { .. } | ConfigSource::Unset)
            | (Platform::Web, ConfigSource::Dir { .. } | ConfigSource::Url { .. } | ConfigSource::Unset) => None,
        }
    }
}

impl Target {
    #[cfg(not(target_arch = "wasm32"))]
    pub fn here() -> Self {
        let source = std::env::var(crate::config::CONFIG_DIR_VAR)
            .ok()
            .filter(|dir| !dir.trim().is_empty())
            .map_or(ConfigSource::Unset, |path| ConfigSource::Dir { path });
        Self {
            platform: Platform::Macos,
            source,
            credential: Credential::GhCli,
        }
    }

    #[cfg(target_arch = "wasm32")]
    pub fn here() -> Self {
        let origin = web_sys::window()
            .and_then(|window| window.location().origin().ok())
            .unwrap_or_default();
        Self {
            platform: Platform::Web,
            source: ConfigSource::Url {
                base: format!("{origin}/config/"),
            },
            credential: Credential::None,
        }
    }
}
