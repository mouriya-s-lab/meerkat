use std::{cmp::Reverse, collections::BTreeMap};

use jiff::Timestamp;
use nsh_core::prelude::*;
use serde::Serialize;
use ts_rs::TS;

use super::shell::{self, ApiId, ProgramId, Reach, SessionStateId, subject};
use crate::{
    attention::first_line,
    auth::view::StoreView,
    console::{Console, Ready},
    gh::rate::{Api, Bucket},
    programs::{
        Freshness, Prewarm, PrewarmDelta, PrewarmForkRead, PrewarmState, Program, Session,
        SessionState, Usage, UsageView,
    },
    time,
};

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub enum RuntimePrewarmState {
    Warming,
    Ready,
    Failed,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct RuntimeFork {
    id: String,
    subject: String,
    started_at: f64,
    duration_ms: Option<f64>,
    state: SessionStateId,
    error: Option<String>,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct WarmFailure {
    at: String,
    error: Option<String>,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub enum RuntimeFreshness {
    Fresh,
    Incremental,
    RewarmRecommended,
    Stale,
}

impl From<Freshness> for RuntimeFreshness {
    fn from(freshness: Freshness) -> Self {
        match freshness {
            Freshness::Fresh => RuntimeFreshness::Fresh,
            Freshness::Incremental => RuntimeFreshness::Incremental,
            Freshness::RewarmRecommended => RuntimeFreshness::RewarmRecommended,
            Freshness::Stale => RuntimeFreshness::Stale,
        }
    }
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct RuntimeDelta {
    prewarm_commit: String,
    head_commit: String,
    commits_behind: u32,
    changed_files: u32,
    synced: bool,
    diverged: bool,
}

impl From<&PrewarmDelta> for RuntimeDelta {
    fn from(delta: &PrewarmDelta) -> Self {
        RuntimeDelta {
            prewarm_commit: delta.prewarm_commit.clone(),
            head_commit: delta.head_commit.clone(),
            commits_behind: delta.commits_behind,
            changed_files: delta.changed_files,
            synced: delta.synced,
            diverged: delta.diverged,
        }
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct RuntimeForkRead {
    prewarm_read_bytes: f64,
    prewarm_context_tokens: f64,
    fork_samples: u32,
    avg_fork_read_ratio: f64,
    max_fork_read_ratio: f64,
}

impl From<PrewarmForkRead> for RuntimeForkRead {
    fn from(fork_read: PrewarmForkRead) -> Self {
        RuntimeForkRead {
            prewarm_read_bytes: fork_read.prewarm_read_bytes as f64,
            prewarm_context_tokens: fork_read.prewarm_context_tokens as f64,
            fork_samples: fork_read.fork_samples,
            avg_fork_read_ratio: fork_read.avg_fork_read_ratio,
            max_fork_read_ratio: fork_read.max_fork_read_ratio,
        }
    }
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct RuntimePrewarm {
    id: String,
    agent: String,
    repo: String,
    model: String,
    session: Option<String>,
    state: RuntimePrewarmState,
    freshness: Option<RuntimeFreshness>,
    delta: Option<RuntimeDelta>,
    fork_read: Option<RuntimeForkRead>,
    stale: bool,
    stale_reason: String,
    summary_fallback: bool,
    error: Option<String>,
    last_failure: Option<WarmFailure>,
    warmed_at: Option<String>,
    warmed_ms: Option<f64>,
    fork_count: usize,
    failed_forks: usize,
    usage: Option<UsageView>,
    forks: Vec<RuntimeFork>,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct RuntimeHealth {
    program: ProgramId,
    reach: Reach,
    short_version: Option<String>,
    uptime_ms: Option<f64>,
    checked_at: Option<f64>,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct RuntimeBucket {
    api: ApiId,
    limit: String,
    remaining: String,
    used_share: f64,
    reset: u64,
    low: bool,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct RuntimeView {
    hours: u32,
    prewarms: Vec<RuntimePrewarm>,
    ready: usize,
    incremental: usize,
    stale: usize,
    oldest_warm: Option<f64>,
    forks: usize,
    programs: Vec<RuntimeHealth>,
    buckets: Vec<RuntimeBucket>,
    limited_sessions: usize,
    auth: Vec<StoreView>,
}

crate::js_out!(RuntimeView);

fn bucket_view(api: Api, bucket: Bucket, threshold: u8) -> RuntimeBucket {
    let used = bucket.limit.saturating_sub(bucket.remaining);
    let permille = u128::from(used) * 1000 / u128::from(bucket.limit.max(1));
    RuntimeBucket {
        api: api.into(),
        limit: bucket.limit.to_string(),
        remaining: bucket.remaining.to_string(),
        used_share: permille as f64 / 1000.0,
        reset: bucket.reset,
        low: bucket.below(threshold),
    }
}

fn prewarms_view(prewarms: &[Prewarm], sessions: &[Session], since: f64) -> Vec<RuntimePrewarm> {
    let mut children = BTreeMap::<&str, Vec<(Timestamp, &Session)>>::new();
    for s in sessions {
        if let (Some(parent), Some(at)) = (s.parent.as_deref(), time::parse(&s.started_at))
            && at.as_millisecond() as f64 >= since
        {
            children.entry(parent).or_default().push((at, s));
        }
    }
    for forks in children.values_mut() {
        forks.sort_by_key(|(at, _)| Reverse(*at));
    }
    let mut ordered: Vec<_> = prewarms
        .iter()
        .map(|p| (p, p.warmed_at.as_deref().and_then(time::parse)))
        .collect();
    ordered.sort_by_key(|(p, at)| (&p.repo, &p.agent, Reverse(*at)));
    ordered
        .into_iter()
        .map(|(p, at)| {
            let forks = p
                .session
                .as_deref()
                .and_then(|s| children.get(s))
                .map(Vec::as_slice)
                .unwrap_or_default();
            RuntimePrewarm {
                id: p.id.clone(),
                agent: p.agent.clone(),
                repo: p.repo.clone(),
                model: p.model.clone(),
                session: p.session.clone(),
                state: match p.state {
                    PrewarmState::Warming => RuntimePrewarmState::Warming,
                    PrewarmState::Ready => RuntimePrewarmState::Ready,
                    PrewarmState::Failed => RuntimePrewarmState::Failed,
                },
                freshness: p.effective_freshness().map(RuntimeFreshness::from),
                delta: p.delta.as_ref().map(RuntimeDelta::from),
                fork_read: p.fork_read.map(RuntimeForkRead::from),
                stale: p.needs_rewarm(),
                stale_reason: p.stale_reason.clone(),
                summary_fallback: p.summary_fallback,
                error: p.error.clone(),
                last_failure: p.rewarm_failed().map(|last| WarmFailure {
                    at: last.at.clone(),
                    error: last.error.clone(),
                }),
                warmed_at: p.warmed_at.clone(),
                warmed_ms: at.map(|at| at.as_millisecond() as f64),
                fork_count: forks.len(),
                failed_forks: forks
                    .iter()
                    .filter(|(_, s)| s.state == SessionState::Failed)
                    .count(),
                usage: Usage::sum(forks.iter().filter_map(|(_, s)| s.usage.as_ref())).map(UsageView::from),
                forks: forks
                    .iter()
                    .take(8)
                    .map(|(at, s)| {
                        let started_at = at.as_millisecond() as f64;
                        RuntimeFork {
                            id: s.id.clone(),
                            subject: subject(s),
                            started_at,
                            duration_ms: s
                                .ended_at
                                .as_deref()
                                .and_then(time::parse_ms)
                                .map(|end| end - started_at),
                            state: s.state.into(),
                            error: s.error.as_deref().map(|e| first_line(e).to_owned()),
                        }
                    })
                    .collect(),
            }
        })
        .collect()
}

fn build(ready: &Ready, now: f64) -> RuntimeView {
    let hours = ready.config.attention.session_failure_hours.get();
    let since = now - f64::from(hours) * 3_600_000.0;
    let prewarms = prewarms_view(
        ready
            .store
            .prewarms
            .data()
            .map(Vec::as_slice)
            .unwrap_or_default(),
        ready
            .store
            .program(Program::Qa)
            .sessions
            .data()
            .map(Vec::as_slice)
            .unwrap_or_default(),
        since,
    );
    let mut limited_sessions = 0;
    let programs = [Program::Council, Program::Qa]
        .into_iter()
        .map(|program| {
            let slots = ready.store.program(program);
            let health = &slots.health;
            limited_sessions += slots
                .sessions
                .data()
                .into_iter()
                .flatten()
                .filter(|s| {
                    s.error.as_deref().is_some_and(|e| e.contains("429"))
                        && time::parse_ms(&s.started_at).is_some_and(|at| at >= since)
                })
                .count();
            RuntimeHealth {
                program: program.into(),
                reach: if health.failed() {
                    Reach::Unreachable
                } else if health.value.is_some() {
                    Reach::Online
                } else {
                    Reach::Checking
                },
                short_version: health.data().map(|h| h.short_version().to_owned()),
                uptime_ms: health
                    .data()
                    .and_then(|h| time::parse_ms(&h.started_at))
                    .map(|at| (now - at).max(0.0)),
                checked_at: health.value.as_ref().map(|l| l.at),
            }
        })
        .collect();
    RuntimeView {
        hours,
        ready: prewarms
            .iter()
            .filter(|p| p.state == RuntimePrewarmState::Ready)
            .count(),
        incremental: prewarms
            .iter()
            .filter(|p| p.freshness == Some(RuntimeFreshness::Incremental))
            .count(),
        stale: prewarms.iter().filter(|p| p.stale).count(),
        oldest_warm: prewarms.iter().filter_map(|p| p.warmed_ms).reduce(f64::min),
        forks: prewarms.iter().map(|p| p.fork_count).sum(),
        prewarms,
        programs,
        buckets: ready
            .store
            .rate
            .data()
            .into_iter()
            .flat_map(|r| r.buckets())
            .map(|(api, b)| bucket_view(api, b, ready.config.attention.rate_limit_percent.get()))
            .collect(),
        limited_sessions,
        auth: shell::auth_stores(ready),
    }
}

#[module]
pub struct Runtime;

#[module]
impl Runtime {
    pub fn view(console: Instance<Console>, now: f64) -> Option<RuntimeView> {
        console.with(|console| console.ready().map(|ready| build(ready, now)))
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::json;

    #[test]
    fn used_share_handles_huge_and_empty_buckets() {
        let bucket = |limit, remaining| {
            bucket_view(
                Api::Rest,
                Bucket {
                    limit,
                    remaining,
                    reset: 0,
                },
                10,
            )
        };
        assert_eq!(bucket(u64::MAX, u64::MAX / 2).used_share, 0.5);
        assert_eq!(bucket(0, 0).used_share, 0.0);
        assert_eq!(bucket(3, 5).used_share, 0.0);
    }

    #[test]
    fn fork_membership_and_chronology_use_parsed_instants() {
        let prewarm = |id, session, at| {
            serde_json::from_value(json!({"id":id,"agent":"g","repo":"r","model":"m","session":session,"state":"warming","stale":true,"warmedAt":at,"lastWarm":{"at":"2026-11-07T10:01:00Z","outcome":"failed","error":"busy"}})).unwrap()
        };
        let session = |id, parent, at| {
            serde_json::from_value(json!({"id":id,"parent":parent,"startedAt":at,"state":"failed","kind":"question","label":"question x","model":"m"})).unwrap()
        };
        let start = "2026-11-07T10:00:00Z";
        let later = "2026-11-07T10:00:00.5Z";
        let newest = "2026-11-07T10:00:00.500000001Z";
        let prewarms = [
            prewarm("early", Some("p"), start),
            prewarm("late", None, later),
            prewarm("latest", None, newest),
        ];
        let sessions = [
            session("equal", Some("p"), start),
            session("late", Some("p"), later),
            session("newest", Some("p"), newest),
            session("old", Some("p"), "2026-11-07T09:59:59.999999999Z"),
            session("unrelated", Some("early"), later),
            session("root", None, later),
        ];
        let rows = prewarms_view(&prewarms, &sessions, time::parse_ms(start).unwrap());
        assert_eq!(
            rows.iter().map(|b| b.id.as_str()).collect::<Vec<_>>(),
            ["latest", "late", "early"]
        );
        assert_eq!(rows[0].fork_count, 0);
        let b = &rows[2];
        assert_eq!(
            b.forks.iter().map(|s| s.id.as_str()).collect::<Vec<_>>(),
            ["newest", "late", "equal"]
        );
        assert_eq!((b.fork_count, b.failed_forks), (3, 3));
        assert!(b.stale && b.state == RuntimePrewarmState::Warming);
        assert_eq!(
            b.last_failure.as_ref().unwrap().error.as_deref(),
            Some("busy")
        );
    }

    #[test]
    fn a_prewarm_card_sums_the_cache_usage_of_its_forks_in_the_window() {
        let prewarm: Prewarm = serde_json::from_value(json!({"id":"b","agent":"g","repo":"r","model":"m","session":"p","state":"ready","stale":false,"warmedAt":"2026-11-07T10:00:00Z","summaryFallback":true})).unwrap();
        let session = |id: &str, at: &str, usage: serde_json::Value| {
            serde_json::from_value::<Session>(json!({"id":id,"parent":"p","startedAt":at,"state":"done","kind":"lookup","label":id,"model":"m","usage":usage})).unwrap()
        };
        let sessions = [
            session("a", "2026-11-07T10:10:00Z", json!({"inputTokens":100,"cacheReadTokens":800,"cacheWriteTokens":100,"cacheHitRatio":0.8})),
            session("b", "2026-11-07T10:20:00Z", json!({"inputTokens":300,"cacheReadTokens":600,"cacheWriteTokens":100,"cacheHitRatio":0.6})),
            session("old", "2026-11-07T09:00:00Z", json!({"inputTokens":1000,"cacheReadTokens":0,"cacheWriteTokens":0,"cacheHitRatio":0.0})),
        ];
        let rows = prewarms_view(&[prewarm], &sessions, time::parse_ms("2026-11-07T10:00:00Z").unwrap());
        let usage = rows[0].usage.unwrap();
        assert_eq!((usage.input_tokens, usage.cache_read_tokens, usage.cache_write_tokens), (400., 1400., 200.));
        assert_eq!(usage.cache_hit_ratio, 0.7);
        assert!(rows[0].summary_fallback);
        assert_eq!(prewarms_view(&[], &sessions, 0.0), []);
    }

    #[test]
    fn prewarms_view_maps_freshness_delta_fork_read_and_defaults() {
        let incremental: Prewarm = serde_json::from_value(json!({
            "id": "inc",
            "agent": "g",
            "repo": "r",
            "model": "m",
            "session": "p1",
            "state": "ready",
            "freshness": "incremental",
            "delta": {
                "prewarmCommit": "1111111",
                "headCommit": "2222222",
                "commitsBehind": 3,
                "changedFiles": 4,
                "synced": true,
                "diverged": false
            },
            "forkRead": {
                "prewarmReadBytes": 16384,
                "prewarmContextTokens": 4200,
                "forkSamples": 2,
                "avgForkReadRatio": 0.12,
                "maxForkReadRatio": 0.18
            },
            "stale": false,
            "staleReason": "branch main moved 1111111 -> 2222222",
            "warmedAt": "2026-11-07T10:20:00Z"
        }))
        .unwrap();
        let recommended: Prewarm = serde_json::from_value(json!({
            "id": "rec",
            "agent": "g",
            "repo": "r",
            "model": "m",
            "session": "p2",
            "state": "ready",
            "freshness": "rewarm_recommended",
            "stale": true,
            "staleReason": "fork read ratio 42% reached threshold 35%",
            "warmedAt": "2026-11-07T10:15:00Z"
        }))
        .unwrap();
        let stale_only: Prewarm = serde_json::from_value(json!({
            "id": "old",
            "agent": "g",
            "repo": "r",
            "model": "m",
            "session": "p3",
            "state": "ready",
            "stale": true,
            "staleReason": "branch main moved",
            "warmedAt": "2026-11-07T10:10:00Z"
        }))
        .unwrap();
        let rows = prewarms_view(&[incremental, recommended, stale_only], &[], 0.0);
        assert_eq!(rows[0].freshness, Some(RuntimeFreshness::Incremental));
        assert!(!rows[0].stale);
        assert_eq!(rows[0].delta.as_ref().unwrap().commits_behind, 3);
        assert_eq!(rows[0].delta.as_ref().unwrap().changed_files, 4);
        assert_eq!(rows[0].fork_read.unwrap().prewarm_read_bytes, 16384.0);
        assert_eq!(rows[0].fork_read.unwrap().avg_fork_read_ratio, 0.12);
        assert_eq!(rows[1].freshness, Some(RuntimeFreshness::RewarmRecommended));
        assert!(rows[1].stale);
        assert_eq!(rows[2].freshness, Some(RuntimeFreshness::Stale));
        assert!(rows[2].stale);
        assert!(rows[2].delta.is_none());
        assert!(rows[2].fork_read.is_none());
    }
}
