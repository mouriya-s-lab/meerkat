use nsh_core::prelude::*;
use serde::{Deserialize, Serialize};
use ts_rs::TS;

use super::shell;
use crate::{
    config::{Fields, LengthToken, Theme},
    console::{Console, Ready},
    dag::{self, Closed, EdgeKind, Fallback, Graph, Group, Node, NodeKind, NodeState, StatusGroup},
    gh::project::{Proposer, Status},
    programs::QueueState,
    time,
};

#[derive(Debug, Clone, Copy, PartialEq, Serialize, Deserialize, TS)]
#[serde(rename_all = "camelCase")]
pub enum IssueGroup {
    Attention,
    Deliberating,
    Ready,
    Waiting,
    Closed,
}

impl From<Group> for IssueGroup {
    fn from(g: Group) -> Self {
        match g {
            Group::Attention => Self::Attention,
            Group::Deliberating => Self::Deliberating,
            Group::Ready => Self::Ready,
            Group::Waiting => Self::Waiting,
            Group::Closed => Self::Closed,
        }
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Serialize, Deserialize, TS)]
#[serde(rename_all = "camelCase")]
pub enum FinishedMode {
    Fold,
    Show,
    Hide,
}

impl From<FinishedMode> for Closed {
    fn from(mode: FinishedMode) -> Self {
        match mode {
            FinishedMode::Fold => Self::Fold,
            FinishedMode::Show => Self::Show,
            FinishedMode::Hide => Self::Hide,
        }
    }
}

#[derive(Debug, Clone, PartialEq, Serialize, Deserialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct IssueFilters {
    pub group: Option<IssueGroup>,
    pub finished: FinishedMode,
    pub query: String,
    pub selected: Option<String>,
}

#[derive(Debug, Clone, Copy, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub enum IssueVerdict {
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

