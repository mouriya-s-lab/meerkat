use std::collections::BTreeMap;

use nsh_core::prelude::*;
use serde::Serialize;
use ts_rs::TS;

use crate::{
    console::{self, Console, Ready},
    detail::{self, ImplGroup, QuestionProgress, Resolution, TimelineItem, WaitingOn},
    gh::{
        IssueRef,
        comments::Comment,
        implementations::{Loaded, finished},
        project::{Kind, ProjectItem, PullState, Status},
    },
    time,
    views::{FailureView, SourceState},
};

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub enum ImplGroupId {
    Waiting,
    Running,
    Todo,
    Done,
}

impl From<ImplGroup> for ImplGroupId {
    fn from(group: ImplGroup) -> Self {
        match group {
            ImplGroup::Waiting => Self::Waiting,
            ImplGroup::Running => Self::Running,
            ImplGroup::Todo => Self::Todo,
            ImplGroup::Done => Self::Done,
        }
    }
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct ImplLink {
    key: String,
    label: String,
}

type Agendas<'a> = BTreeMap<&'a IssueRef, &'a str>;

fn agendas(items: &[ProjectItem]) -> Agendas<'_> {
    items
        .iter()
        .filter_map(|i| Some((&i.issue, i.agenda.as_deref()?)))
        .collect()
}

