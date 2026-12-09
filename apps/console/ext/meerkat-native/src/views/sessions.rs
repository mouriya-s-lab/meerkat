use std::collections::BTreeSet;

use nsh_core::prelude::*;
use serde::{Deserialize, Serialize};
use ts_rs::TS;

use super::{
    histogram::{Histogram, histogram},
    shell::{self, ProgramId, SessionStateId},
};
use crate::{
    attention::first_line,
    console::{Console, Ready},
    programs::{Session, SessionState, UsageView},
    time,
};

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct SessionKey {
    program: ProgramId,
    id: String,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct SessionsQuery {
    program: Option<ProgramId>,
    kind: Option<String>,
    #[ts(as = "Option<SessionStateId>")]
    state: Option<SessionState>,
    query: String,
    open: Option<SessionKey>,
}

impl nsh_core::element::JsValue for SessionsQuery {
    fn ts_type(types: &mut nsh_core::element::TsTypes) -> String {
        crate::js::declare::<Self>(types)
    }
    fn from_js(value: nsh_core::element::JsIn<'_>) -> Result<Self, nsh_core::element::PropError> {
        crate::js::from_js(value)
    }
    fn to_js<'a>(
        &self,
        _: &'a dyn nsh_core::element::JsHost,
    ) -> Result<nsh_core::element::JsOwned<'a>, nsh_core::element::PropError> {
        Err(nsh_core::element::PropError(
            "SessionsQuery is input only".into(),
        ))
    }
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct SessionsRow {
    program: ProgramId,
    id: String,
    kind: String,
    subject: String,
    model: String,
    state: SessionStateId,
    started_ms: Option<f64>,
    duration_ms: Option<f64>,
    error: Option<String>,
    usage: Option<UsageView>,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct SessionFacts {
    row: SessionsRow,
    started: String,
    ended: Option<String>,
    parent: Option<String>,
    issue: Option<String>,
    agenda: bool,
    error_note: String,
}

#[derive(Debug, Clone, Default, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct SessionCounts {
    all: usize,
    running: usize,
    failed: usize,
    done: usize,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct SessionsView {
    counts: SessionCounts,
    kinds: Vec<String>,
    programs: Vec<ProgramId>,
    rows: Vec<SessionsRow>,
    histogram: Histogram,
    inspector: Option<SessionFacts>,
}

crate::js_out!(SessionsView);

fn row(program: ProgramId, s: &Session, start: Option<f64>, now: f64) -> SessionsRow {
    let end = s.ended_at.as_deref().map_or(Some(now), time::parse_ms);
    SessionsRow {
        program,
        id: s.id.clone(),
        kind: s.kind.clone(),
        subject: shell::subject(s),
        model: s.model.clone(),
        state: s.state.into(),
        started_ms: start,
        duration_ms: start.zip(end).map(|(a, b)| (b - a).max(0.)),
        error: s.error.as_deref().map(|e| first_line(e).to_owned()),
        usage: s.usage.map(UsageView::from),
    }
}

fn build(ready: &Ready, now: f64, q: &SessionsQuery) -> SessionsView {
    let hours = ready.config.attention.session_failure_hours.get();
    let since = now - f64::from(hours) * 3_600_000.;
    let needle = q.query.to_lowercase();
    let mut counts = SessionCounts::default();
    let mut kinds = BTreeSet::new();
    let mut programs = BTreeSet::new();
    let mut shown = Vec::new();
    let mut rows = Vec::new();
    let mut inspector = None;
    for (p, s) in shell::sessions(ready) {
        let program = ProgramId::from(p);
        let start = time::parse_ms(&s.started_at);
        if q.open
            .as_ref()
            .is_some_and(|key| key.program == program && key.id == s.id)
        {
            let error = s.error.as_deref().unwrap_or_default();
            let first = first_line(error);
            inspector = Some(SessionFacts {
                row: row(program, s, start, now),
                started: s.started_at.clone(),
                ended: s.ended_at.clone(),
                parent: s.parent.clone(),
                issue: s.reference.as_ref().map(ToString::to_string),
                agenda: s.reference.as_ref().is_some_and(|r| {
                    shell::graph(ready, false)
                        .is_some_and(|g| g.nodes.iter().any(|node| &node.issue == r))
                }),
                error_note: error
                    .lines()
                    .map(str::trim)
                    .filter(|l| !l.is_empty() && *l != first)
                    .collect::<Vec<_>>()
                    .join(" · "),
            });
        }
        if !start.is_some_and(|at| at >= since) {
            continue;
        }
        counts.all += 1;
        match s.state {
            SessionState::Running => counts.running += 1,
            SessionState::Done => counts.done += 1,
            SessionState::Failed => counts.failed += 1,
        }
        kinds.insert(s.kind.as_str());
        programs.insert(p);
        if q.program.is_some_and(|v| program != v)
            || q.state.is_some_and(|v| s.state != v)
            || q.kind.as_ref().is_some_and(|v| &s.kind != v)
        {
            continue;
        }
        if !needle.is_empty()
            && ![
                s.id.as_str(),
                &s.label,
                &s.model,
                s.error.as_deref().unwrap_or_default(),
            ]
            .iter()
            .any(|f| f.to_lowercase().contains(&needle))
        {
            continue;
        }
        shown.push((p, s));
        rows.push(row(program, s, start, now));
    }
    SessionsView {
        counts,
        kinds: kinds.into_iter().map(str::to_owned).collect(),
        programs: programs.into_iter().map(Into::into).collect(),
        rows,
        histogram: histogram(&shown, now, hours as usize),
        inspector,
    }
}

#[module]
pub struct Sessions;

#[module]
impl Sessions {
    pub fn view(
        console: Instance<Console>,
        now: f64,
        query: SessionsQuery,
    ) -> Option<SessionsView> {
        console.with(|console| console.ready().map(|ready| build(ready, now, &query)))
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::{
        config,
        configrepo::ConfigRepoClient,
        console::{Clients, Loaded, Store},
        gh::GitHub,
        programs::{Program, ProgramClient},
        target::{ConfigSource, Credential, Platform},
        views::histogram::HistogramTick,
    };
    use futures_util::FutureExt;
    use std::rc::Rc;

    fn ready(council: Vec<Session>, guardians: Vec<Session>) -> Ready {
        let config = config::load(
            &ConfigSource::Dir {
                path: concat!(env!("CARGO_MANIFEST_DIR"), "/tests/fixtures/config").into(),
            },
            Platform::Web,
        )
        .now_or_never()
        .unwrap()
        .unwrap();
        let ep = &config.endpoints;
        let github = Rc::new(GitHub::new(ep.github_api.clone(), Credential::None));
        let clients = Clients {
            config_repo: Rc::new(ConfigRepoClient::new(
                github.clone(),
                config.config_repo.clone(),
                ep.clone(),
            )),
            github,
            council: Rc::new(ProgramClient::new(Program::Council, ep.council.clone(), None)),
            guardians: Rc::new(ProgramClient::new(Program::Guardians, ep.guardians.clone(), None)),
        };
        let mut store = Store::default();
        store.council.sessions.value = Some(Loaded {
            data: council,
            at: 0.,
        });
        store.guardians.sessions.value = Some(Loaded {
            data: guardians,
            at: 0.,
        });
        Ready {
            config,
            clients,
            store,
            last_refresh: 0.,
        }
    }

    #[test]
    fn parsed_order_window_and_one_hour_ticks() {
        let session = |id: &str, start: &str| {
            serde_json::from_value(serde_json::json!({"id":id,"startedAt":start,"kind":"vote","model":"m","label":id,"state":"done","parent":null})).unwrap()
        };
        let mut r = ready(
            vec![
                session("boundary", "2026-11-07T10:00:00Z"),
                session("nano", "2026-11-07T10:00:00.123456789Z"),
                session("future", "2026-11-07T06:01:00-05:00"),
            ],
            vec![
                session("half", "2026-11-07T10:00:00.5Z"),
                session("now", "2026-11-07T12:00:00+01:00"),
                session("before", "2026-11-07T09:59:59.999Z"),
                session("invalid", "bad"),
            ],
        );
        r.config.attention.session_failure_hours = 1.try_into().unwrap();
        let v = build(
            &r,
            time::parse_ms("2026-11-07T11:00:00Z").unwrap(),
            &SessionsQuery::default(),
        );
        assert_eq!(
            v.rows.iter().map(|s| s.id.as_str()).collect::<Vec<_>>(),
            ["future", "now", "half", "nano", "boundary"]
        );
        assert_eq!(v.histogram.all, [3]);
        assert_eq!(v.histogram.ticks, [HistogramTick::Now { index: 0 }]);
    }

    #[test]
    fn recorded_counts_and_filtered_histogram() {
        let r = ready(
            serde_json::from_str(include_str!(
                "../../tests/fixtures/responses/council-sessions.json"
            ))
            .unwrap(),
            serde_json::from_str(include_str!(
                "../../tests/fixtures/responses/guardians-sessions.json"
            ))
            .unwrap(),
        );
        let q = SessionsQuery {
            program: Some(ProgramId::Council),
            state: Some(SessionState::Failed),
            open: Some(SessionKey {
                program: ProgramId::Guardians,
                id: "01a1b5fb-644b-75ae-afd5-64c399d22848".into(),
            }),
            ..Default::default()
        };
        let v = build(&r, time::parse_ms("2026-11-07T13:00:00Z").unwrap(), &q);
        assert_eq!((v.counts.all, v.counts.failed, v.rows.len()), (100, 38, 13));
        assert_eq!(v.histogram.all.iter().sum::<u32>(), 13);
        assert_eq!(v.inspector.unwrap().row.subject, "#19");
    }

    #[test]
    fn rows_carry_the_prompt_cache_hit_ratio_the_daemon_reports() {
        let session = |id: &str, usage: serde_json::Value| {
            let mut json = serde_json::json!({"id":id,"startedAt":"2026-11-07T10:30:00Z","kind":"proxy","model":"m","label":id,"state":"done","parent":"base-1"});
            if !usage.is_null() {
                json["usage"] = usage;
            }
            serde_json::from_value::<Session>(json).unwrap()
        };
        let r = ready(
            Vec::new(),
            vec![
                session("warm", serde_json::json!({"inputTokens":200,"cacheReadTokens":1500,"cacheWriteTokens":300,"cacheHitRatio":0.75})),
                session("cold", serde_json::Value::Null),
            ],
        );
        let v = build(&r, time::parse_ms("2026-11-07T11:00:00Z").unwrap(), &SessionsQuery::default());
        let usage: Vec<_> = v.rows.iter().map(|row| (row.id.as_str(), row.usage.map(|u| (u.cache_read_tokens, u.cache_hit_ratio)))).collect();
        assert_eq!(usage, [("warm", Some((1500., 0.75))), ("cold", None)]);
    }
}
