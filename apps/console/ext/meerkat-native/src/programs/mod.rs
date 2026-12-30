
use nsh_core::prelude::HttpRequest;
use serde::{Deserialize, Serialize};
use ts_rs::TS;

use crate::{config::BaseUrl, failure::Failure, gh::IssueRef, http, views::FailureView};

#[derive(Debug, Clone, Copy, PartialEq, Eq, PartialOrd, Ord, Hash)]
pub enum Program {
    Council,
    Qa,
}

#[derive(Debug, Clone, PartialEq, Eq, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct Health {
    pub component: String,
    pub version: String,
    pub started_at: String,
}

impl Health {
    pub fn short_version(&self) -> &str {
        let mut parts = self.version.rsplitn(3, '-');
        let (Some(sha), Some(time), Some(_)) = (parts.next(), parts.next(), parts.next()) else {
            return &self.version;
        };
        let time = time.rsplit('.').next().unwrap_or(time);
        let is_sha = sha.len() == 12 && sha.bytes().all(|b| b.is_ascii_hexdigit());
        let is_time = time.len() == 14 && time.bytes().all(|b| b.is_ascii_digit());
        if is_sha && is_time { sha } else { &self.version }
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Hash, Deserialize)]
#[serde(rename_all = "snake_case")]
pub enum Freshness {
    Fresh,
    Incremental,
    RewarmRecommended,
    Stale,
}

#[derive(Debug, Clone, PartialEq, Eq, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct PrewarmDelta {
    #[serde(default)]
    pub prewarm_commit: String,
    #[serde(default)]
    pub head_commit: String,
    #[serde(default)]
    pub commits_behind: u32,
    #[serde(default)]
    pub changed_files: u32,
    #[serde(default)]
    pub synced: bool,
    #[serde(default)]
    pub diverged: bool,
}

#[derive(Debug, Clone, Copy, PartialEq, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct PrewarmForkRead {
    #[serde(default)]
    pub prewarm_read_bytes: u64,
    #[serde(default)]
    pub prewarm_context_tokens: u64,
    #[serde(default)]
    pub fork_samples: u32,
    #[serde(default)]
    pub avg_fork_read_ratio: f64,
    #[serde(default)]
    pub max_fork_read_ratio: f64,
}

#[derive(Debug, Clone, PartialEq, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct Prewarm {
    pub id: String,
    pub agent: String,
    pub repo: String,
    pub model: String,
    pub state: PrewarmState,
    pub session: Option<String>,
    pub warmed_at: Option<String>,
    pub error: Option<String>,
    #[serde(default)]
    pub freshness: Option<Freshness>,
    #[serde(default)]
    pub delta: Option<PrewarmDelta>,
    #[serde(default)]
    pub fork_read: Option<PrewarmForkRead>,
    pub stale: bool,
    #[serde(default)]
    pub stale_reason: String,
    #[serde(default)]
    pub last_warm: Option<LastWarm>,
    #[serde(default)]
    pub summary_fallback: bool,
}

#[derive(Debug, Clone, PartialEq, Eq, Deserialize)]
pub struct LastWarm {
    pub at: String,
    pub outcome: WarmOutcome,
    #[serde(default)]
    pub error: Option<String>,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum WarmOutcome {
    Done,
    Failed,
}

impl Prewarm {
    pub fn rewarm_failed(&self) -> Option<&LastWarm> {
        self.last_warm
            .as_ref()
            .filter(|last| last.outcome == WarmOutcome::Failed)
    }

    pub fn effective_freshness(&self) -> Option<Freshness> {
        self.freshness.or_else(|| {
            (self.state == PrewarmState::Ready).then_some(if self.stale {
                Freshness::Stale
            } else {
                Freshness::Fresh
            })
        })
    }

    pub fn needs_rewarm(&self) -> bool {
        match self.freshness {
            Some(Freshness::Stale | Freshness::RewarmRecommended) => true,
            Some(Freshness::Fresh | Freshness::Incremental) => false,
            None => self.stale,
        }
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Hash, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum PrewarmState {
    Warming,
    Ready,
    Failed,
}

#[derive(Debug, Clone, Copy, PartialEq, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct Usage {
    pub input_tokens: u64,
    pub cache_read_tokens: u64,
    pub cache_write_tokens: u64,
    pub cache_hit_ratio: f64,
}

#[derive(Debug, Clone, Copy, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct UsageView {
    pub input_tokens: f64,
    pub cache_read_tokens: f64,
    pub cache_write_tokens: f64,
    pub cache_hit_ratio: f64,
}

impl From<Usage> for UsageView {
    fn from(usage: Usage) -> Self {
        UsageView {
            input_tokens: usage.input_tokens as f64,
            cache_read_tokens: usage.cache_read_tokens as f64,
            cache_write_tokens: usage.cache_write_tokens as f64,
            cache_hit_ratio: usage.cache_hit_ratio,
        }
    }
}

impl Usage {
    pub fn of(input_tokens: u64, cache_read_tokens: u64, cache_write_tokens: u64) -> Option<Usage> {
        let total = input_tokens + cache_read_tokens + cache_write_tokens;
        (total > 0).then(|| Usage {
            input_tokens,
            cache_read_tokens,
            cache_write_tokens,
            cache_hit_ratio: cache_read_tokens as f64 / total as f64,
        })
    }