fn agenda(issue: &IssueRef, names: &Agendas<'_>) -> ImplLink {
    ImplLink {
        key: issue.to_string(),
        label: names
            .get(issue)
            .map(|s| (*s).to_owned())
            .unwrap_or_else(|| format!("#{}", issue.number)),
    }
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub enum ImplPullState {
    Open,
    Closed,
    Merged,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct ImplPull {
    number: u64,
    state: ImplPullState,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct ImplementationRow {
    key: String,
    title: String,
    parent: Option<ImplLink>,
    group: ImplGroupId,
    superseded: bool,
    since: Option<f64>,
    council: Option<ImplLink>,
    last_agent: Option<f64>,
    open_questions: usize,
    pulls: Vec<ImplPull>,
    error: Option<FailureView>,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct ImplementationGroup {
    id: ImplGroupId,
    count: usize,
    rows: Vec<ImplementationRow>,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct ImplementationsView {
    groups: Vec<ImplementationGroup>,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct ImplPost {
    at: Option<f64>,
    url: String,
    text: String,
}

impl From<&Comment> for ImplPost {
    fn from(c: &Comment) -> Self {
        Self {
            at: time::parse_ms(&c.created_at),
            url: c.html_url.clone(),
            text: detail::prose(&c.body).to_owned(),
        }
    }
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct ImplEscalation {
    post: ImplPost,
    agenda: ImplLink,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(tag = "kind", rename_all = "camelCase")]
pub enum ImplOutcome {
    Waiting,
    Reply {
        post: ImplPost,
        decision: Option<ImplLink>,
    },
    Replaced {
        post: ImplPost,
        by: String,
    },
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(tag = "kind", rename_all = "camelCase")]
pub enum ImplEvent {
    Replaces {
        at: Option<f64>,
        old: String,
    },
    Agent {
        post: ImplPost,
        first: bool,
        session: String,
        host: String,
        pid: u64,
    },
    Replaced {
        post: ImplPost,
        by: String,
    },
    Question {
        number: usize,
        post: ImplPost,
        escalation: Option<ImplEscalation>,
        outcome: ImplOutcome,
    },
    Invalid {
        url: String,
        reason: String,
    },
}

fn events(timeline: Vec<TimelineItem<'_>>, names: &Agendas<'_>) -> Vec<ImplEvent> {
    let mut out = Vec::with_capacity(timeline.len());
    let mut waiting = Vec::new();
    let mut number = 0;
    let mut first = true;
    for item in timeline {
        let event = match item {
            TimelineItem::Replaces { issue, marker } => ImplEvent::Replaces {
                at: time::parse_ms(issue.created_at),
                old: marker.old.to_string(),
            },
            TimelineItem::Invalid(i) => ImplEvent::Invalid {
                url: i.comment_url.to_owned(),
                reason: i.reason,
            },
            TimelineItem::Impl(p) => ImplEvent::Agent {
                post: p.comment.into(),
                first: std::mem::replace(&mut first, false),
                session: p.marker.session,
                host: p.marker.host,
                pid: p.marker.pid,
            },
            TimelineItem::Replaced(p) => ImplEvent::Replaced {
                post: p.comment.into(),
                by: p.marker.by.to_string(),
            },
            TimelineItem::Question(thread) => {
                number += 1;
                let (escalation, outcome) = match thread.progress {
                    QuestionProgress::Open { waiting_on, .. } => (
                        match waiting_on {
                            WaitingOn::Qa => None,
                            WaitingOn::Council(p) => Some(p),
                        },
                        ImplOutcome::Waiting,
                    ),
                    QuestionProgress::Resolved {
                        escalated,
                        resolution,
                    } => (
                        escalated,
                        match resolution {
                            Resolution::Reply(p) => ImplOutcome::Reply {
                                post: p.comment.into(),
                                decision: p.marker.decision.as_ref().map(|i| agenda(i, names)),
                            },
                            Resolution::Replaced(p) => ImplOutcome::Replaced {
                                post: p.comment.into(),
                                by: p.marker.by.to_string(),
                            },
                        },
                    ),
                };
                ImplEvent::Question {
                    number,
                    post: thread.question.comment.into(),
                    escalation: escalation.map(|p| ImplEscalation {
                        post: p.comment.into(),
                        agenda: agenda(&p.marker.agenda, names),
                    }),
                    outcome,
                }
            }
        };
        if matches!(
            event,
            ImplEvent::Question {
                outcome: ImplOutcome::Waiting,
                ..
            }
        ) {
            waiting.push(event);
        } else {
            out.push(event);
        }
    }
    out.append(&mut waiting);
    out
}

fn row(
    item: &ProjectItem,
    timeline: Option<&[TimelineItem<'_>]>,
    names: &Agendas<'_>,
    error: Option<FailureView>,
) -> ImplementationRow {
    let summary = detail::impl_summary(
        finished(item),
        item.status == Some(Status::InProgress),
        timeline,
    );
    ImplementationRow {
        key: item.issue.to_string(), title: item.title.clone(), parent: item.parent.as_ref().map(|p| agenda(p, names)),
        group: summary.group.into(), superseded: item.status == Some(Status::Superseded),
        since: summary.open_question.as_ref().and_then(|q| time::parse_ms(&q.since)), council: summary.open_question.and_then(|q| q.council.map(|i| agenda(&i,names))),
        open_questions: timeline.unwrap_or_default().iter().filter(|t| matches!(t, TimelineItem::Question(thread) if matches!(thread.progress, QuestionProgress::Open { .. }))).count(),
        last_agent: summary.last_impl.and_then(|(_, at)| time::parse_ms(&at)),
        pulls: item.pulls.iter().map(|p| ImplPull { number: p.number, state: match p.state { PullState::Open => ImplPullState::Open, PullState::Closed => ImplPullState::Closed, PullState::Merged => ImplPullState::Merged } }).collect(), error,
    }
}

fn grouped(items: &[ProjectItem], loaded: Option<&Loaded>, now: f64) -> ImplementationsView {
    let names = agendas(items);
    let held: BTreeMap<_, _> = loaded
        .into_iter()
        .flat_map(|l| &l.implementations)
        .map(|i| (&i.item.issue, &i.comments))
        .collect();
    let failed: BTreeMap<_, _> = loaded
        .into_iter()
        .flat_map(|l| &l.failed)
        .map(|(i, e)| (i, e))
        .collect();
    let mut buckets = [const { Vec::new() }; 4];
    for item in items
        .iter()
        .filter(|i| i.kind == Some(Kind::Implementation))
    {
        let timeline = held
            .get(&item.issue)
            .map(|cs| detail::question_timeline(item.text(), cs, time::instant(now)));
        let row = row(
            item,
            timeline.as_deref(),
            &names,
            failed.get(&item.issue).map(|e| (*e).into()),
        );
        buckets[row.group as usize].push((item, row));
    }
    let groups = ImplGroup::ALL
        .into_iter()
        .zip(buckets)
        .filter(|(_, rows)| !rows.is_empty())
        .map(|(group, mut rows)| {
            match group {
                ImplGroup::Waiting => {
                    rows.sort_by(|a, b| a.1.since.partial_cmp(&b.1.since).unwrap())
                }
                ImplGroup::Running => {
                    rows.sort_by(|a, b| b.1.last_agent.partial_cmp(&a.1.last_agent).unwrap())
                }
                ImplGroup::Todo => rows.sort_by(|a, b| a.0.issue.cmp(&b.0.issue)),
                ImplGroup::Done => {
                    rows.sort_by_cached_key(|(i, _)| std::cmp::Reverse(time::parse(&i.updated_at)))
                }
            }
            ImplementationGroup {
                id: group.into(),
                count: rows.len(),
                rows: rows.into_iter().map(|(_, row)| row).collect(),
            }
        })
        .collect();
    ImplementationsView { groups }
}

fn build(ready: &Ready, now: f64) -> Option<ImplementationsView> {
    Some(grouped(
        ready.store.project.data()?,
        ready.store.implementations.data(),
        now,
    ))
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct ImplementationDetailView {
    row: ImplementationRow,
    body: String,
    url: String,
    updated: String,
    held: bool,
    comments: Option<SourceState>,
    timeline: Option<Vec<ImplEvent>>,
}

fn detail_view(ready: &Ready, issue: &IssueRef, now: f64) -> Option<ImplementationDetailView> {
    let project = ready.store.project.data()?;
    let item = project
        .iter()
        .find(|i| i.kind == Some(Kind::Implementation) && i.issue == *issue)?;
    let names = agendas(project);
    let held = ready
        .store
        .implementations
        .data()
        .and_then(|l| l.implementations.iter().find(|i| i.item.issue == *issue));
    let slot = console::comments(ready, issue);
    let timeline = held
        .map(|i| &i.comments)
        .or_else(|| slot.and_then(|s| s.data()))
        .map(|c| detail::question_timeline(item.text(), c, time::instant(now)));
    Some(ImplementationDetailView {
        row: row(item, timeline.as_deref(), &names, None),
        body: detail::prose(&item.body).to_owned(),
        url: item.url.clone(),
        updated: item.updated_at.clone(),
        held: held.is_some(),
        comments: slot.map(|s| s.state()),
        timeline: timeline.map(|t| events(t, &names)),
    })
}

crate::js_out!(ImplementationsView, ImplementationDetailView);

#[module]
pub struct Implementations;

#[module]
impl Implementations {
    pub fn view(console: Instance<Console>, now: f64) -> Option<ImplementationsView> {
        console.with(|c| build(c.ready()?, now))
    }
    pub fn detail(
        console: Instance<Console>,
        issue: String,
        now: f64,
    ) -> Option<ImplementationDetailView> {
        let issue = IssueRef::try_from(issue).ok()?;
        console.with(|c| detail_view(c.ready()?, &issue, now))
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::{
        config::schema::Project,
        failure::Failure,
        gh::{implementations::Implementation, project::recorded_items},
    };

    fn uncomment(raw: &str) -> String {
        raw.lines()
            .filter(|l| !l.starts_with("//"))
            .collect::<Vec<_>>()
            .join("\n")
    }

    fn item(number: u64) -> ProjectItem {
        let fields = serde_yaml_ng::from_str::<Project>(include_str!(
            "../../tests/fixtures/config/shared/project.yaml"
        ))
        .unwrap()
        .fields;
        let json = uncomment(include_str!(
            "../../tests/fixtures/detail/github-project-open-implementations.json"
        ));
        recorded_items(json.as_bytes(), &fields)
            .into_iter()
            .find(|i| {
                i.issue.number == number
                    && i.issue.repo.to_string() == "mouriya-s-lab/meerkat-e2e-code"
            })
            .unwrap()
    }

    #[test]
    fn partial_failure_stays_with_its_issue() {
        let waiting = item(16);
        let failed = item(13);
        let loaded = Loaded {
            implementations: vec![Implementation {
                item: waiting.clone(),
                comments: serde_json::from_str(&uncomment(include_str!(
                    "../../tests/fixtures/detail/code-16-comments.json"
                )))
                .unwrap(),
            }],
            failed: vec![(failed.issue.clone(), Failure::Said("HTTP 404".into()))],
        };
        let view = grouped(&[failed, item(3), waiting], Some(&loaded), 0.);
        let groups = view.groups.iter().map(|g| g.id).collect::<Vec<_>>();
        assert_eq!(
            groups,
            [ImplGroupId::Waiting, ImplGroupId::Todo, ImplGroupId::Done]
        );
        let waiting = &view.groups[0].rows[0];
        assert!(waiting.error.is_none());
        assert_eq!(waiting.open_questions, 1);
        assert!(waiting.council.as_ref().unwrap().key.ends_with("#13"));
        let failed = &view.groups[1].rows[0];
        assert!(failed.key.ends_with("#13"));
        assert_eq!(
            failed.error,
            Some(FailureView::Said {
                text: "HTTP 404".into()
            })
        );
    }

    #[test]
    fn done_orders_by_instant_not_timestamp_spelling() {
        let mut early = item(3);
        early.updated_at = "2026-10-11T00:00:05Z".into();
        let mut late = item(12);
        late.updated_at = "2026-10-11T00:00:05.123Z".into();
        let groups = grouped(&[early, late], None, 0.).groups;
        assert_eq!(groups[0].count, 2);
        assert!(groups[0].rows[0].key.ends_with("#12"));
    }

    #[test]
    fn recorded_reply_remains_attached_to_its_question() {
        let item = item(3);
        let comments: Vec<Comment> = serde_json::from_str(&uncomment(include_str!(
            "../../tests/fixtures/detail/code-3-comments.json"
        )))
        .unwrap();
        let timeline = events(
            detail::question_timeline(item.text(), &comments, time::instant(0.)),
            &BTreeMap::new(),
        );
        let ImplEvent::Question {
            post,
            outcome:
                ImplOutcome::Reply {
                    post: reply,
                    decision: None,
                },
            ..
        } = &timeline[0]
        else {
            panic!("expected a qa reply")
        };
        assert!(post.text.contains("还是在过滤结果里从 1 重新编号"));
        assert!(reply.text.starts_with("应沿用便签在全部便签中的原编号"));
        assert!(reply.at.unwrap() > post.at.unwrap());
        assert_eq!(reply.url, comments[1].html_url);
    }
}
