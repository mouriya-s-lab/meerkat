pub mod detail;
pub mod histogram;
pub mod overview;
pub mod implementations;
pub mod log;
pub mod runtime;
pub mod shell;
pub mod sessions;
pub mod issues;

use serde::Serialize;
use ts_rs::TS;

use crate::{
    config::{ConfigError, Problem},
    failure::{Failure, NoCredential},
};

#[derive(Debug, Clone, PartialEq, Eq, Serialize, TS)]
#[serde(tag = "kind", rename_all = "camelCase")]
pub enum FailureView {
    Said { text: String },
    Unparsable { url: String, error: String },
    GhFailed { error: String },
    GhSilent,
    GhCannotRun { error: String },
    GhTimedOut { seconds: u64 },
    GraphQlNoData,
    ProjectNotFound { owner: String, number: u64 },
    TreeTruncated { repo: String, head: String },
    Encoding { path: String, encoding: String },
    NotUtf8 { path: String },
    Config { error: ConfigErrorView },
    ParseStopped { error: String },
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct ConfigErrorView {
    pub file: String,
    pub path: String,
    pub problem: ProblemView,
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, TS)]
#[serde(tag = "kind", rename_all = "camelCase")]
pub enum ProblemView {
    Said { text: String },
    NotUtf8 { error: String },
    DirUnset,
    NotJson { error: String },
    NotString { found: String },
    NotFontList { quoted: String },
    NotLength { quoted: String },
    NotColor { quoted: String },
    NotObject { found: String },
    MissingToken,
    UnknownToken,
    Unreachable { failure: Box<FailureView> },
}

impl From<&Failure> for FailureView {
    fn from(failure: &Failure) -> Self {
        match failure {
            Failure::Said(text) => FailureView::Said { text: text.clone() },
            Failure::Unparsable { url, error } => FailureView::Unparsable {
                url: url.clone(),
                error: error.clone(),
            },
            Failure::NoCredential(NoCredential::GhFailed(error)) => FailureView::GhFailed { error: error.clone() },
            Failure::NoCredential(NoCredential::GhSilent) => FailureView::GhSilent,
            Failure::NoCredential(NoCredential::GhCannotRun(error)) => FailureView::GhCannotRun { error: error.clone() },
            Failure::NoCredential(NoCredential::GhTimedOut(seconds)) => FailureView::GhTimedOut { seconds: *seconds },
            Failure::GraphQlNoData => FailureView::GraphQlNoData,
            Failure::ProjectNotFound { owner, number } => FailureView::ProjectNotFound {
                owner: owner.clone(),
                number: *number,
            },
            Failure::TreeTruncated { repo, head } => FailureView::TreeTruncated {
                repo: repo.clone(),
                head: head.clone(),
            },
            Failure::Encoding { path, encoding } => FailureView::Encoding {
                path: path.clone(),
                encoding: encoding.clone(),
            },
            Failure::NotUtf8 { path } => FailureView::NotUtf8 { path: path.clone() },
            Failure::Config(error) => FailureView::Config { error: error.into() },
            Failure::ParseStopped(error) => FailureView::ParseStopped { error: error.clone() },
        }
    }
}

impl From<&ConfigError> for ConfigErrorView {
    fn from(error: &ConfigError) -> Self {
        Self {
            file: error.file.clone(),
            path: error.path.clone(),
            problem: (&error.message).into(),
        }
    }
}

impl From<&Problem> for ProblemView {
    fn from(problem: &Problem) -> Self {
        match problem {
            Problem::Said(text) => ProblemView::Said { text: text.clone() },
            Problem::NotUtf8(error) => ProblemView::NotUtf8 { error: error.clone() },
            Problem::DirUnset => ProblemView::DirUnset,
            Problem::NotJson(error) => ProblemView::NotJson { error: error.clone() },
            Problem::NotString(found) => ProblemView::NotString { found: found.clone() },
            Problem::NotFontList(value) => ProblemView::NotFontList {
                quoted: format!("{value:?}"),
            },
            Problem::NotLength(value) => ProblemView::NotLength {
                quoted: format!("{value:?}"),
            },
            Problem::NotColor(value) => ProblemView::NotColor {
                quoted: format!("{value:?}"),
            },
            Problem::NotObject(found) => ProblemView::NotObject { found: found.clone() },
            Problem::MissingToken => ProblemView::MissingToken,
            Problem::UnknownToken => ProblemView::UnknownToken,
            Problem::Unreachable(failure) => ProblemView::Unreachable {
                failure: Box::new(failure.as_ref().into()),
            },
        }
    }
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct SourceState {
    pub loaded: bool,
    pub at: Option<f64>,
    pub error: Option<FailureView>,
    pub loading: bool,
}

crate::js_out!(FailureView, ConfigErrorView, ProblemView, SourceState);