    pub fn sum<'a>(usages: impl IntoIterator<Item = &'a Usage>) -> Option<Usage> {
        let (input, read, write) = usages.into_iter().fold((0, 0, 0), |(i, r, w), u| {
            (i + u.input_tokens, r + u.cache_read_tokens, w + u.cache_write_tokens)
        });
        Usage::of(input, read, write)
    }
}

#[derive(Debug, Clone, PartialEq, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct Session {
    pub id: String,
    pub kind: String,
    pub label: String,
    pub model: String,
    pub started_at: String,
    pub ended_at: Option<String>,
    pub state: SessionState,
    pub error: Option<String>,
    #[serde(rename = "ref")]
    pub reference: Option<IssueRef>,
    #[serde(deserialize_with = "Option::deserialize")]
    pub parent: Option<String>,
    #[serde(default)]
    pub usage: Option<Usage>,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum RewarmOutcome {
    Started,
    Warming,
    Unknown,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum SessionState {
    Running,
    Done,
    Failed,
}

#[derive(Debug, Clone, PartialEq, Eq, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct QueueEntry {
    #[serde(rename = "ref")]
    pub reference: IssueRef,
    pub agenda: Option<String>,
    pub kind: IssueKind,
    pub status: Option<String>,
    pub blocked_by: Vec<IssueRef>,
    pub state: QueueState,
    pub notes: Vec<String>,
    pub review: Option<ReviewProgress>,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Deserialize)]
pub enum IssueKind {
    User,
    Proposal,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Hash, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum QueueState {
    Decided,
    Superseded,
    Closed,
    Blocked,
    Held,
    Deliberating,
    Interrupted,
    Failed,
    Ready,
}

impl QueueState {
    pub fn finished(self) -> bool {
        match self {
            QueueState::Decided | QueueState::Superseded | QueueState::Closed => true,
            QueueState::Blocked
            | QueueState::Held
            | QueueState::Deliberating
            | QueueState::Interrupted
            | QueueState::Failed
            | QueueState::Ready => false,
        }
    }
}

#[derive(Debug, Clone, PartialEq, Eq, Deserialize)]
pub struct ReviewProgress {
    pub round: u32,
    pub version: Option<u32>,
    pub votes: Vec<String>,
    pub pending: Vec<String>,
}

const SESSION_WINDOW: u32 = 200;

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(tag = "kind", rename_all = "camelCase")]
pub enum QueueActionView {
    Accepted,
    Unauthorized,
    Conflict { message: String },
    UnknownIssue { message: String },
    Rejected { status: u16, message: String },
    Transport { error: FailureView },
    NotAnIssue,
    NotReady,
}

crate::js_out!(QueueActionView, UsageView);

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct ProgramClient {
    pub program: Program,
    pub base: BaseUrl,
    token: Option<String>,
}

pub fn error_body(body: &[u8]) -> (String, String) {
    #[derive(Deserialize)]
    struct ErrorBody {
        #[serde(default)]
        error: String,
        #[serde(default)]
        message: String,
    }
    match serde_json::from_slice::<ErrorBody>(body) {
        Ok(ErrorBody { error, message }) => (error, message),
        Err(_) => (String::new(), String::from_utf8_lossy(body).trim().chars().take(200).collect()),
    }
}

