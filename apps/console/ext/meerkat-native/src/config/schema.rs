
use std::{
    fmt,
    num::NonZeroU32,
};

use serde::{Deserialize, de::DeserializeOwned};

pub const MEERKAT_FILE: &str = "meerkat/meerkat.yaml";
pub const REPOS_FILE: &str = "shared/repos.yaml";
pub const PROJECT_FILE: &str = "shared/project.yaml";

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct ConfigError {
    pub file: String,
    pub path: String,
    pub message: Problem,
}

#[derive(Debug, Clone, PartialEq, Eq, Deserialize)]
#[serde(from = "String")]
pub enum Problem {
    Said(String),
    NotUtf8(String),
    DirUnset,
    NotJson(String),
    NotString(String),
    NotFontList(String),
    NotLength(String),
    NotColor(String),
    NotObject(String),
    MissingToken,
    UnknownToken,
    Unreachable(Box<crate::failure::Failure>),
}

impl From<String> for Problem {
    fn from(said: String) -> Self {
        Problem::Said(said)
    }
}

#[derive(Debug, Clone, Copy)]
pub struct ConfigText<'a> {
    pub meerkat: &'a str,
    pub repos: &'a str,
    pub project: &'a str,
}

#[derive(Debug, Clone, PartialEq)]
pub struct Config {
    pub meerkat: Meerkat,
    pub repos: Repos,
    pub project: Project,
}

pub fn parse(text: ConfigText<'_>) -> Result<Config, ConfigError> {
    Ok(Config {
        meerkat: parse_file(MEERKAT_FILE, text.meerkat)?,
        repos: parse_file(REPOS_FILE, text.repos)?,
        project: parse_file(PROJECT_FILE, text.project)?,
    })
}

fn parse_file<T: DeserializeOwned>(file: &str, text: &str) -> Result<T, ConfigError> {
    let deserializer = serde_yaml_ng::Deserializer::from_str(text);
    serde_path_to_error::deserialize(deserializer).map_err(|error| {
        let path = error.path().to_string();
        let path = if path == "." { String::new() } else { path };
        let message = error.into_inner().to_string();
        let message = match message.strip_prefix(&format!("{path}: ")) {
            Some(rest) if !path.is_empty() => rest.to_owned(),
            _ => message,
        };
        ConfigError {
            file: file.to_owned(),
            path,
            message: Problem::Said(message),
        }
    })
}

#[derive(Debug, Clone, PartialEq, Deserialize)]
#[serde(deny_unknown_fields, rename_all = "camelCase")]
pub struct Meerkat {
    pub config: ConfigRepo,
    pub targets: Targets,
    pub refresh_seconds: NonZeroU32,
    pub attention: Attention,
    pub digest: Digest,
    pub filters: Filters,
    pub appearance: Appearance,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum Appearance {
    System,
    Light,
    Dark,
}

#[derive(Debug, Clone, PartialEq, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Targets {
    pub macos: Endpoints,
    pub web: Endpoints,
}

#[derive(Debug, Clone, PartialEq, Deserialize)]
#[serde(deny_unknown_fields, rename_all = "camelCase")]
pub struct Endpoints {
    pub github_api: BaseUrl,
    pub council: BaseUrl,
    pub guardians: BaseUrl,
    pub dispatch: BaseUrl,
}

#[derive(Debug, Clone, PartialEq, Deserialize)]
#[serde(deny_unknown_fields, rename_all = "camelCase")]
pub struct Attention {
    pub session_failure_hours: NonZeroU32,
    pub rate_limit_percent: Percent,
}

#[derive(Debug, Clone, PartialEq, Deserialize)]
#[serde(deny_unknown_fields, rename_all = "camelCase")]
pub struct Digest {
    pub keep_tools: Vec<Name>,
    pub fold_tools: Vec<Name>,
    pub show_assistant_text: bool,
    pub max_bytes: NonZeroU32,
}

#[derive(Debug, Clone, PartialEq, Eq, Deserialize)]
#[serde(try_from = "String")]
pub struct BaseUrl(String);

impl BaseUrl {
    pub fn join(&self, path: &str) -> String {
        format!("{}{path}", self.0)
    }

    pub fn as_str(&self) -> &str {
        &self.0
    }
}

impl TryFrom<String> for BaseUrl {
    type Error = String;