impl From<QueueState> for IssueVerdict {
    fn from(q: QueueState) -> Self {
        match q {
            QueueState::Decided => Self::Decided,
            QueueState::Superseded => Self::Superseded,
            QueueState::Closed => Self::Closed,
            QueueState::Blocked => Self::Blocked,
            QueueState::Held => Self::Held,
            QueueState::Deliberating => Self::Deliberating,
            QueueState::Interrupted => Self::Interrupted,
            QueueState::Failed => Self::Failed,
            QueueState::Ready => Self::Ready,
        }
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub enum IssueFallback {
    Unlisted,
    Unreachable,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(tag = "kind", rename_all = "camelCase")]
pub enum IssueStatus {
    Queue {
        state: IssueVerdict,
    },
    Project {
        status: Option<String>,
        why: IssueFallback,
    },
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(tag = "kind", rename_all = "camelCase")]
pub enum IssueHeading {
    Council { group: IssueGroup },
    Status { name: Option<String> },
    IssueClosed,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct IssueSection {
    pub heading: IssueHeading,
    pub count: usize,
    pub rows: Vec<usize>,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct IssueReview {
    pub round: u32,
    pub version: Option<u32>,
    pub votes: Vec<String>,
    pub pending: Vec<String>,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct IssueBox {
    pub x: f32,
    pub y: f32,
    pub width: f32,
    pub height: f32,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct AgendaNode {
    pub key: String,
    pub agenda: String,
    pub title: String,
    pub url: String,
    pub user: bool,
    pub proposer: Option<String>,
    pub status: IssueStatus,
    pub closed: bool,
    pub superseded: bool,
    pub updated_ms: Option<f64>,
    pub completed: u32,
    pub total: u32,
    pub notes: Vec<String>,
    pub review: Option<IssueReview>,
    pub bounds: Option<IssueBox>,
    pub waits: Vec<usize>,
    pub blocks_open: Vec<usize>,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(tag = "kind", rename_all = "camelCase")]
pub enum IssueEdgeKind {
    Prerequisite,
    Ignored { notes: Vec<String> },
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct IssueEdge {
    pub from: usize,
    pub to: usize,
    pub relation: IssueEdgeKind,
    pub route: Option<[(f32, f32); 4]>,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct IssueDiagram {
    pub width: f32,
    pub height: f32,
    pub column_x: Vec<f32>,
    pub columns: Vec<Vec<usize>>,
    pub folded: Vec<usize>,
    pub chains: Vec<Vec<usize>>,
    pub edges: Vec<IssueEdge>,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct IgnoredIssue {
    pub node: usize,
    pub notes: Vec<String>,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct IssueInspector {
    pub node: usize,
    pub prerequisites: Vec<usize>,
    pub blocks: Vec<usize>,
    pub ignored: Vec<IgnoredIssue>,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct IssuesView {
    pub nodes: Vec<AgendaNode>,
    pub groups: Vec<IssueSection>,
    pub diagram: IssueDiagram,
    pub inspector: Option<IssueInspector>,
    pub open: usize,
    pub status_field: String,
}

crate::js_serde!(IssueFilters);
crate::js_out!(IssuesView);

fn option_name(status: &Status, fields: &Fields) -> String {
    let names = &fields.status.options;
    match status {
        Status::Todo => names.todo.to_string(),
        Status::InProgress => names.in_progress.to_string(),
        Status::Done => names.done.to_string(),
        Status::Superseded => names.superseded.to_string(),
        Status::Other(s) => s.clone(),
    }
}

fn matches_query(node: &Node, query: &str) -> bool {
    query.is_empty()
        || node.title.to_lowercase().contains(query)
        || node
            .agenda
            .as_ref()
            .is_some_and(|a| a.to_lowercase().contains(query))
        || node.issue.number.to_string() == query
}

fn sizes(theme: &Theme) -> dag::Sizes {
    use LengthToken::*;
    dag::Sizes {
        node_width: theme.length(DagNodeWidth),
        node_height: theme.length(DagNodeHeight),
        column_gap: theme.length(DagColumnGap),
        node_gap: theme.length(DagNodeGap),
        label: theme.length(Space6),
    }
}

fn project_view(
    graph: &Graph,
    fields: &Fields,
    sizes: dag::Sizes,
    filters: &IssueFilters,
) -> IssuesView {
    let query = filters.query.trim().trim_start_matches('#').to_lowercase();
    let keep = |node: &Node| {
        filters
            .group
            .is_none_or(|g| Some(g) == node.state.group().map(Into::into))
            && matches_query(node, &query)
    };
    let finished = filters.finished.into();
    let layout = dag::layout(graph, finished, &keep);
    let geometry = dag::geometry(graph, &layout, sizes);
    let mut groups = Vec::new();
    for g in Group::ALL {
        let mut rows = dag::rows(graph, g, &keep);
        let count = rows.len();
        if g == Group::Closed {
            match finished {
                Closed::Hide => continue,
                Closed::Fold => rows.truncate(dag::LATEST_CLOSED),
                Closed::Show => (),
            }
        }
        if count > 0 {
            groups.push(IssueSection {
                heading: IssueHeading::Council { group: g.into() },
                count,
                rows,
            });
        }
    }
    for (key, rows) in dag::status_groups(graph, &keep) {
        let heading = match key {
            StatusGroup::IssueClosed => IssueHeading::IssueClosed,
            StatusGroup::Status(status) => IssueHeading::Status {
                name: status.as_ref().map(|s| option_name(s, fields)),
            },
        };
        groups.push(IssueSection {
            heading,
            count: rows.len(),
            rows,
        });
    }
    let nodes: Vec<_> = graph
        .nodes
        .iter()
        .enumerate()
        .map(|(i, n)| {
            let status = match &n.state {
                NodeState::Queue(q) => IssueStatus::Queue { state: (*q).into() },
                NodeState::Project { status, why, .. } => IssueStatus::Project {
                    status: status.as_ref().map(|s| option_name(s, fields)),
                    why: match why {
                        Fallback::Unlisted => IssueFallback::Unlisted,
                        Fallback::Unreachable => IssueFallback::Unreachable,
                    },
                },
            };
            AgendaNode {
                key: n.issue.to_string(),
                agenda: n
                    .agenda
                    .clone()
                    .unwrap_or_else(|| format!("#{}", n.issue.number)),
                title: n.title.clone(),
                url: n.url.clone(),
                user: match n.kind {
                    NodeKind::User => true,
                    NodeKind::Proposal => false,
                },
                proposer: n.proposer.as_ref().map(|p| match p {
                    Proposer::User => fields.proposer.options.user.to_string(),
                    Proposer::Qa => fields.proposer.options.qa.to_string(),
                    Proposer::Coordination => fields.proposer.options.coordination.to_string(),
                    Proposer::Other(s) => s.clone(),
                }),
                status,
                closed: n.state.closed(),
                superseded: n.state.superseded(),
                updated_ms: time::parse_ms(&n.updated_at),
                completed: n.sub_issues.completed,
                total: n.sub_issues.total,
                notes: n.notes.clone(),
                review: n.review.as_ref().map(|r| IssueReview {
                    round: r.round,
                    version: r.version,
                    votes: r.votes.clone(),
                    pending: r.pending.clone(),
                }),
                bounds: geometry.boxes[i].map(|r| IssueBox {
                    x: r.x,
                    y: r.y,
                    width: r.w,
                    height: r.h,
                }),
                waits: graph.open_prerequisites(i),
                blocks_open: graph
                    .out_of(i)
                    .filter(|e| !graph.nodes[e.to].state.closed())
                    .map(|e| e.to)
                    .collect(),
            }
        })
        .collect();
    let edges = graph
        .edges
        .iter()
        .map(|e| IssueEdge {
            from: e.from,
            to: e.to,
            relation: match &e.kind {
                EdgeKind::Prerequisite => IssueEdgeKind::Prerequisite,
                EdgeKind::Ignored { notes } => IssueEdgeKind::Ignored {
                    notes: notes.clone(),
                },
            },
            route: geometry.boxes[e.from]
                .zip(geometry.boxes[e.to])
                .map(|(a, b)| dag::route(a, b)),
        })
        .collect();
    let inspector = filters
        .selected
        .as_ref()
        .and_then(|s| nodes.iter().position(|n| n.key == *s))
        .map(|i| {
            let mut prerequisites = Vec::new();
            let mut ignored = Vec::new();
            for edge in graph.into_node(i) {
                match &edge.kind {
                    EdgeKind::Prerequisite => prerequisites.push(edge.from),
                    EdgeKind::Ignored { notes } => ignored.push(IgnoredIssue {
                        node: edge.from,
                        notes: notes.clone(),
                    }),
                }
            }
            IssueInspector {
                node: i,
                prerequisites,
                ignored,
                blocks: graph.out_of(i).map(|e| e.to).collect(),
            }
        });
    IssuesView {
        open: nodes.iter().filter(|n| !n.closed).count(),
        status_field: fields.status.name.to_string(),
        nodes,
        groups,
        inspector,
        diagram: IssueDiagram {
            width: geometry.width,
            height: geometry.height,
            column_x: geometry.columns,
            columns: layout.columns,
            folded: layout.folded,
            chains: layout.chains,
            edges,
        },
    }
}

fn build(ready: &Ready, _now: f64, user_only: bool, filters: &IssueFilters) -> Option<IssuesView> {
    let graph = shell::graph(ready, user_only)?;
    Some(project_view(
        &graph,
        &ready.config.fields,
        sizes(&ready.config.theme),
        filters,
    ))
}

#[module]
pub struct Issues;

#[module]
impl Issues {
    pub fn view(
        console: Instance<Console>,
        now: f64,
        user_only: bool,
        filters: IssueFilters,
    ) -> Option<IssuesView> {
        console.with(|console| build(console.ready()?, now, user_only, &filters))
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::{
        config::{schema::Project, theme},
        dag::Council,
        gh::project::recorded_items,
    };
    use std::collections::BTreeSet;

    const REPO: &str = "mouriya-s-lab/meerkat-e2e-agenda";

    fn view_with_council(mode: FinishedMode, selected: u64, council: Council<'_>) -> IssuesView {
        let fields = serde_yaml_ng::from_str::<Project>(include_str!(
            "../../tests/fixtures/config/shared/project.yaml"
        ))
        .unwrap()
        .fields;
        let items = recorded_items(
            include_bytes!("../../tests/fixtures/responses/github-project.json"),
            &fields,
        );
        let repo = items
            .iter()
            .find(|it| it.issue.repo.to_string() == REPO)
            .unwrap()
            .issue
            .repo
            .clone();
        let graph = dag::build(&items, council, &repo, false);
        let theme = theme::parse(include_str!(
            "../../tests/fixtures/config/meerkat/theme.json"
        ))
        .unwrap();
        project_view(
            &graph,
            &fields,
            sizes(&theme),
            &IssueFilters {
                group: None,
                finished: mode,
                query: String::new(),
                selected: Some(format!("{REPO}#{selected}")),
            },
        )
    }

    fn view(mode: FinishedMode, selected: u64) -> IssuesView {
        view_with_council(mode, selected, Council::Unreachable)
    }

    #[test]
    fn verdicts_precede_project_groups_for_matching_records_only() {
        use crate::programs::QueueEntry;
        let mut queue: Vec<QueueEntry> = serde_json::from_slice(include_bytes!(
            "../../tests/fixtures/responses/council-queue.json"
        ))
        .unwrap();
        for (entry, (number, state)) in queue.iter_mut().zip([
            (7, QueueState::Closed),
            (6, QueueState::Held),
            (5, QueueState::Ready),
            (4, QueueState::Deliberating),
            (3, QueueState::Failed),
        ]) {
            entry.reference = format!("{REPO}#{number}").try_into().unwrap();
            entry.state = state;
        }
        let v = view_with_council(FinishedMode::Show, 4, Council::Queue(&queue));
        let expected = [
            IssueGroup::Attention,
            IssueGroup::Deliberating,
            IssueGroup::Ready,
            IssueGroup::Waiting,
            IssueGroup::Closed,
        ];
        for (i, group) in expected.into_iter().enumerate() {
            let section = &v.groups[i];
            assert_eq!(section.heading, IssueHeading::Council { group });
            assert_eq!(section.count, 1);
            assert_eq!(v.nodes[section.rows[0]].key, format!("{REPO}#{}", i + 3));
        }
        assert_eq!(v.groups.last().unwrap().heading, IssueHeading::IssueClosed);
        assert!(v.nodes.iter().all(|n| n.key.starts_with(REPO)));
    }

    #[test]
    fn recorded_membership_and_closed_issue_group() {
        let v = view(FinishedMode::Show, 85);
        let list: BTreeSet<_> = v
            .groups
            .iter()
            .flat_map(|g| &g.rows)
            .map(|&i| &v.nodes[i].key)
            .collect();
        let diagram: BTreeSet<_> = v
            .diagram
            .columns
            .iter()
            .flatten()
            .map(|&i| &v.nodes[i].key)
            .collect();
        assert_eq!(list, diagram);
        assert!(list.iter().all(|key| key.starts_with(&format!("{REPO}#"))));
        let closed = v.groups.last().unwrap();
        assert_eq!(closed.heading, IssueHeading::IssueClosed);
        assert_eq!(closed.count, 3);
        assert_eq!(v.nodes[closed.rows[0]].title, "closed 状态夹具");
        assert!(v.nodes[closed.rows[0]].closed);
        assert_eq!(
            v.groups
                .iter()
                .map(|g| g.heading.clone())
                .collect::<Vec<_>>(),
            vec![
                IssueHeading::Status {
                    name: Some("In Progress".into())
                },
                IssueHeading::Status {
                    name: Some("Done".into())
                },
                IssueHeading::Status {
                    name: Some("Superseded".into())
                },
                IssueHeading::IssueClosed
            ]
        );
        assert_eq!(v.nodes[v.groups[0].rows[0]].key, format!("{REPO}#86"));
        assert!(
            v.groups[1]
                .rows
                .iter()
                .any(|&i| v.nodes[i].key == format!("{REPO}#5"))
        );
    }

    #[test]
    fn recorded_edges_and_folded_chain() {
        let v = view(FinishedMode::Show, 5);
        let id = |i: usize| &v.nodes[i].title;
        let selected = v.inspector.unwrap();
        assert_eq!(id(selected.node), "C1 ev: user 2");
        assert_eq!(
            selected
                .prerequisites
                .iter()
                .map(|&i| id(i).as_str())
                .collect::<Vec<_>>(),
            ["C1 ev: user 1"]
        );
        let counted = v
            .diagram
            .edges
            .iter()
            .find(|e| e.to == selected.node && e.from == selected.prerequisites[0])
            .unwrap();
        assert_eq!(counted.relation, IssueEdgeKind::Prerequisite);
        assert!(counted.route.is_some());
        assert!(v.diagram.edges.iter().any(|e| matches!(
            e.relation,
            IssueEdgeKind::Ignored { .. }
        ) && id(e.from) == "C1 ev: proposal 1"
            && id(e.to) == "C1 ev: proposal 2"));
        let fold = view(FinishedMode::Fold, 4);
        let from = fold.inspector.as_ref().unwrap();
        let to = from
            .blocks
            .iter()
            .copied()
            .find(|&i| fold.nodes[i].title == "C1 ev: user 2")
            .unwrap();
        assert!(
            fold.diagram
                .chains
                .iter()
                .any(|chain| chain.windows(2).any(|pair| pair == [from.node, to]))
        );
        assert!(fold.diagram.folded.contains(&to) && fold.nodes[to].bounds.is_none());
    }
}
