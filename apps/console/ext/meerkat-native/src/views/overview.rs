use std::cmp::Reverse;

use nsh_core::prelude::*;
use serde::Serialize;
use ts_rs::TS;

use super::{
    FailureView,
    histogram::{Histogram, histogram},
    runtime::RuntimeFreshness,
    shell::{self, ApiId, ProgramId},
};
use crate::{
    attention::{Concern, Need, SessionGroup, error_line, first_line},
    auth::{AuthRuntime, view::AuthProblem},
    config::Fields,
    console::{Console, Ready, SourceId},
    dag::{Fallback, Graph, Node, NodeKind, NodeState},
    gh::{IssueRef, project::Status},
    programs::{Freshness, Prewarm, PrewarmState, Program, QueueState, Session, SessionState},
    time,
};

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct OverviewView {
    hours: u32,
    programs: Vec<OverviewProgram>,
    motion: Option<QueueMotion>,
    failures: usize,
    questions: usize,
    stale: usize,
    low: bool,
    needs: Vec<OverviewNeed>,
    queue: Option<Vec<OverviewNode>>,
    prewarms: Option<OverviewPrewarms>,
    activity: OverviewActivity,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct OverviewProgram {
    program: ProgramId,
    online: bool,
    started: Option<f64>,
    version: Option<String>,
    short: Option<String>,
    work: Option<usize>,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub enum QueueMotion {
    Moving,
    Idle,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct OverviewNeed {
    at: Option<f64>,
    failure: bool,
    subject: NeedSubject,
    action: Option<NeedAction>,
    secondary: Option<NeedAction>,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(tag = "kind", rename_all = "camelCase")]
pub enum NeedSubject {
    Agenda {
        agenda: String,
        title: Option<String>,
        note: Option<String>,
    },
    Health {
        program: ProgramId,
        error: FailureView,
        last: Option<f64>,
    },
    Sessions {
        program: ProgramId,
        task: String,
        count: usize,
        about: Option<String>,
        models: String,
        issues: String,
        causes: Vec<OverviewCause>,
        spark: Vec<u32>,
    },
    Escalation {
        agenda: String,
        issue: String,
        question: u64,
        origin: NeedAction,
    },
    PrewarmFailed {
        name: String,
        line: String,
    },
    PrewarmStale {
        name: String,
        reason: String,
        freshness: RuntimeFreshness,
    },
    SummaryFallback {
        name: String,
    },
    SignedOut {
        runtime: AuthRuntime,
        name: String,
        programs: Vec<ProgramId>,
    },
    AuthBroken {
        programs: Vec<ProgramId>,
        message: String,
    },
    Rate {
        api: ApiId,
        remaining: u64,
        limit: u64,
        reset: f64,
    },
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct OverviewCause {
    line: String,
    count: usize,
    issues: String,
    last: Option<f64>,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(tag = "kind", rename_all = "camelCase")]
pub enum NeedAction {
    Agenda {
        issue: String,
    },
    Implementation {
        issue: String,
    },
    Session {
        program: ProgramId,
        id: String,
    },
    SessionGroup {
        program: ProgramId,
        task: String,
        count: usize,
    },
    Retry {
        source: SourceId,
    },
    Rewarm {
        id: String,
        agent: String,
        repo: String,
        model: String,
    },
    RetryReview {
        issue: String,
    },
    SignIn,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct OverviewNode {
    issue: String,
    agenda: String,
    user: bool,
    title: String,
    verdict: OverviewVerdict,
    progress: Option<OverviewProgress>,
    waits: Vec<String>,
    blocks: Vec<String>,
    updated: Option<f64>,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(tag = "kind", rename_all = "camelCase")]
pub enum OverviewVerdict {
    Deliberating,
    Failed,
    Ready,
    Held,
    Interrupted,
    Blocked,
    Project {
        status: Option<String>,
        field: String,
        unreachable: bool,
    },
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(tag = "kind", rename_all = "camelCase")]
pub enum OverviewProgress {
    Round {
        round: u32,
        voted: usize,
        seats: usize,
    },
    Implemented {
        done: u32,
        total: u32,
    },
    Note {
        line: String,
    },
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct OverviewPrewarms {
    ready: usize,
    total: usize,
    stale: usize,
    oldest: Option<f64>,
    rows: Vec<OverviewPrewarm>,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct OverviewPrewarm {
    repo: String,
    model: String,
    freshness: Option<RuntimeFreshness>,
    stale: bool,
    warmed: Option<f64>,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct OverviewActivity {
    total: u32,
    running: usize,
    failed: u32,
    histogram: Histogram,
    errors: Vec<OverviewError>,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct OverviewError {
    line: String,
    count: u32,
}

fn short(name: &str) -> &str {
    name.rsplit('/').next().unwrap_or(name)
}
fn node_label(n: &Node) -> String {
    n.agenda
        .clone()
        .unwrap_or_else(|| format!("#{}", n.issue.number))
}
fn find_node<'a>(graph: Option<&'a Graph>, issue: &IssueRef) -> Option<&'a Node> {
    graph?.nodes.iter().find(|n| n.issue == *issue)
}
fn label(graph: Option<&Graph>, issue: &IssueRef) -> String {
    find_node(graph, issue)
        .map(node_label)
        .unwrap_or_else(|| format!("#{}", issue.number))
}
fn issue_counts(graph: Option<&Graph>, pairs: &[(IssueRef, usize)]) -> String {
    pairs
        .iter()
        .map(|(i, n)| format!("{} ×{}", label(graph, i), n))
        .collect::<Vec<_>>()
        .join(" · ")
}

fn group_row(
    group: SessionGroup,
    graph: Option<&Graph>,
    now: f64,
) -> (NeedSubject, Option<NeedAction>) {
    let latest = group.sessions.first().expect("a session group is nonempty");
    let count = group.sessions.len();
    let subject = NeedSubject::Sessions {
        program: group.program.into(),
        task: group.kind.clone(),
        count,
        about: latest.reference.as_ref().map(|i| label(graph, i)),
        models: group.models().join(", "),
        issues: issue_counts(graph, &group.issues()),
        spark: if count > 1 {
            time::hourly(
                group
                    .sessions
                    .iter()
                    .filter_map(|s| time::parse_ms(s.ended_at.as_deref().unwrap_or(&s.started_at))),
                now,
                24,
            )
        } else {
            Vec::new()
        },
        causes: group
            .causes
            .into_iter()
            .map(|c| OverviewCause {
                line: c.line,
                count: c.count,
                issues: issue_counts(graph, &c.issues),
                last: c.last_ms,
            })
            .collect(),
    };
    (
        subject,
        Some(if count == 1 {
            NeedAction::Session {
                program: group.program.into(),
                id: latest.id.clone(),
            }
        } else {
            NeedAction::SessionGroup {
                program: group.program.into(),
                task: group.kind,
                count,
            }
        }),
    )
}

fn prewarm_action(prewarm: &Prewarm) -> Option<NeedAction> {
    Some(NeedAction::Rewarm {
        id: prewarm.id.clone(),
        agent: prewarm.agent.clone(),
        repo: prewarm.repo.clone(),
        model: prewarm.model.clone(),
    })
}
fn prewarm_name(p: &Prewarm) -> String {
    format!("{} · {}", short(&p.repo), short(&p.model))
}

fn need_row(need: Need, graph: Option<&Graph>, now: f64) -> OverviewNeed {
    let at = need.at_ms();
    let failure = need.failure();
    let secondary = match &need {
        Need::One(Concern::AgendaFailed(e)) => Some(NeedAction::RetryReview {
            issue: e.reference.to_string(),
        }),
        Need::Sessions(_)
        | Need::One(
            Concern::PrewarmFailed(_)
            | Concern::RewarmFailed(_)
            | Concern::PrewarmStale(_)
            | Concern::SummaryFallback(_)
            | Concern::Auth(_)
            | Concern::SessionFailed { .. }
            | Concern::EscalationOpen(_)
            | Concern::Unreachable { .. }
            | Concern::RateLow { .. },
        ) => None,
    };
    let (subject, action) = match need {
        Need::Sessions(group) => group_row(group, graph, now),
        Need::One(Concern::SessionFailed { program, session }) => (
            NeedSubject::Sessions {
                program: program.into(),
                task: session.kind,
                about: session.reference.as_ref().map(|i| label(graph, i)),
                count: 1,
                models: session.model,
                issues: String::new(),
                causes: vec![OverviewCause {
                    line: first_line(session.error.as_deref().unwrap_or_default()).to_owned(),
                    count: 1,
                    issues: String::new(),
                    last: at,
                }],
                spark: Vec::new(),
            },
            Some(NeedAction::Session {
                program: program.into(),
                id: session.id,
            }),
        ),
        Need::One(Concern::AgendaFailed(e)) => (
            NeedSubject::Agenda {
                agenda: e.agenda.unwrap_or_else(|| label(graph, &e.reference)),
                title: find_node(graph, &e.reference).map(|n| n.title.clone()),
                note: e.notes.first().map(|s| first_line(s).to_owned()),
            },
            Some(NeedAction::Agenda {
                issue: e.reference.to_string(),
            }),
        ),
        Need::One(Concern::Unreachable {
            program,
            error,
            last_success,
        }) => (
            NeedSubject::Health {
                program: program.into(),
                error: (&error).into(),
                last: last_success,
            },
            Some(NeedAction::Retry {
                source: match program {
                    Program::Council => SourceId::CouncilHealth,
                    Program::Qa => SourceId::QaHealth,
                },
            }),
        ),
        Need::One(Concern::EscalationOpen(e)) => (
            NeedSubject::Escalation {
                agenda: label(graph, &e.agenda),
                issue: e.issue.to_string(),
                question: e.question,
                origin: NeedAction::Implementation {
                    issue: e.issue.to_string(),
                },
            },
            Some(NeedAction::Agenda {
                issue: e.agenda.to_string(),
            }),
        ),
        Need::One(Concern::PrewarmFailed(p)) => (
            NeedSubject::PrewarmFailed {
                name: prewarm_name(&p),
                line: first_line(p.error.as_deref().unwrap_or_default()).into(),
            },
            prewarm_action(&p),
        ),
        Need::One(Concern::RewarmFailed(p)) => (
            NeedSubject::PrewarmFailed {
                name: prewarm_name(&p),
                line: first_line(
                    p.rewarm_failed()
                        .and_then(|w| w.error.as_deref())
                        .unwrap_or_default(),
                )
                .into(),
            },
            prewarm_action(&p),
        ),
        Need::One(Concern::PrewarmStale(p)) => (
            NeedSubject::PrewarmStale {
                name: prewarm_name(&p),
                reason: p.stale_reason.clone(),
                freshness: p
                    .effective_freshness()
                    .unwrap_or(Freshness::Stale)
                    .into(),
            },
            prewarm_action(&p),
        ),
        Need::One(Concern::SummaryFallback(p)) => (
            NeedSubject::SummaryFallback { name: prewarm_name(&p) },
            prewarm_action(&p),
        ),
        Need::One(Concern::Auth(AuthProblem::SignedOut {
            runtime,
            name,
            programs,
            ..
        })) => (
            NeedSubject::SignedOut {
                runtime,
                name,
                programs,
            },
            Some(NeedAction::SignIn),
        ),
        Need::One(Concern::Auth(AuthProblem::Broken { programs, message })) => (
            NeedSubject::AuthBroken { programs, message },
            Some(NeedAction::SignIn),
        ),
        Need::One(Concern::RateLow { api, bucket }) => (
            NeedSubject::Rate {
                api: api.into(),
                remaining: bucket.remaining,
                limit: bucket.limit,
                reset: bucket.reset as f64 * 1000.,
            },
            None,
        ),
    };
    OverviewNeed {
        at,
        failure,
        subject,
        action,
        secondary,
    }
}

fn queue_rows(graph: &Graph, fields: &Fields) -> Vec<OverviewNode> {
    graph
        .nodes
        .iter()
        .enumerate()
        .filter(|(_, n)| !n.state.closed())
        .filter_map(|(i, n)| {
            let verdict = match &n.state {
                NodeState::Queue(q) => match q {
                    QueueState::Decided | QueueState::Closed | QueueState::Superseded => {
                        return None;
                    }
                    QueueState::Deliberating => OverviewVerdict::Deliberating,
                    QueueState::Failed => OverviewVerdict::Failed,
                    QueueState::Ready => OverviewVerdict::Ready,
                    QueueState::Held => OverviewVerdict::Held,
                    QueueState::Blocked => OverviewVerdict::Blocked,
                    QueueState::Interrupted => OverviewVerdict::Interrupted,
                },
                NodeState::Project { status, why, .. } => {
                    let opts = &fields.status.options;
                    OverviewVerdict::Project {
                        field: fields.status.name.to_string(),
                        status: status.as_ref().map(|s| match s {
                            Status::Todo => opts.todo.to_string(),
                            Status::InProgress => opts.in_progress.to_string(),
                            Status::Done => opts.done.to_string(),
                            Status::Superseded => opts.superseded.to_string(),
                            Status::Other(name) => name.clone(),
                        }),
                        unreachable: *why == Fallback::Unreachable,
                    }
                }
            };
            let progress = if let Some(r) = n
                .review
                .as_ref()
                .filter(|_| matches!(verdict, OverviewVerdict::Deliberating))
            {
                Some(OverviewProgress::Round {
                    round: r.round,
                    voted: r.votes.len(),
                    seats: r.votes.len() + r.pending.len(),
                })
            } else if n.sub_issues.total > 0 {
                Some(OverviewProgress::Implemented {
                    done: n.sub_issues.completed,
                    total: n.sub_issues.total,
                })
            } else if matches!(
                verdict,
                OverviewVerdict::Failed | OverviewVerdict::Interrupted
            ) {
                n.notes.first().map(|s| OverviewProgress::Note {
                    line: first_line(s).into(),
                })
            } else {
                None
            };
            Some(OverviewNode {
                issue: n.issue.to_string(),
                agenda: n.agenda.clone().unwrap_or_default(),
                user: n.kind == NodeKind::User,
                title: n.title.clone(),
                verdict,
                progress,
                waits: graph
                    .open_prerequisites(i)
                    .into_iter()
                    .map(|j| node_label(&graph.nodes[j]))
                    .collect(),
                blocks: graph
                    .out_of(i)
                    .map(|e| &graph.nodes[e.to])
                    .filter(|n| !n.state.closed())
                    .map(node_label)
                    .collect(),
                updated: time::parse_ms(&n.updated_at),
            })
        })
        .collect()
}

fn activity(sessions: &[(Program, &Session)], now: f64, hours: u32) -> OverviewActivity {
    let h = histogram(sessions, now, hours as usize);
    let since = now - f64::from(hours) * 3_600_000.;
    let mut running = 0;
    let mut errors: Vec<OverviewError> = Vec::new();
    for (_, s) in sessions
        .iter()
        .filter(|(_, s)| time::parse_ms(&s.started_at).is_some_and(|at| at > since && at <= now))
    {
        match s.state {
            SessionState::Done => (),
            SessionState::Running => running += 1,
            SessionState::Failed => {
                let line = error_line(s);
                if let Some(row) = errors.iter_mut().find(|row| row.line == line) {
                    row.count += 1;
                } else {
                    errors.push(OverviewError {
                        line: line.into(),
                        count: 1,
                    });
                }
            }
        }
    }
    errors.sort_by_key(|row| Reverse(row.count));
    OverviewActivity {
        total: h.all.iter().sum(),
        running,
        failed: h.failed.iter().sum(),
        histogram: h,
        errors,
    }
}

fn build(ready: &Ready, now: f64) -> OverviewView {
    let store = &ready.store;
    let hours = ready.config.attention.session_failure_hours.get();
    let graph = shell::graph(ready, false);
    let needs: Vec<_> = shell::needs(ready, now)
        .into_iter()
        .map(|need| need_row(need, graph.as_ref(), now))
        .collect();
    let deliberating = store.queue.data().map(|q| {
        q.iter()
            .filter(|e| e.state == QueueState::Deliberating)
            .count()
    });
    let programs = [Program::Council, Program::Qa]
        .into_iter()
        .map(|p| {
            let slots = store.program(p);
            let h = slots.health.data();
            OverviewProgram {
                program: p.into(),
                online: !slots.health.failed(),
                started: h.and_then(|h| time::parse_ms(&h.started_at)),
                version: h.map(|h| h.version.clone()),
                short: h.map(|h| h.short_version().into()),
                work: match p {
                    Program::Council => deliberating,
                    Program::Qa => slots.sessions.data().map(|ss| {
                        ss.iter()
                            .filter(|s| s.kind == "question" && s.state == SessionState::Running)
                            .count()
                    }),
                },
            }
        })
        .collect();
    let motion = deliberating
        .filter(|_| !store.program(Program::Council).health.failed() && !store.queue.failed())
        .map(|n| {
            if n > 0 {
                QueueMotion::Moving
            } else {
                QueueMotion::Idle
            }
        });
    let prewarms = store.prewarms.data().map(|prewarms| {
        let rows: Vec<_> = prewarms
            .iter()
            .map(|p| OverviewPrewarm {
                repo: short(&p.repo).into(),
                model: short(&p.model).into(),
                freshness: p.effective_freshness().map(RuntimeFreshness::from),
                stale: p.needs_rewarm(),
                warmed: p.warmed_at.as_deref().and_then(time::parse_ms),
            })
            .collect();
        OverviewPrewarms {
            ready: prewarms.iter().filter(|p| p.state == PrewarmState::Ready).count(),
            total: prewarms.len(),
            stale: prewarms.iter().filter(|p| p.needs_rewarm()).count(),
            oldest: rows.iter().filter_map(|p| p.warmed).min_by(f64::total_cmp),
            rows,
        }
    });
    OverviewView {
        hours,
        programs,
        motion,
        failures: needs.iter().filter(|n| n.failure).count(),
        stale: needs
            .iter()
            .filter(|n| matches!(n.subject, NeedSubject::PrewarmStale { .. }))
            .count(),
        questions: needs
            .iter()
            .filter(|n| matches!(n.subject, NeedSubject::Escalation { .. }))
            .count(),
        low: needs
            .iter()
            .any(|n| matches!(n.subject, NeedSubject::Rate { .. })),
        needs,
        queue: graph.as_ref().map(|g| queue_rows(g, &ready.config.fields)),
        prewarms,
        activity: activity(&shell::sessions(ready), now, hours),
    }
}

crate::js_out!(OverviewView);

#[module]
pub struct Overview;

#[module]
impl Overview {
    pub fn view(console: Instance<Console>, now: f64) -> Option<OverviewView> {
        console.with(|c| c.ready().map(|r| build(r, now)))
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn errors_group_failed_sessions_not_post_completion_aborts() {
        let make = |state, error: &str| Session {
            id: String::new(),
            kind: String::new(),
            label: String::new(),
            model: String::new(),
            started_at: "2026-11-07T12:00:00Z".into(),
            ended_at: None,
            state,
            error: Some(error.into()),
            reference: None,
            parent: None,
            usage: None,
        };
        let sessions = [
            make(SessionState::Done, "aborted\ntrace"),
            make(SessionState::Failed, "aborted\ntrace"),
            make(SessionState::Failed, "aborted\nother"),
            make(SessionState::Failed, "refused"),
        ];
        let rows: Vec<_> = sessions.iter().map(|s| (Program::Council, s)).collect();
        let a = activity(&rows, time::parse_ms("2026-11-07T13:00:00Z").unwrap(), 24);
        assert_eq!((a.total, a.failed), (4, 3));
        assert_eq!(
            a.errors,
            [
                OverviewError {
                    line: "aborted".into(),
                    count: 2
                },
                OverviewError {
                    line: "refused".into(),
                    count: 1
                }
            ]
        );
    }
}