    fn try_from(url: String) -> Result<Self, String> {
        let rest = url
            .strip_prefix("https://")
            .or_else(|| url.strip_prefix("http://"))
            .ok_or_else(|| format!("{url:?} is not an absolute http(s) URL"))?;
        if rest.is_empty() || rest.starts_with('/') {
            return Err(format!("{url:?} has no host"));
        }
        if rest.contains(['?', '#']) {
            return Err(format!("{url:?} has a query or fragment"));
        }
        Ok(Self(url.trim_end_matches('/').to_owned()))
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Deserialize)]
#[serde(try_from = "u8")]
pub struct Percent(u8);

impl Percent {
    pub fn get(self) -> u8 {
        self.0
    }
}

impl TryFrom<u8> for Percent {
    type Error = String;

    fn try_from(value: u8) -> Result<Self, String> {
        if value <= 100 {
            Ok(Self(value))
        } else {
            Err(format!("{value} is over 100"))
        }
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Deserialize)]
#[serde(try_from = "String")]
pub struct HexColor(u32);

impl HexColor {
    pub fn packed(self) -> u32 {
        self.0
    }
}

impl TryFrom<String> for HexColor {
    type Error = String;

    fn try_from(text: String) -> Result<Self, String> {
        text.strip_prefix('#')
            .filter(|hex| hex.len() == 6 && hex.chars().all(|c| c.is_ascii_hexdigit()))
            .and_then(|hex| u32::from_str_radix(hex, 16).ok())
            .map(Self)
            .ok_or_else(|| format!("{text:?} is not #rrggbb"))
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Deserialize)]
#[serde(deny_unknown_fields, rename_all = "camelCase")]
pub struct Filters {
    pub hide_decided: bool,
    pub human_only: bool,
}

#[derive(Debug, Clone, PartialEq, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct ConfigRepo {
    pub repo: RepoName,
    pub branch: Name,
    pub readers: Readers,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, PartialOrd, Ord, Hash, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum Reader {
    Council,
    Guardians,
    Meerkat,
    Dispatch,
}

impl Reader {
    pub const ALL: [Reader; 4] = [Reader::Council, Reader::Guardians, Reader::Meerkat, Reader::Dispatch];
}

#[derive(Debug, Clone, PartialEq, Eq, Deserialize)]
#[serde(try_from = "serde_yaml_ng::Mapping")]
pub struct Readers(Vec<(String, Vec<Reader>)>);

impl Readers {
    pub fn of(&self, path: &str) -> Vec<Reader> {
        let mut found: Vec<Reader> = self
            .0
            .iter()
            .filter(|(prefix, _)| path.starts_with(prefix.as_str()))
            .flat_map(|(_, readers)| readers.iter().copied())
            .collect();
        found.sort();
        found.dedup();
        found
    }
}

impl TryFrom<serde_yaml_ng::Mapping> for Readers {
    type Error = String;

    fn try_from(map: serde_yaml_ng::Mapping) -> Result<Self, String> {
        map.into_iter()
            .map(|(prefix, readers)| {
                let prefix = match prefix {
                    serde_yaml_ng::Value::String(prefix) => prefix,
                    other => return Err(format!("{other:?} is not a directory prefix")),
                };
                if prefix.is_empty() || prefix.starts_with('/') || !prefix.ends_with('/') {
                    return Err(format!("{prefix:?} is not a directory prefix like `council/`"));
                }
                let readers: Vec<Reader> = serde_yaml_ng::from_value(readers)
                    .map_err(|error| format!("{prefix}: {error}"))?;
                if readers.is_empty() {
                    return Err(format!("{prefix}: no reader"));
                }
                let mut unique = readers.clone();
                unique.sort();
                unique.dedup();
                if unique.len() != readers.len() {
                    return Err(format!("{prefix}: a reader is named twice"));
                }
                Ok((prefix, readers))
            })
            .collect::<Result<_, _>>()
            .map(Self)
    }
}

#[derive(Debug, Clone, PartialEq, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Repos {
    pub agenda: AgendaRepo,
    pub code: Vec<CodeRepo>,
    pub design: Vec<RepoName>,
    pub omp: Vec<RepoName>,
}

#[derive(Debug, Clone, PartialEq, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct AgendaRepo {
    pub repo: RepoName,
    pub project: ProjectRef,
}

#[derive(Debug, Clone, PartialEq, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct ProjectRef {
    pub owner: Name,
    pub number: NonZeroU32,
}

#[derive(Debug, Clone, PartialEq, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct CodeRepo {
    pub repo: RepoName,
    pub cwd: Name,
}

#[derive(Debug, Clone, PartialEq, Eq, Hash, PartialOrd, Ord, Deserialize)]
#[serde(try_from = "String")]
pub struct RepoName(String);

