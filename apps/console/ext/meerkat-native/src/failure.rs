
use crate::config::ConfigError;

#[derive(Debug, Clone, PartialEq, Eq)]
pub enum Failure {
    Said(String),
    Unparsable { url: String, error: String },
    NoCredential(NoCredential),
    GraphQlNoData,
    ProjectNotFound { owner: String, number: u64 },
    TreeTruncated { repo: String, head: String },
    Encoding { path: String, encoding: String },
    NotUtf8 { path: String },
    Config(ConfigError),
    ParseStopped(String),
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub enum NoCredential {
    GhFailed(String),
    GhSilent,
    GhCannotRun(String),
    GhTimedOut(u64),
}

impl From<String> for Failure {
    fn from(said: String) -> Self {
        Failure::Said(said)
    }
}