pub fn queue_outcome(status: u16, body: &[u8]) -> QueueActionView {
    let (_, message) = error_body(body);
    match status {
        202 => QueueActionView::Accepted,
        401 => QueueActionView::Unauthorized,
        404 => QueueActionView::UnknownIssue { message },
        409 => QueueActionView::Conflict { message },
        _ => QueueActionView::Rejected { status, message },
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Method {
    Get,
    Post,
    Delete,
}

impl Method {
    fn name(self) -> &'static str {
        match self {
            Method::Get => "GET",
            Method::Post => "POST",
            Method::Delete => "DELETE",
        }
    }

    fn mutating(self) -> bool {
        match self {
            Method::Get => false,
            Method::Post | Method::Delete => true,
        }
    }
}

impl ProgramClient {
    pub fn new(program: Program, base: BaseUrl, token: Option<String>) -> Self {
        Self { program, base, token }
    }

    pub fn request(&self, method: Method, path: &str) -> HttpRequest {
        let request = HttpRequest::new(method.name(), self.base.join(path));
        match self.token.as_deref().filter(|_| method.mutating()) {
            Some(token) => request.header("Authorization", format!("Bearer {token}")),
            None => request,
        }
    }

    pub fn json_request<B: Serialize>(&self, method: Method, path: &str, body: &B) -> HttpRequest {
        self.request(method, path)
            .header("Content-Type", "application/json")
            .body(serde_json::to_vec(body).expect("request bodies serialize"))
    }

    async fn get<T: serde::de::DeserializeOwned>(&self, path: &str) -> Result<T, Failure> {
        http::json(self.request(Method::Get, path)).await
    }

    pub async fn rebuild_queue(&self) -> QueueActionView {
        match http::send(self.request(Method::Post, "/v1/queue/rebuild")).await {
            Ok(response) => queue_outcome(response.status(), &response.body),
            Err(failure) => QueueActionView::Transport { error: FailureView::from(&failure) },
        }
    }

    pub async fn retry_review(&self, number: u64) -> QueueActionView {
        match http::send(self.request(Method::Post, &format!("/v1/queue/{number}/retry"))).await {
            Ok(response) => queue_outcome(response.status(), &response.body),
            Err(failure) => QueueActionView::Transport { error: FailureView::from(&failure) },
        }
    }

    pub async fn health(&self) -> Result<Health, Failure> {
        self.get("/v1/health").await
    }

    pub async fn sessions(&self) -> Result<Vec<Session>, Failure> {
        self.get(&format!("/v1/sessions?limit={SESSION_WINDOW}")).await
    }

    pub async fn prewarms(&self) -> Result<Vec<Prewarm>, Failure> {
        self.get("/v1/prewarms").await
    }

    pub async fn queue(&self) -> Result<Vec<QueueEntry>, Failure> {
        self.get("/v1/queue").await
    }

    pub async fn rewarm(&self, prewarm: &str) -> Result<RewarmOutcome, Failure> {
        let request = self.request(Method::Post, &format!("/v1/prewarms/{prewarm}/rewarm")).body(Vec::new());
        let url = request.url.clone();
        let response = http::send(request).await?;
        match response.status() {
            202 => Ok(RewarmOutcome::Started),
            409 => Ok(RewarmOutcome::Warming),
            404 => Ok(RewarmOutcome::Unknown),
            _ => Err(http::failure(&url, &response)),
        }
    }

    pub async fn log(&self, session: &str) -> Result<Vec<u8>, Failure> {
        http::bytes(HttpRequest::get(self.session_log_url(session))).await
    }

    pub fn session_log_url(&self, session: &str) -> String {
        self.base.join(&format!("/v1/sessions/{session}/log"))
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    const ROW: &str = r#"{"id":"01a1b2d6","kind":"lookup","label":"ClaudeHigh","model":"m","startedAt":"2026-11-06T21:49:17.496Z","endedAt":null,"state":"done","error":null,"ref":"mouriya-s-lab/meerkat-e2e-agenda#1""#;

    #[test]
    fn a_session_row_names_its_parent() {
        let fork: Session = serde_json::from_str(&format!(r#"{ROW},"parent":"01a1b2d4"}}"#)).unwrap();
        assert_eq!(fork.parent.as_deref(), Some("01a1b2d4"));
        let root: Session = serde_json::from_str(&format!(r#"{ROW},"parent":null}}"#)).unwrap();
        assert_eq!(root.parent, None);
    }

    #[test]
    fn a_session_row_without_parent_does_not_parse() {
        let error = serde_json::from_str::<Session>(&format!("{ROW}}}"))
            .unwrap_err()
            .to_string();
        assert!(error.contains("missing field `parent`"), "{error}");
    }

    fn health(version: &str) -> Health {
        Health { component: "c".to_owned(), version: version.to_owned(), started_at: String::new() }
    }

    #[test]
    fn a_pseudo_version_is_shown_as_its_commit() {
        assert_eq!(health("v0.0.0-20261107094158-26d918bf99ed").short_version(), "26d918bf99ed");
        assert_eq!(health("v1.2.4-0.20261107094158-26d918bf99ed").short_version(), "26d918bf99ed");
        assert_eq!(health("v1.2.3-pre.0.20261107094158-26d918bf99ed").short_version(), "26d918bf99ed");
    }

    #[test]
    fn other_versions_are_shown_as_they_are() {
        for version in ["v0.3.1", "v1.0.0-rc.1", "v0.0.0-2026-26d918bf99ed", "dev"] {
            assert_eq!(health(version).short_version(), version);
        }
    }
}