impl RepoName {
    pub fn as_str(&self) -> &str {
        &self.0
    }
}

impl fmt::Display for RepoName {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.write_str(&self.0)
    }
}

impl TryFrom<String> for RepoName {
    type Error = String;

    fn try_from(name: String) -> Result<Self, String> {
        let valid = |part: &str| {
            !part.is_empty()
                && part != "."
                && part != ".."
                && part
                    .chars()
                    .all(|c| c.is_ascii_alphanumeric() || matches!(c, '-' | '_' | '.'))
        };
        match name.split_once('/') {
            Some((owner, repo)) if valid(owner) && valid(repo) => Ok(Self(name)),
            _ => Err(format!("{name:?} is not owner/name")),
        }
    }
}

#[derive(Debug, Clone, PartialEq, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Project {
    pub fields: Fields,
}

#[derive(Debug, Clone, PartialEq, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Fields {
    pub status: SelectField<StatusOptions>,
    pub kind: SelectField<KindOptions>,
    pub agenda: TextField,
    pub proposer: SelectField<ProposerOptions>,
}

#[derive(Debug, Clone, PartialEq, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct SelectField<O> {
    pub name: Name,
    pub options: O,
}

#[derive(Debug, Clone, PartialEq, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct TextField {
    pub name: Name,
}

#[derive(Debug, Clone, PartialEq, Deserialize)]
#[serde(deny_unknown_fields, rename_all = "camelCase")]
pub struct StatusOptions {
    pub todo: Name,
    pub in_progress: Name,
    pub done: Name,
    pub superseded: Name,
}

#[derive(Debug, Clone, PartialEq, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct KindOptions {
    pub human: Name,
    pub agenda: Name,
    pub implementation: Name,
}

#[derive(Debug, Clone, PartialEq, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct ProposerOptions {
    pub human: Name,
    pub guardians: Name,
    pub coordination: Name,
}

#[derive(Debug, Clone, PartialEq, Eq, Deserialize)]
#[serde(try_from = "String")]
pub struct Name(String);

impl Name {
    pub fn as_str(&self) -> &str {
        &self.0
    }
}

impl fmt::Display for Name {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.write_str(&self.0)
    }
}

impl TryFrom<String> for Name {
    type Error = String;

    fn try_from(name: String) -> Result<Self, String> {
        if name.trim().is_empty() {
            Err("is empty".to_owned())
        } else {
            Ok(Self(name))
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    const MEERKAT: &str = include_str!("../../../../../../config.example/meerkat/meerkat.yaml");
    const REPOS: &str = include_str!("../../../../../../config.example/shared/repos.yaml");
    const PROJECT: &str = include_str!("../../../../../../config.example/shared/project.yaml");

    fn with_appearance(line: &str) -> Result<Config, ConfigError> {
        let meerkat = MEERKAT
            .lines()
            .map(|l| if l.starts_with("appearance:") { line } else { l })
            .collect::<Vec<_>>()
            .join("\n");
        parse(ConfigText {
            meerkat: &meerkat,
            repos: REPOS,
            project: PROJECT,
        })
    }

    #[test]
    fn the_example_config_parses() {
        let config = parse(ConfigText {
            meerkat: MEERKAT,
            repos: REPOS,
            project: PROJECT,
        })
        .unwrap();
        assert_eq!(config.meerkat.appearance, Appearance::System);
    }

    #[test]
    fn appearance_is_system_light_or_dark() {
        let of = |value: &str| {
            with_appearance(&format!("appearance: {value}")).map(|c| c.meerkat.appearance)
        };
        assert_eq!(of("system"), Ok(Appearance::System));
        assert_eq!(of("light"), Ok(Appearance::Light));
        assert_eq!(of("dark"), Ok(Appearance::Dark));
        let error = of("dim").unwrap_err();
        assert_eq!(error.file, MEERKAT_FILE);
        assert_eq!(error.path, "appearance");
        assert!(
            matches!(&error.message, Problem::Said(said) if said.starts_with("unknown variant `dim`")),
            "{:?}",
            error.message
        );
        assert_eq!(of("Dark").unwrap_err().path, "appearance");
    }

    #[test]
    fn appearance_is_required() {
        let error = with_appearance("").unwrap_err();
        assert_eq!(error.file, MEERKAT_FILE);
        assert!(
            matches!(&error.message, Problem::Said(said) if said.contains("missing field `appearance`")),
            "{:?}",
            error.message
        );
    }
}
