use crate::{
    console::{Console, Ready, Slot, comments},
    detail::{self, RoundEvent, RowChange, Step},
    gh::{
        IssueRef,
        comments::Comment,
        implementations::finished,
        markers::{DraftRow, Outcome, ReviewEvent},
        project::{Kind, ProjectItem, Status},
    },
    programs::{ReviewProgress, Session},
    time,
    views::{
        SourceState,
        implementations::{ImplGroupId, ImplPost},
        issues::IssueVerdict,
        shell::{ProgramId, SessionStateId},
    },
};
use nsh_core::prelude::*;
use serde::Serialize;
use std::collections::BTreeSet;
use ts_rs::TS;

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct AgendaDetailView {
    source: SourceState,
    key: String,
    agenda: String,
    title: String,
    url: Option<String>,
    created: Option<String>,
    body: String,
    state: Option<IssueVerdict>,
    project_status: Option<String>,
    summary: Option<String>,
    prerequisites: Vec<String>,
    blocking: Vec<String>,
    implementations: Vec<AgendaImplementation>,
    history: AgendaHistory,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct AgendaImplementation {
    key: String,
    title: Option<String>,
    group: Option<ImplGroupId>,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct AgendaHistory {
    rounds: Vec<AgendaRound>,
    steps: Vec<AgendaStep>,
    versions: Vec<AgendaVersion>,
    decision: Option<AgendaDecision>,
    blockers: Vec<AgendaSession>,
    stopped: Option<AgendaReviewEvent>,
    invalid: Vec<AgendaInvalid>,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct AgendaRound {
    number: u32,
    events: Vec<AgendaEvent>,
    sessions: Vec<AgendaSession>,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct AgendaSession {
    program: ProgramId,
    id: String,
    kind: String,
    seat: Option<String>,
    state: SessionStateId,
    started: String,
    error: Option<String>,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct AgendaDecision {
    version: u32,
    post: ImplPost,
    rows: Vec<AgendaOutcomeRow>,
    supersedes: Vec<String>,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct AgendaOutcomeRow {
    row: String,
    outcome: AgendaOutcome,
    approve: u32,
    threshold: u32,
    reason: String,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct AgendaInvalid {
    url: String,
    reason: String,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct AgendaVersion {
    number: u32,
    round: u32,
    started: String,
    ended: Option<String>,
    columns: Vec<AgendaSeat>,
    rows: Vec<AgendaVoteRow>,
    changes: Option<AgendaDiff>,
    rulings: Vec<AgendaRuling>,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct AgendaSeat {
    seat: String,
    state: AgendaSeatState,
    session: Option<String>,
    ballot: Option<ImplPost>,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct AgendaVoteRow {
    id: String,
    what: String,
    cells: Vec<AgendaVoteCell>,
    tally: AgendaTally,
    objectors: Vec<String>,
    ruled: Option<String>,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct AgendaTally {
    approve: usize,
    oppose: usize,
    veto: usize,
    counterexample: usize,
    voted: usize,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct AgendaVoteCell {
    stance: AgendaStance,
    counterexample: Option<String>,
    citation: Option<String>,
    classification: Option<String>,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct AgendaRuling {
    row: String,
    category: String,
    seat: String,
    post: ImplPost,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct AgendaDiff {
    from: u32,
    to: u32,
    round: u32,
    objectors: Vec<String>,
    rulers: Vec<String>,
    rows: Vec<AgendaChange>,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct AgendaChange {
    id: String,
    same: bool,
    lines: Vec<AgendaLine>,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct AgendaLine {
    field: AgendaField,
    before: Option<String>,
    after: Option<String>,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub enum AgendaOutcome {
    Passed,
    Rejected,
    Withdrawn,
}
impl From<Outcome> for AgendaOutcome {
    fn from(value: Outcome) -> Self {
        match value {
            Outcome::Passed => Self::Passed,
            Outcome::Rejected => Self::Rejected,
            Outcome::Withdrawn => Self::Withdrawn,
        }
    }
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub enum AgendaStance {
    Approve,
    Oppose,
    Veto,
    Counterexample,
    Pending,
}
impl From<detail::Stance> for AgendaStance {
    fn from(value: detail::Stance) -> Self {
        match value {
            detail::Stance::Approve => Self::Approve,
            detail::Stance::Oppose => Self::Oppose,
            detail::Stance::Veto => Self::Veto,
            detail::Stance::Counterexample => Self::Counterexample,
            detail::Stance::Pending => Self::Pending,
        }
    }
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub enum AgendaSeatState {
    Voted,
    Running,
    Failed,
    Pending,
}
impl From<detail::SeatState> for AgendaSeatState {
    fn from(value: detail::SeatState) -> Self {
        match value {
            detail::SeatState::Voted => Self::Voted,
            detail::SeatState::Running => Self::Running,
            detail::SeatState::Failed => Self::Failed,
            detail::SeatState::Pending => Self::Pending,
        }
    }
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub enum AgendaReviewEvent {
    Started,
    Resumed,
    Interrupted,
    Blocked,
    Failed,
}
impl From<ReviewEvent> for AgendaReviewEvent {
    fn from(value: ReviewEvent) -> Self {
        match value {
            ReviewEvent::Started => Self::Started,
            ReviewEvent::Resumed => Self::Resumed,
            ReviewEvent::Interrupted => Self::Interrupted,
            ReviewEvent::Blocked => Self::Blocked,
            ReviewEvent::Failed => Self::Failed,
        }
    }
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub enum AgendaField {
    What,
    Where,
    How,
    Tradeoff,
    Category,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(tag = "kind", rename_all = "camelCase")]
pub enum AgendaEvent {
    Review {
        event: AgendaReviewEvent,
        prereq: Option<String>,
        error: Option<String>,
        post: ImplPost,
    },
    Superseded {
        by: String,
        post: ImplPost,
    },
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(tag = "kind", rename_all = "camelCase")]
pub enum AgendaStep {
    Draft { round: u32, version: u32 },
    Revision { from: u32, to: u32 },
}
fn fields(row: &DraftRow) -> [(AgendaField, &str); 5] {
    [
        (AgendaField::What, &row.what),
        (AgendaField::Where, &row.where_),
        (AgendaField::How, &row.how),
        (AgendaField::Tradeoff, &row.tradeoff),
        (AgendaField::Category, &row.category),
    ]
}
fn diff(round: u32, old: &detail::Version, new: &detail::Version) -> AgendaDiff {
    let changes = detail::draft_changes(&old.draft.marker, &new.draft.marker);
    let mut objectors = Vec::new();
    for change in &changes {
        if let RowChange::Removed(row) | RowChange::Changed { old: row, .. } = change {
            for seat in old.objectors(&row.id) {
                if !objectors.iter().any(|s| s == seat) {
                    objectors.push(seat.to_owned());
                }
            }
        }
    }
    AgendaDiff {
        round,
        objectors,
        rulers: old
            .rulings
            .iter()
            .map(|r| &r.marker.seat)
            .collect::<BTreeSet<_>>()
            .into_iter()
            .cloned()
            .collect(),
        from: old.draft.marker.version,
        to: new.draft.marker.version,
        rows: changes
            .into_iter()
            .map(|change| {
                let (row, same, lines) = match change {
                    RowChange::Same(r) => (r, true, vec![]),
                    RowChange::Added(r) => (
                        r,
                        false,
                        vec![AgendaLine {
                            field: AgendaField::What,
                            before: None,
                            after: Some(r.what.clone()),
                        }],
                    ),
                    RowChange::Removed(r) => (
                        r,
                        false,
                        vec![AgendaLine {
                            field: AgendaField::What,
                            before: Some(r.what.clone()),
                            after: None,
                        }],
                    ),
                    RowChange::Changed { old, new } => (
                        new,
                        false,
                        fields(old)
                            .into_iter()
                            .zip(fields(new))
                            .filter(|((_, a), (_, b))| a != b)
                            .map(|((field, a), (_, b))| AgendaLine {
                                field,
                                before: Some(a.to_owned()),
                                after: Some(b.to_owned()),
                            })
                            .collect(),
                    ),
                };
                AgendaChange {
                    id: row.id.clone(),
                    same,
                    lines,
                }
            })
            .collect(),
    }
}
fn session(s: &Session) -> AgendaSession {
    AgendaSession {
        program: ProgramId::Council,
        id: s.id.clone(),
        kind: s.kind.clone(),
        seat: detail::council_seat(s).map(str::to_owned),
        state: s.state.into(),
        started: s.started_at.clone(),
        error: s.error.clone(),
    }
}
fn matrix(
    round: u32,
    version: &detail::Version,
    sessions: &[&Session],
    pending: &[String],
    changes: Option<AgendaDiff>,
    ended: Option<String>,
) -> AgendaVersion {
    let cols = detail::seat_columns(version, sessions, pending);
    let rows = version
        .draft
        .marker
        .rows
        .iter()
        .enumerate()
        .map(|(i, r)| {
            let t = version.tally(i);
            AgendaVoteRow {
                id: r.id.clone(),
                what: r.what.clone(),
                ruled: version.ruled(&r.id).map(str::to_owned),
                objectors: version
                    .objectors(&r.id)
                    .into_iter()
                    .map(str::to_owned)
                    .collect(),
                tally: AgendaTally {
                    approve: t.approve,
                    oppose: t.oppose,
                    veto: t.veto,
                    counterexample: t.counterexample,
                    voted: t.voted,
                },
                cells: cols
                    .iter()
                    .map(|col| {
                        let c = col.cell(i);
                        AgendaVoteCell {
                            stance: detail::Stance::of(c).into(),
                            counterexample: c.and_then(|v| v.counterexample.clone()),
                            classification: c.and_then(|v| v.classification.clone()),
                            citation: c.and_then(|v| v.citation.clone()),
                        }
                    })
                    .collect(),
            }
        })
        .collect();
    AgendaVersion {
        round,
        number: version.draft.marker.version,
        started: version.draft.comment.created_at.clone(),
        ended,
        changes,
        rows,
        columns: cols
            .into_iter()
            .map(|c| AgendaSeat {
                seat: c.seat.to_owned(),
                state: c.state.into(),
                session: c.session.map(|s| s.id.clone()),
                ballot: c.ballot.map(|b| b.comment.into()),
            })
            .collect(),
        rulings: version
            .rulings
            .iter()
            .flat_map(|r| {
                r.marker.rows.iter().map(|row| AgendaRuling {
                    row: row.row.clone(),
                    category: row.category.clone(),
                    seat: r.marker.seat.clone(),
                    post: r.comment.into(),
                })
            })
            .collect(),
    }
}
fn history(
    issue: &IssueRef,
    comments: &[Comment],
    sessions: &[Session],
    review: Option<&ReviewProgress>,
) -> (AgendaHistory, Vec<IssueRef>) {
    let rounds = detail::review_history(comments);
    let decision = detail::decision_view(comments);
    let mut grouped = detail::round_sessions(&rounds, issue, sessions);
    let current = rounds.last();
    let stopped = current
        .and_then(detail::stopped)
        .map(|(_, r)| r.marker.event.into());
    let blockers = grouped
        .get(&current.map_or(1, |r| r.number))
        .into_iter()
        .flatten()
        .filter(|s| s.state == crate::programs::SessionState::Failed)
        .map(|s| session(s))
        .collect();
    let ordered = detail::versions(&rounds);
    let versions = ordered
        .iter()
        .enumerate()
        .map(|(i, &(round, v))| {
            let n = v.draft.marker.version;
            let pending = review
                .filter(|r| r.version == Some(n))
                .map_or(&[][..], |r| r.pending.as_slice());
            let next = ordered.get(i + 1);
            let stop = rounds
                .last()
                .filter(|r| next.is_none() && r.number == round)
                .and_then(detail::stopped);
            let end = decision
                .as_ref()
                .filter(|d| d.decision.marker.version == n)
                .map(|d| d.decision.comment)
                .or_else(|| stop.map(|(_, p)| p.comment))
                .or_else(|| next.map(|(_, v)| v.draft.comment));
            matrix(
                round,
                v,
                grouped.get(&round).map_or(&[], Vec::as_slice),
                pending,
                i.checked_sub(1)
                    .map(|j| diff(ordered[j].0, ordered[j].1, v)),
                end.map(|c| c.created_at.clone()),
            )
        })
        .collect();
    let steps = detail::steps(&rounds)
        .into_iter()
        .map(|s| match s {
            Step::Draft { round, version } => AgendaStep::Draft { round, version },
            Step::Revision { from, to } => AgendaStep::Revision { from, to },
        })
        .collect();
    let invalid = rounds
        .iter()
        .flat_map(|r| &r.invalid)
        .chain(decision.iter().flat_map(|d| &d.invalid))
        .map(|i| AgendaInvalid {
            url: i.comment_url.to_owned(),
            reason: i.reason.clone(),
        })
        .collect();
    let mut out: Vec<_> = rounds
        .into_iter()
        .map(|r| AgendaRound {
            number: r.number,
            sessions: grouped
                .remove(&r.number)
                .unwrap_or_default()
                .into_iter()
                .map(session)
                .collect(),
            events: r
                .events
                .into_iter()
                .map(|e| match e {
                    RoundEvent::Review(r) => AgendaEvent::Review {
                        event: r.marker.event.into(),
                        error: r.marker.error,
                        prereq: r.marker.prereq.map(|i| i.to_string()),
                        post: r.comment.into(),
                    },
                    RoundEvent::Superseded(p) => AgendaEvent::Superseded {
                        by: p.marker.by.to_string(),
                        post: p.comment.into(),
                    },
                })
                .collect(),
        })
        .collect();
    out.extend(grouped.into_iter().map(|(number, ss)| AgendaRound {
        number,
        sessions: ss.into_iter().map(session).collect(),
        events: vec![],
    }));
    let mut links = vec![];
    let decision = decision.map(|d| {
        let m = d.decision.marker;
        links = m.implementations;
        AgendaDecision {
            version: m.version,
            post: d.decision.comment.into(),
            rows: m
                .rows
                .into_iter()
                .map(|r| AgendaOutcomeRow {
                    row: r.row,
                    outcome: r.outcome.into(),
                    approve: r.approve,
                    threshold: r.threshold,
                    reason: r.reason,
                })
                .collect(),
            supersedes: m.superseded.iter().map(ToString::to_string).collect(),
        }
    });
    (
        AgendaHistory {
            rounds: out,
            stopped,
            blockers,
            steps,
            versions,
            decision,
            invalid,
        },
        links,
    )
}
fn implementation(
    ready: &Ready,
    key: &IssueRef,
    item: Option<&ProjectItem>,
    now: f64,
) -> AgendaImplementation {
    let group = item.map(|i| {
        let timeline = ready
            .store
            .implementations
            .data()
            .and_then(|store| {
                store
                    .implementations
                    .iter()
                    .find(|imp| imp.item.issue == *key)
            })
            .map(|imp| detail::question_timeline(i.text(), &imp.comments, time::instant(now)));
        detail::impl_summary(
            finished(i),
            i.status == Some(Status::InProgress),
            timeline.as_deref(),
        )
        .group
        .into()
    });
    AgendaImplementation {
        key: key.to_string(),
        title: item.map(|i| i.title.clone()),
        group,
    }
}
fn build(ready: &Ready, issue: &IssueRef, now: f64) -> AgendaDetailView {
    let slot = comments(ready, issue);
    let items = ready.store.project.data().map_or(&[][..], Vec::as_slice);
    let item = items.iter().find(|i| i.issue == *issue);
    let queue = ready
        .store
        .queue
        .data()
        .and_then(|q| q.iter().find(|q| q.reference == *issue));
    let (history, created) = history(
        issue,
        slot.and_then(Slot::data).map_or(&[], Vec::as_slice),
        ready
            .store
            .council
            .sessions
            .data()
            .map_or(&[], Vec::as_slice),
        queue.and_then(|q| q.review.as_ref()),
    );
    let keys: BTreeSet<_> = created
        .iter()
        .chain(
            items
                .iter()
                .filter(|i| {
                    i.parent.as_ref() == Some(issue) && i.kind == Some(Kind::Implementation)
                })
                .map(|i| &i.issue),
        )
        .collect();
    let implementations = keys
        .into_iter()
        .map(|k| implementation(ready, k, items.iter().find(|i| &i.issue == k), now))
        .collect();
    let names = &ready.config.fields.status.options;
    let graph = crate::views::shell::graph(ready, false);
    let position = graph.as_ref().and_then(|g| {
        g.nodes
            .iter()
            .position(|n| &n.issue == issue)
            .map(|i| (g, i))
    });
    let (prerequisites, blocking) = position
        .map(|(g, i)| {
            (
                g.into_node(i)
                    .map(|e| g.nodes[e.from].issue.to_string())
                    .collect(),
                g.out_of(i)
                    .map(|e| g.nodes[e.to].issue.to_string())
                    .collect(),
            )
        })
        .unwrap_or_default();
    AgendaDetailView {
        source: slot.map_or_else(|| Slot::<Vec<Comment>>::default().state(), Slot::state),
        key: issue.to_string(),
        agenda: item
            .and_then(|i| i.agenda.clone())
            .unwrap_or_else(|| format!("#{}", issue.number)),
        title: item.map_or_else(|| issue.to_string(), |i| i.title.clone()),
        url: item.map(|i| i.url.clone()),
        created: item.map(|i| i.created_at.clone()),
        body: item
            .map(|i| detail::prose(&i.body).to_owned())
            .unwrap_or_default(),
        summary: queue
            .and_then(|q| q.notes.first())
            .map(|n| crate::attention::first_line(n).to_owned()),
        state: queue.map(|q| q.state.into()),
        project_status: item.and_then(|i| i.status.as_ref()).map(|s| match s {
            Status::Todo => names.todo.to_string(),
            Status::InProgress => names.in_progress.to_string(),
            Status::Done => names.done.to_string(),
            Status::Superseded => names.superseded.to_string(),
            Status::Other(s) => s.clone(),
        }),
        prerequisites,
        blocking,
        implementations,
        history,
    }
}
crate::js_out!(AgendaDetailView);
#[module]
pub struct Detail;
#[module]
impl Detail {
    pub fn view(console: Instance<Console>, issue: String, now: f64) -> Option<AgendaDetailView> {
        console.with(|console| {
            Some(build(
                console.ready()?,
                &IssueRef::try_from(issue).ok()?,
                now,
            ))
        })
    }
}
#[cfg(test)]
mod tests {
    use super::*;
    fn issue() -> IssueRef {
        IssueRef::try_from("mouriya-s-lab/meerkat-e2e-design#23".to_owned()).unwrap()
    }
    fn fixture<T: serde::de::DeserializeOwned>(text: &str) -> T {
        serde_json::from_str(
            &text
                .lines()
                .filter(|l| !l.starts_with("//"))
                .collect::<Vec<_>>()
                .join("\n"),
        )
        .unwrap()
    }
    fn draft(n: u32) -> Comment {
        let m = serde_json::json!({"v":1,"version":n,"rows":[{"id":"r","what":format!("proposal {n}"),"where":"","how":"","tradeoff":"","category":"","missingDesign":false,"deliver":null}],"supersedes":[],"resolve":null,"withdrawn":null});
        Comment {
            id: n.into(),
            html_url: format!("u{n}"),
            created_at: format!("2026-11-07T01:00:0{n}Z"),
            body: format!("<!-- meerkat:draft {m} -->"),
        }
    }
    #[test]
    fn adjacent_recorded_drafts_link_the_track_span_and_diff() {
        let comments = [draft(1), draft(3), draft(4)];
        let (h, _) = history(&issue(), &comments, &[], None);
        assert_eq!(
            h.steps,
            [
                AgendaStep::Draft {
                    round: 1,
                    version: 1
                },
                AgendaStep::Revision { from: 1, to: 3 },
                AgendaStep::Draft {
                    round: 1,
                    version: 3
                },
                AgendaStep::Revision { from: 3, to: 4 },
                AgendaStep::Draft {
                    round: 1,
                    version: 4
                }
            ]
        );
        for (i, (from, to)) in [(1, 3), (3, 4)].into_iter().enumerate() {
            let old = &h.versions[i];
            let new = &h.versions[i + 1];
            assert_eq!(old.ended.as_ref(), Some(&new.started));
            let d = new.changes.as_ref().unwrap();
            assert_eq!((d.from, d.to), (from, to));
            let line = &d.rows[0].lines[0];
            assert_eq!(line.before, Some(format!("proposal {from}")));
            assert_eq!(line.after, Some(format!("proposal {to}")));
        }
        assert!(h.versions[2].ended.is_none());
    }
    #[test]
    fn round_sessions_order_workflow_then_parsed_nanoseconds() {
        let mut sessions: Vec<Session> = fixture(include_str!(
            "../../tests/fixtures/detail/design-23-sessions.json"
        ));
        sessions.truncate(4);
        for (s, (kind, start, id)) in sessions.iter_mut().zip([
            ("arbitrate", ":00Z", "a"),
            ("vote", ":00.5Z", "v2"),
            ("revise", ":00.999999999Z", "r"),
            ("vote", ":00Z", "v1"),
        ]) {
            s.kind = kind.to_owned();
            s.started_at = format!("2026-11-07T01:00{start}");
            s.id = id.to_owned();
        }
        let (h, _) = history(&issue(), &[], &sessions, None);
        assert_eq!(
            h.rounds[0]
                .sessions
                .iter()
                .map(|s| s.id.as_str())
                .collect::<Vec<_>>(),
            ["r", "v1", "v2", "a"]
        );
    }
    #[test]
    fn design_23_places_the_veto_on_argons_first_draft_row() {
        let comments: Vec<Comment> = fixture(include_str!(
            "../../tests/fixtures/detail/design-23-comments.json"
        ));
        let (h, _) = history(&issue(), &comments, &[], None);
        let v = &h.versions[0];
        assert_eq!((v.number, v.round), (1, 1));
        let col = v.columns.iter().position(|c| c.seat == "Argon").unwrap();
        let r = v.rows.iter().find(|r| r.id == "G25-01").unwrap();
        assert_eq!(r.cells[col].stance, AgendaStance::Veto);
        assert_eq!(r.cells[col].classification.as_deref(), Some("需求"));
        assert_eq!(r.tally.veto, 1);
    }
}
