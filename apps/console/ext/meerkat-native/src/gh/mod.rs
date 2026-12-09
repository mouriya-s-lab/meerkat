
mod client;
pub mod comments;
pub mod implementations;
pub mod markers;
pub mod project;
pub mod rate;

use std::fmt;

pub use client::GitHub;

use crate::config::RepoName;

#[derive(Debug, Clone, PartialEq, Eq, Hash, PartialOrd, Ord)]
pub struct IssueRef {
    pub repo: RepoName,
    pub number: u64,
}

impl fmt::Display for IssueRef {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        write!(f, "{}#{}", self.repo, self.number)
    }
}

impl TryFrom<String> for IssueRef {
    type Error = String;

    fn try_from(text: String) -> Result<Self, String> {
        let invalid = || format!("{text:?} is not owner/name#n");
        let (repo, number) = text.split_once('#').ok_or_else(invalid)?;
        if number.is_empty() || !number.bytes().all(|b| b.is_ascii_digit()) {
            return Err(invalid());
        }
        let number: u64 = number.parse().map_err(|_| invalid())?;
        if number == 0 {
            return Err(invalid());
        }
        let repo = RepoName::try_from(repo.to_owned())?;
        Ok(Self { repo, number })
    }
}

pub(crate) fn null_default<'de, D, T>(deserializer: D) -> Result<T, D::Error>
where
    D: serde::Deserializer<'de>,
    T: serde::Deserialize<'de> + Default,
{
    Ok(<Option<T> as serde::Deserialize>::deserialize(deserializer)?.unwrap_or_default())
}

pub fn encode_segment(text: &str) -> String {
    let mut out = String::with_capacity(text.len());
    for byte in text.bytes() {
        if byte.is_ascii_alphanumeric() || matches!(byte, b'-' | b'.' | b'_' | b'~') {
            out.push(byte as char);
        } else {
            out.push_str(&format!("%{byte:02X}"));
        }
    }
    out
}

pub fn encode_path(path: &str) -> String {
    path.split('/').map(encode_segment).collect::<Vec<_>>().join("/")
}

impl<'de> serde::Deserialize<'de> for IssueRef {
    fn deserialize<D: serde::Deserializer<'de>>(deserializer: D) -> Result<Self, D::Error> {
        let text = String::deserialize(deserializer)?;
        IssueRef::try_from(text).map_err(serde::de::Error::custom)
    }
}

impl serde::Serialize for IssueRef {
    fn serialize<S: serde::Serializer>(&self, serializer: S) -> Result<S::Ok, S::Error> {
        serializer.collect_str(self)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn issue_refs_need_a_repository_and_a_positive_number() {
        let parse = |text: &str| IssueRef::try_from(text.to_owned());
        assert_eq!(parse("o/r#7").unwrap().number, 7);
        assert!(parse("o/r#0").is_err());
        assert!(parse("o/r#+7").is_err());
        assert!(parse("o/r#").is_err());
        assert!(parse("./r#1").is_err());
        assert!(parse("o/..#1").is_err());
    }

    #[test]
    fn segments_are_percent_encoded() {
        assert_eq!(encode_segment("feature/x y"), "feature%2Fx%20y");
        assert_eq!(encode_segment("main"), "main");
        assert_eq!(encode_path("council/omp/prompts/议.md"), "council/omp/prompts/%E8%AE%AE.md");
        assert_eq!(encode_path("a?b#c"), "a%3Fb%23c");
    }
}
