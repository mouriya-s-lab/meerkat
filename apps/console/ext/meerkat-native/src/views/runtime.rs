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
    programs::{Base, BaseState, Program, Session, SessionState, Usage, UsageView},
    time,
};

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub enum RuntimeBaseState {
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

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct RuntimeBase {
    id: String,
    guardian: String,
    repo: String,
    model: String,
    session: Option<String>,
    state: RuntimeBaseState,
    stale: bool,
    stale_reason: String,
    fork_degraded: bool,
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
    bases: Vec<RuntimeBase>,
    ready: usize,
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

fn bases_view(bases: &[Base], sessions: &[Session], since: f64) -> Vec<RuntimeBase> {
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
    let mut ordered: Vec<_> = bases
        .iter()
        .map(|b| (b, b.warmed_at.as_deref().and_then(time::parse)))
        .collect();
    ordered.sort_by_key(|(b, at)| (&b.repo, &b.guardian, Reverse(*at)));
    ordered
        .into_iter()
        .map(|(b, at)| {
            let forks = b
                .session
                .as_deref()
                .and_then(|s| children.get(s))
                .map(Vec::as_slice)
                .unwrap_or_default();
            RuntimeBase {
                id: b.id.clone(),
                guardian: b.guardian.clone(),
                repo: b.repo.clone(),
                model: b.model.clone(),
                session: b.session.clone(),
                state: match b.state {
                    BaseState::Warming => RuntimeBaseState::Warming,
                    BaseState::Ready => RuntimeBaseState::Ready,
                    BaseState::Failed => RuntimeBaseState::Failed,
                },
                stale: b.stale,
                stale_reason: b.stale_reason.clone(),
                fork_degraded: b.fork_degraded,
                error: b.error.clone(),
                last_failure: b.rewarm_failed().map(|last| WarmFailure {
                    at: last.at.clone(),
                    error: last.error.clone(),
                }),
                warmed_at: b.warmed_at.clone(),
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
    let bases = bases_view(
        ready
            .store
            .bases
            .data()
            .map(Vec::as_slice)
            .unwrap_or_default(),
        ready
            .store
            .program(Program::Guardians)
            .sessions
            .data()
            .map(Vec::as_slice)
            .unwrap_or_default(),
        since,
    );
    let mut limited_sessions = 0;
    let programs = [Program::Council, Program::Guardians]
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
        ready: bases
            .iter()
            .filter(|b| b.state == RuntimeBaseState::Ready)
            .count(),
        stale: bases.iter().filter(|b| b.stale).count(),
        oldest_warm: bases.iter().filter_map(|b| b.warmed_ms).reduce(f64::min),
        forks: bases.iter().map(|b| b.fork_count).sum(),
        bases,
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
        let base = |id, session, at| {
            serde_json::from_value(json!({"id":id,"guardian":"g","repo":"r","model":"m","session":session,"state":"warming","stale":true,"warmedAt":at,"lastWarm":{"at":"2026-11-07T10:01:00Z","outcome":"failed","error":"busy"}})).unwrap()
        };
        let session = |id, parent, at| {
            serde_json::from_value(json!({"id":id,"parent":parent,"startedAt":at,"state":"failed","kind":"ask","label":"ask x","model":"m"})).unwrap()
        };
        let start = "2026-11-07T10:00:00Z";
        let later = "2026-11-07T10:00:00.5Z";
        let newest = "2026-11-07T10:00:00.500000001Z";
        let bases = [
            base("early", Some("p"), start),
            base("late", None, later),
            base("latest", None, newest),
        ];
        let sessions = [
            session("equal", Some("p"), start),
            session("late", Some("p"), later),
            session("newest", Some("p"), newest),
            session("old", Some("p"), "2026-11-07T09:59:59.999999999Z"),
            session("unrelated", Some("early"), later),
            session("root", None, later),
        ];
        let rows = bases_view(&bases, &sessions, time::parse_ms(start).unwrap());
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
        assert!(b.stale && b.state == RuntimeBaseState::Warming);
        assert_eq!(
            b.last_failure.as_ref().unwrap().error.as_deref(),
            Some("busy")
        );
    }

    #[test]
    fn a_base_card_sums_the_cache_usage_of_its_forks_in_the_window() {
        let base: Base = serde_json::from_value(json!({"id":"b","guardian":"g","repo":"r","model":"m","session":"p","state":"ready","stale":false,"warmedAt":"2026-11-07T10:00:00Z","forkDegraded":true})).unwrap();
        let session = |id: &str, at: &str, usage: serde_json::Value| {
            serde_json::from_value::<Session>(json!({"id":id,"parent":"p","startedAt":at,"state":"done","kind":"proxy","label":id,"model":"m","usage":usage})).unwrap()
        };
        let sessions = [
            session("a", "2026-11-07T10:10:00Z", json!({"inputTokens":100,"cacheReadTokens":800,"cacheWriteTokens":100,"cacheHitRatio":0.8})),
            session("b", "2026-11-07T10:20:00Z", json!({"inputTokens":300,"cacheReadTokens":600,"cacheWriteTokens":100,"cacheHitRatio":0.6})),
            session("old", "2026-11-07T09:00:00Z", json!({"inputTokens":1000,"cacheReadTokens":0,"cacheWriteTokens":0,"cacheHitRatio":0.0})),
        ];
        let rows = bases_view(&[base], &sessions, time::parse_ms("2026-11-07T10:00:00Z").unwrap());
        let usage = rows[0].usage.unwrap();
        assert_eq!((usage.input_tokens, usage.cache_read_tokens, usage.cache_write_tokens), (400., 1400., 200.));
        assert_eq!(usage.cache_hit_ratio, 0.7);
        assert!(rows[0].fork_degraded);
        assert_eq!(bases_view(&[], &sessions, 0.0), []);
    }
}
