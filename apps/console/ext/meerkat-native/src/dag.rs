
use std::collections::HashMap;

use crate::{
    config::RepoName,
    gh::{
        IssueRef,
        project::{IssueState, Kind, ProjectItem, Proposer, Status, SubIssues},
    },
    programs::{QueueEntry, QueueState, ReviewProgress},
};

#[derive(Debug, Clone, Copy)]
pub enum Council<'a> {
    Queue(&'a [QueueEntry]),
    Unreachable,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum NodeKind {
    User,
    Proposal,
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub enum NodeState {
    Queue(QueueState),
    Project {
        status: Option<Status>,
        issue_closed: bool,
        why: Fallback,
    },
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Fallback {
    Unreachable,
    Unlisted,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, PartialOrd, Ord, Hash)]
pub enum Group {
    Attention,
    Deliberating,
    Ready,
    Waiting,
    Closed,
}

impl Group {
    pub const ALL: [Group; 5] = [
        Group::Attention,
        Group::Deliberating,
        Group::Ready,
        Group::Waiting,
        Group::Closed,
    ];
}

impl NodeState {
    pub fn group(&self) -> Option<Group> {
        match self {
            NodeState::Queue(state) => Some(match state {
                QueueState::Failed | QueueState::Interrupted => Group::Attention,
                QueueState::Deliberating => Group::Deliberating,
                QueueState::Ready => Group::Ready,
                QueueState::Blocked | QueueState::Held => Group::Waiting,
                QueueState::Decided | QueueState::Superseded | QueueState::Closed => Group::Closed,
            }),
            NodeState::Project { .. } => None,
        }
    }

    pub fn closed(&self) -> bool {
        match self {
            NodeState::Queue(state) => state.finished(),
            NodeState::Project { status, issue_closed, .. } => {
                *issue_closed || matches!(status, Some(Status::Done | Status::Superseded))
            }
        }
    }

    pub fn superseded(&self) -> bool {
        matches!(
            self,
            NodeState::Queue(QueueState::Superseded)
                | NodeState::Project {
                    status: Some(Status::Superseded),
                    ..
                }
        )
    }
}

#[derive(Debug, Clone, PartialEq)]
pub struct Node {
    pub issue: IssueRef,
    pub title: String,
    pub url: String,
    pub updated_at: String,
    pub kind: NodeKind,
    pub agenda: Option<String>,
    pub proposer: Option<Proposer>,
    pub state: NodeState,
    pub review: Option<ReviewProgress>,
    pub sub_issues: SubIssues,
    pub blocked_by: Vec<IssueRef>,
    pub notes: Vec<String>,
}

#[derive(Debug, Clone, PartialEq)]
pub struct Edge {
    pub from: usize,
    pub to: usize,
    pub kind: EdgeKind,
}

#[derive(Debug, Clone, PartialEq)]
pub enum EdgeKind {
    Prerequisite,
    Ignored { notes: Vec<String> },
}

#[derive(Debug, Clone, PartialEq, Default)]
pub struct Graph {
    pub nodes: Vec<Node>,
    pub edges: Vec<Edge>,
    pub hidden: usize,
}

impl Graph {
    pub fn into_node(&self, at: usize) -> impl Iterator<Item = &Edge> {
        let counted = self
            .edges
            .iter()
            .filter(move |e| e.to == at && e.kind == EdgeKind::Prerequisite);
        let ignored = self
            .edges
            .iter()
            .filter(move |e| e.to == at && e.kind != EdgeKind::Prerequisite);
        counted.chain(ignored)
    }

    pub fn out_of(&self, at: usize) -> impl Iterator<Item = &Edge> {
        self.edges
            .iter()
            .filter(move |e| e.from == at && e.kind == EdgeKind::Prerequisite)
    }

    pub fn open_prerequisites(&self, at: usize) -> Vec<usize> {
        self.edges
            .iter()
            .filter(|e| {
                e.to == at && e.kind == EdgeKind::Prerequisite && !self.nodes[e.from].state.closed()
            })
            .map(|e| e.from)
            .collect()
    }
}

pub fn build(
    items: &[ProjectItem],
    council: Council<'_>,
    agenda: &RepoName,
    user_only: bool,
) -> Graph {
    let queue: HashMap<&IssueRef, &QueueEntry> = match council {
        Council::Queue(entries) => entries.iter().map(|e| (&e.reference, e)).collect(),
        Council::Unreachable => HashMap::new(),
    };
    let mut all: Vec<Node> = items
        .iter()
        .filter(|item| item.issue.repo == *agenda)
        .filter_map(|item| {
            let kind = match item.kind {
                Some(Kind::User) => NodeKind::User,
                Some(Kind::Proposal) => NodeKind::Proposal,
                Some(Kind::Implementation | Kind::Other(_)) | None => return None,
            };
            let entry = queue.get(&item.issue);
            let issue_closed = item.state == IssueState::Closed;
            let state = match (council, entry) {
                (_, Some(entry)) => NodeState::Queue(entry.state),
                (Council::Queue(_), None) => NodeState::Project {
                    status: item.status.clone(),
                    issue_closed,
                    why: Fallback::Unlisted,
                },
                (Council::Unreachable, None) => NodeState::Project {
                    status: item.status.clone(),
                    issue_closed,
                    why: Fallback::Unreachable,
                },
            };
            Some(Node {
                issue: item.issue.clone(),
                title: item.title.clone(),
                url: item.url.clone(),
                updated_at: item.updated_at.clone(),
                kind,
                agenda: item.agenda.clone(),
                proposer: item.proposer.clone(),
                state,
                review: entry.and_then(|e| e.review.clone()),
                sub_issues: item.sub_issues,
                blocked_by: item.blocked_by.clone(),
                notes: entry.map(|e| e.notes.clone()).unwrap_or_default(),
            })
        })
        .collect();
    all.sort_by(queue_order);
    let edges = edges_of(&all);
    let shown = shown(&all, &edges, user_only);
    let hidden = shown.iter().filter(|shown| !**shown).count();
    let mut renumber = vec![None; all.len()];
    let mut nodes = Vec::new();
    for (i, node) in all.into_iter().enumerate() {
        if shown[i] {
            renumber[i] = Some(nodes.len());
            nodes.push(node);
        }
    }
    let edges = edges
        .into_iter()
        .filter_map(|edge| {
            Some(Edge {
                from: renumber[edge.from]?,
                to: renumber[edge.to]?,
                kind: edge.kind,
            })
        })
        .collect();
    Graph {
        nodes,
        edges,
        hidden,
    }
}

fn edges_of(nodes: &[Node]) -> Vec<Edge> {
    let index: HashMap<&IssueRef, usize> = nodes
        .iter()
        .enumerate()
        .map(|(i, n)| (&n.issue, i))
        .collect();
    let mut edges = Vec::new();
    for (to, node) in nodes.iter().enumerate() {
        for blocker in &node.blocked_by {
            let Some(&from) = index.get(blocker) else {
                continue;
            };
            let kind = match nodes[from].kind {
                NodeKind::User => EdgeKind::Prerequisite,
                NodeKind::Proposal => EdgeKind::Ignored {
                    notes: node
                        .notes
                        .iter()
                        .filter(|note| names(note, blocker))
                        .cloned()
                        .collect(),
                },
            };
            edges.push(Edge { from, to, kind });
        }
    }
    edges
}

fn names(note: &str, issue: &IssueRef) -> bool {
    let name = issue.to_string();
    let part_of_name = |c: char| c.is_ascii_alphanumeric() || matches!(c, '-' | '_' | '.' | '/');
    note.match_indices(&name).any(|(at, _)| {
        let before = note[..at].chars().next_back();
        let after = note[at + name.len()..].chars().next();
        !before.is_some_and(part_of_name) && !after.is_some_and(|c| c.is_ascii_digit())
    })
}

fn shown(nodes: &[Node], edges: &[Edge], user_only: bool) -> Vec<bool> {
    let mut keep: Vec<bool> = nodes
        .iter()
        .map(|n| !user_only || n.kind == NodeKind::User)
        .collect();
    if user_only {
        let mut next: Vec<usize> = (0..nodes.len()).filter(|&i| keep[i]).collect();
        while let Some(from) = next.pop() {
            for edge in edges {
                if edge.from == from && edge.kind == EdgeKind::Prerequisite && !keep[edge.to] {
                    keep[edge.to] = true;
                    next.push(edge.to);
                }
            }
        }
    }
    keep
}

fn queue_order(a: &Node, b: &Node) -> std::cmp::Ordering {
    (a.kind != NodeKind::User)
        .cmp(&(b.kind != NodeKind::User))
        .then_with(|| agenda_key(a).cmp(&agenda_key(b)))
        .then_with(|| a.issue.cmp(&b.issue))
}

fn agenda_key(node: &Node) -> (bool, u64) {
    match node.agenda.as_deref().and_then(agenda_number) {
        Some(n) => (false, n),
        None => (true, 0),
    }
}

pub fn agenda_number(agenda: &str) -> Option<u64> {
    let agenda = agenda.trim();
    let digits = agenda.len() - agenda.trim_end_matches(|c: char| c.is_ascii_digit()).len();
    agenda[agenda.len() - digits..].parse().ok()
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Closed {
    Fold,
    Show,
    Hide,
}

impl Closed {
    pub fn from_hide_decided(hide: bool) -> Self {
        if hide { Closed::Fold } else { Closed::Show }
    }

    pub fn next(self) -> Self {
        match self {
            Closed::Fold => Closed::Show,
            Closed::Show => Closed::Hide,
            Closed::Hide => Closed::Fold,
        }
    }
}

pub const LATEST_CLOSED: usize = 3;

pub fn rows(graph: &Graph, group: Group, keep: &dyn Fn(&Node) -> bool) -> Vec<usize> {
    let mut rows: Vec<usize> = (0..graph.nodes.len())
        .filter(|&i| graph.nodes[i].state.group() == Some(group) && keep(&graph.nodes[i]))
        .collect();
    if group == Group::Closed {
        rows.sort_by(|&a, &b| graph.nodes[b].updated_at.cmp(&graph.nodes[a].updated_at));
    }
    rows
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub enum StatusGroup {
    Status(Option<Status>),
    IssueClosed,
}

pub fn status_groups(graph: &Graph, keep: &dyn Fn(&Node) -> bool) -> Vec<(StatusGroup, Vec<usize>)> {
    let mut groups: Vec<(StatusGroup, Vec<usize>)> = Vec::new();
    for (i, node) in graph.nodes.iter().enumerate() {
        let NodeState::Project { status, issue_closed, .. } = &node.state else {
            continue;
        };
        if !keep(node) {
            continue;
        }
        let key = match status {
            Some(Status::Done | Status::Superseded) => StatusGroup::Status(status.clone()),
            _ if *issue_closed => StatusGroup::IssueClosed,
            _ => StatusGroup::Status(status.clone()),
        };
        match groups.iter_mut().find(|(s, _)| *s == key) {
            Some((_, rows)) => rows.push(i),
            None => groups.push((key, vec![i])),
        }
    }
    groups.sort_by(|(a, _), (b, _)| status_order(a).cmp(&status_order(b)));
    for (_, rows) in &mut groups {
        if graph.nodes[rows[0]].state.closed() {
            rows.sort_by(|&a, &b| graph.nodes[b].updated_at.cmp(&graph.nodes[a].updated_at));
        }
    }
    groups
}

fn status_order(group: &StatusGroup) -> (u8, &str) {
    match group {
        StatusGroup::Status(Some(Status::InProgress)) => (0, ""),
        StatusGroup::Status(Some(Status::Todo)) => (1, ""),
        StatusGroup::Status(Some(Status::Other(name))) => (2, name),
        StatusGroup::Status(None) => (3, ""),
        StatusGroup::Status(Some(Status::Done)) => (4, ""),
        StatusGroup::Status(Some(Status::Superseded)) => (5, ""),
        StatusGroup::IssueClosed => (6, ""),
    }
}

#[derive(Debug, Clone, PartialEq, Default)]
pub struct Layout {
    pub columns: Vec<Vec<usize>>,
    pub cyclic: Vec<usize>,
    pub folded: Vec<usize>,
    pub chains: Vec<Vec<usize>>,
}

impl Layout {
    pub fn column_of(&self, node: usize) -> Option<usize> {
        self.columns.iter().position(|c| c.contains(&node))
    }
}

pub fn layout(graph: &Graph, closed: Closed, keep: &dyn Fn(&Node) -> bool) -> Layout {
    let n = graph.nodes.len();
    let kept: Vec<bool> = graph.nodes.iter().map(keep).collect();
    let placed: Vec<bool> = (0..n)
        .map(|i| kept[i] && (closed == Closed::Show || !graph.nodes[i].state.closed()))
        .collect();
    let folded: Vec<usize> = (0..n)
        .filter(|&i| closed == Closed::Fold && kept[i] && graph.nodes[i].state.closed())
        .collect();
    let counted = |e: &&Edge| e.kind == EdgeKind::Prerequisite;
    let mut waiting = vec![0usize; n];
    for e in graph.edges.iter().filter(counted) {
        if placed[e.from] && placed[e.to] {
            waiting[e.to] += 1;
        }
    }
    let mut column = vec![0usize; n];
    let mut done = vec![false; n];
    let mut ready: Vec<usize> = (0..n).filter(|&i| placed[i] && waiting[i] == 0).collect();
    while let Some(from) = ready.pop() {
        done[from] = true;
        for e in graph.edges.iter().filter(counted) {
            if e.from == from && placed[e.to] {
                column[e.to] = column[e.to].max(column[from] + 1);
                waiting[e.to] -= 1;
                if waiting[e.to] == 0 {
                    ready.push(e.to);
                }
            }
        }
    }
    let cyclic: Vec<usize> = (0..n).filter(|&i| placed[i] && !done[i]).collect();
    let last = (0..n)
        .filter(|&i| done[i])
        .map(|i| column[i] + 1)
        .max()
        .unwrap_or(0);
    for &i in &cyclic {
        column[i] = last;
    }
    let width = (0..n)
        .filter(|&i| placed[i])
        .map(|i| column[i] + 1)
        .max()
        .unwrap_or(0);
    let mut columns = vec![Vec::new(); width];
    for i in (0..n).filter(|&i| placed[i]) {
        columns[column[i]].push(i);
    }

    let in_fold = |i: usize| folded.contains(&i);
    let next = |i: usize| -> Vec<usize> {
        graph
            .edges
            .iter()
            .filter(|e| counted(e) && e.from == i && in_fold(e.to))
            .map(|e| e.to)
            .collect()
    };
    let has_prev = |i: usize| {
        graph
            .edges
            .iter()
            .any(|e| counted(&e) && e.to == i && in_fold(e.from))
    };
    let mut chains = Vec::new();
    for &start in folded.iter().filter(|&&i| !has_prev(i)) {
        let mut stack = vec![vec![start]];
        while let Some(path) = stack.pop() {
            let last = *path.last().expect("a chain has a start");
            let onward: Vec<usize> = next(last).into_iter().filter(|to| !path.contains(to)).collect();
            if onward.is_empty() {
                if path.len() > 1 {
                    chains.push(path);
                }
                continue;
            }
            for to in onward.into_iter().rev() {
                let mut longer = path.clone();
                longer.push(to);
                stack.push(longer);
            }
        }
    }
    Layout {
        columns,
        cyclic,
        folded,
        chains,
    }
}

#[derive(Debug, Clone, Copy, PartialEq)]
pub struct Rect {
    pub x: f32,
    pub y: f32,
    pub w: f32,
    pub h: f32,
}

#[derive(Debug, Clone, Copy, PartialEq)]
pub struct Sizes {
    pub node_width: f32,
    pub node_height: f32,
    pub column_gap: f32,
    pub node_gap: f32,
    pub label: f32,
}

#[derive(Debug, Clone, PartialEq)]
pub struct Geometry {
    pub width: f32,
    pub height: f32,
    pub columns: Vec<f32>,
    pub boxes: Vec<Option<Rect>>,
}

pub fn geometry(graph: &Graph, layout: &Layout, sizes: Sizes) -> Geometry {
    let Sizes {
        node_width: w,
        node_height: h,
        column_gap,
        node_gap: gap,
        label,
    } = sizes;
    let top = gap + label;
    let mut boxes = vec![None; graph.nodes.len()];
    let mut columns = Vec::with_capacity(layout.columns.len());
    for (c, nodes) in layout.columns.iter().enumerate() {
        let x = gap + c as f32 * (w + column_gap);
        columns.push(x);
        for (slot, &node) in nodes.iter().enumerate() {
            boxes[node] = Some(Rect {
                x,
                y: top + slot as f32 * (h + gap),
                w,
                h,
            });
        }
    }
    let n = layout.columns.len();
    let tallest = layout.columns.iter().map(Vec::len).max().unwrap_or(0);
    Geometry {
        width: n as f32 * w + n.saturating_sub(1) as f32 * column_gap + 2.0 * gap,
        height: top + tallest as f32 * h + tallest.saturating_sub(1) as f32 * gap + gap,
        columns,
        boxes,
    }
}

pub fn route(from: Rect, to: Rect) -> [(f32, f32); 4] {
    let (x1, y1) = (from.x + from.w, from.y + from.h / 2.0);
    let (x2, y2) = (to.x, to.y + to.h / 2.0);
    let mid = x1 + (x2 - x1) / 2.0;
    [(x1, y1), (mid, y1), (mid, y2), (x2, y2)]
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::{gh::project::IssueState, programs::IssueKind};

    fn repo(name: &str) -> RepoName {
        RepoName::try_from(name.to_owned()).unwrap()
    }

    fn issue(n: u64) -> IssueRef {
        IssueRef {
            repo: repo("o/agenda"),
            number: n,
        }
    }

    fn item(n: u64, kind: Kind, agenda: &str, blocked_by: &[u64]) -> ProjectItem {
        ProjectItem {
            issue: issue(n),
            title: format!("issue {n}"),
            url: format!("https://github.com/o/agenda/issues/{n}"),
            body: String::new(),
            created_at: "2026-11-07T00:00:00Z".to_owned(),
            updated_at: format!("2026-11-07T0{}:00:00Z", n % 10),
            state: IssueState::Open,
            status: Some(Status::Todo),
            kind: Some(kind),
            agenda: (!agenda.is_empty()).then(|| agenda.to_owned()),
            proposer: Some(Proposer::User),
            parent: None,
            blocked_by: blocked_by.iter().map(|&b| issue(b)).collect(),
            sub_issues: SubIssues {
                total: 0,
                completed: 0,
            },
            pulls: Vec::new(),
        }
    }

    fn entry(n: u64, state: QueueState, notes: &[&str]) -> QueueEntry {
        QueueEntry {
            reference: issue(n),
            agenda: None,
            kind: IssueKind::Proposal,
            status: None,
            blocked_by: Vec::new(),
            state,
            notes: notes.iter().map(|n| (*n).to_owned()).collect(),
            review: None,
        }
    }

    fn all(_: &Node) -> bool {
        true
    }

    fn fixture() -> Vec<ProjectItem> {
        let mut decided = item(6, Kind::Proposal, "D6", &[]);
        decided.status = Some(Status::Done);
        vec![
            item(4, Kind::Proposal, "D4", &[3]),
            item(3, Kind::Proposal, "D3", &[2]),
            item(2, Kind::User, "D2", &[1]),
            item(1, Kind::User, "D1", &[]),
            decided,
            item(7, Kind::Implementation, "", &[]),
            ProjectItem {
                issue: IssueRef {
                    repo: repo("o/code"),
                    number: 1,
                },
                ..item(1, Kind::Proposal, "D9", &[])
            },
        ]
    }

    fn numbers(graph: &Graph, nodes: &[usize]) -> Vec<u64> {
        nodes.iter().map(|&i| graph.nodes[i].issue.number).collect()
    }

    fn columns(graph: &Graph, layout: &Layout) -> Vec<Vec<u64>> {
        layout.columns.iter().map(|c| numbers(graph, c)).collect()
    }

    #[test]
    fn nodes_are_in_queue_order() {
        let items = vec![
            item(5, Kind::Proposal, "", &[]),
            item(4, Kind::Proposal, "D10", &[]),
            item(3, Kind::Proposal, "D2", &[]),
            item(2, Kind::User, "D30", &[]),
            item(1, Kind::Proposal, "", &[]),
        ];
        let graph = build(&items, Council::Unreachable, &repo("o/agenda"), false);
        let order: Vec<u64> = graph.nodes.iter().map(|n| n.issue.number).collect();
        assert_eq!(order, vec![2, 3, 4, 1, 5]);
    }

    #[test]
    fn columns_follow_the_counted_chain_of_open_issues() {
        let graph = build(&fixture(), Council::Unreachable, &repo("o/agenda"), false);
        let layout = layout(&graph, Closed::Fold, &all);
        assert_eq!(columns(&graph, &layout), vec![vec![1, 4], vec![2], vec![3]]);
        assert_eq!(numbers(&graph, &layout.folded), vec![6]);
        assert!(layout.chains.is_empty());
        assert!(layout.cyclic.is_empty());
    }

    #[test]
    fn closed_issues_fold_show_or_hide() {
        let mut items = fixture();
        items[3].status = Some(Status::Done);
        let graph = build(&items, Council::Unreachable, &repo("o/agenda"), false);
        let folded = layout(&graph, Closed::Fold, &all);
        assert_eq!(columns(&graph, &folded), vec![vec![2, 4], vec![3]]);
        assert_eq!(numbers(&graph, &folded.folded), vec![1, 6]);
        let shown = layout(&graph, Closed::Show, &all);
        assert_eq!(
            columns(&graph, &shown),
            vec![vec![1, 4, 6], vec![2], vec![3]]
        );
        assert!(shown.folded.is_empty());
        let hidden = layout(&graph, Closed::Hide, &all);
        assert_eq!(columns(&graph, &hidden), vec![vec![2, 4], vec![3]]);
        assert!(hidden.folded.is_empty());
    }

    #[test]
    fn the_fold_names_the_chains_among_closed_issues() {
        let mut items = vec![
            item(1, Kind::User, "D1", &[]),
            item(2, Kind::User, "D2", &[1]),
            item(3, Kind::Proposal, "D3", &[2]),
            item(4, Kind::Proposal, "D4", &[]),
        ];
        for item in &mut items {
            item.status = Some(Status::Done);
        }
        let graph = build(&items, Council::Unreachable, &repo("o/agenda"), false);
        let layout = layout(&graph, Closed::Fold, &all);
        assert!(layout.columns.is_empty());
        let chains: Vec<Vec<u64>> = layout.chains.iter().map(|c| numbers(&graph, c)).collect();
        assert_eq!(chains, vec![vec![1, 2, 3]]);
    }

    #[test]
    fn the_longest_chain_wins_over_a_shorter_one() {
        let items = vec![
            item(1, Kind::User, "D1", &[]),
            item(2, Kind::User, "D2", &[1]),
            item(3, Kind::Proposal, "D3", &[1, 2]),
        ];
        let graph = build(&items, Council::Unreachable, &repo("o/agenda"), false);
        let layout = layout(&graph, Closed::Fold, &all);
        assert_eq!(columns(&graph, &layout), vec![vec![1], vec![2], vec![3]]);
    }

    #[test]
    fn a_cycle_goes_to_the_last_column() {
        let items = vec![
            item(1, Kind::User, "D1", &[]),
            item(2, Kind::User, "D2", &[1]),
            item(3, Kind::User, "D3", &[4]),
            item(4, Kind::User, "D4", &[3]),
            item(5, Kind::Proposal, "D5", &[3]),
        ];
        let graph = build(&items, Council::Unreachable, &repo("o/agenda"), false);
        let layout = layout(&graph, Closed::Fold, &all);
        assert_eq!(
            columns(&graph, &layout),
            vec![vec![1], vec![2], vec![3, 4, 5]]
        );
        assert_eq!(numbers(&graph, &layout.cyclic), vec![3, 4, 5]);
    }

    #[test]
    fn edges_on_proposal_issues_are_ignored_with_the_notes_naming_them() {
        let note = "Blocked by o/agenda#3 ignored: not a user issue in the Project";
        let queue = vec![
            entry(1, QueueState::Ready, &[]),
            entry(2, QueueState::Blocked, &[]),
            entry(3, QueueState::Held, &[]),
            entry(
                4,
                QueueState::Held,
                &[note, "Blocked by o/agenda#31 ignored: x"],
            ),
        ];
        let graph = build(&fixture(), Council::Queue(&queue), &repo("o/agenda"), false);
        let at = |n: u64| {
            graph
                .nodes
                .iter()
                .position(|x| x.issue.number == n)
                .unwrap()
        };
        let kinds: Vec<(usize, usize, &EdgeKind)> = graph
            .edges
            .iter()
            .map(|e| (e.from, e.to, &e.kind))
            .collect();
        assert!(kinds.contains(&(at(1), at(2), &EdgeKind::Prerequisite)));
        assert!(kinds.contains(&(at(2), at(3), &EdgeKind::Prerequisite)));
        let ignored = EdgeKind::Ignored {
            notes: vec![note.to_owned()],
        };
        assert!(kinds.contains(&(at(3), at(4), &ignored)));
        assert_eq!(graph.edges.len(), 3);
        assert_eq!(graph.open_prerequisites(at(3)), vec![at(2)]);
        assert!(graph.open_prerequisites(at(4)).is_empty());
        let into: Vec<&EdgeKind> = graph.into_node(at(4)).map(|e| &e.kind).collect();
        assert_eq!(into, vec![&ignored]);
    }

    #[test]
    fn states_fall_back_to_the_project_status() {
        let queue = vec![entry(1, QueueState::Ready, &[])];
        let graph = build(&fixture(), Council::Queue(&queue), &repo("o/agenda"), false);
        let state = |n: u64| {
            &graph
                .nodes
                .iter()
                .find(|x| x.issue.number == n)
                .unwrap()
                .state
        };
        assert_eq!(state(1), &NodeState::Queue(QueueState::Ready));
        assert_eq!(
            state(6),
            &NodeState::Project {
                status: Some(Status::Done),
                issue_closed: false,
                why: Fallback::Unlisted
            }
        );
        let graph = build(&fixture(), Council::Unreachable, &repo("o/agenda"), false);
        let decided = graph.nodes.iter().find(|x| x.issue.number == 6).unwrap();
        assert_eq!(
            decided.state,
            NodeState::Project {
                status: Some(Status::Done),
                issue_closed: false,
                why: Fallback::Unreachable
            }
        );
        assert!(decided.state.closed());
        assert_eq!(decided.state.group(), None);
    }

    #[test]
    fn a_closed_issue_with_an_open_status_is_closed_and_no_longer_blocks() {
        let mut items = vec![
            item(1, Kind::User, "D1", &[]),
            item(2, Kind::User, "D2", &[1]),
        ];
        items[0].state = IssueState::Closed;
        let graph = build(&items, Council::Unreachable, &repo("o/agenda"), false);
        let at = |n: u64| graph.nodes.iter().position(|x| x.issue.number == n).unwrap();
        assert!(graph.nodes[at(1)].state.closed());
        assert!(graph.open_prerequisites(at(2)).is_empty());
        let folded = layout(&graph, Closed::Fold, &all);
        assert_eq!(numbers(&graph, &folded.folded), vec![1]);
        let statuses: Vec<(StatusGroup, Vec<u64>)> = status_groups(&graph, &all)
            .into_iter()
            .map(|(s, rows)| (s, numbers(&graph, &rows)))
            .collect();
        assert_eq!(
            statuses,
            vec![
                (StatusGroup::Status(Some(Status::Todo)), vec![2]),
                (StatusGroup::IssueClosed, vec![1]),
            ]
        );
    }

    #[test]
    fn the_fold_follows_every_branch_of_a_fan_out() {
        let mut items = vec![
            item(1, Kind::User, "D1", &[]),
            item(2, Kind::User, "D2", &[1]),
            item(3, Kind::User, "D3", &[1]),
            item(4, Kind::Proposal, "D4", &[3]),
        ];
        for item in &mut items {
            item.status = Some(Status::Done);
        }
        let graph = build(&items, Council::Unreachable, &repo("o/agenda"), false);
        let layout = layout(&graph, Closed::Fold, &all);
        let mut chains: Vec<Vec<u64>> = layout.chains.iter().map(|c| numbers(&graph, c)).collect();
        chains.sort();
        assert_eq!(chains, vec![vec![1, 2], vec![1, 3, 4]]);
    }

    #[test]
    fn user_only_keeps_user_issues_and_what_they_block() {
        let mut items = fixture();
        items.push(item(10, Kind::Proposal, "D10", &[1]));
        let graph = build(&items, Council::Unreachable, &repo("o/agenda"), true);
        let mut kept: Vec<u64> = graph.nodes.iter().map(|n| n.issue.number).collect();
        kept.sort();
        assert_eq!(kept, vec![1, 2, 3, 10]);
        assert_eq!(graph.hidden, 2);
        assert_eq!(graph.edges.len(), 3);
    }

    #[test]
    fn list_groups_follow_the_states_and_closed_rows_the_latest_update() {
        let items: Vec<ProjectItem> = (1..=8)
            .map(|n| item(n, Kind::Proposal, &format!("D{n}"), &[]))
            .collect();
        let queue = vec![
            entry(1, QueueState::Ready, &[]),
            entry(2, QueueState::Held, &[]),
            entry(3, QueueState::Decided, &[]),
            entry(4, QueueState::Deliberating, &[]),
            entry(5, QueueState::Failed, &[]),
            entry(6, QueueState::Superseded, &[]),
            entry(7, QueueState::Decided, &[]),
            entry(8, QueueState::Interrupted, &[]),
        ];
        let graph = build(&items, Council::Queue(&queue), &repo("o/agenda"), false);
        let group = |g| numbers(&graph, &rows(&graph, g, &all));
        assert_eq!(group(Group::Attention), vec![5, 8]);
        assert_eq!(group(Group::Deliberating), vec![4]);
        assert_eq!(group(Group::Ready), vec![1]);
        assert_eq!(group(Group::Waiting), vec![2]);
        assert_eq!(group(Group::Closed), vec![7, 6, 3]);
    }

    #[test]
    fn project_statuses_group_apart_from_the_verdicts() {
        let mut items: Vec<ProjectItem> = (1..=8)
            .map(|n| item(n, Kind::Proposal, &format!("D{n}"), &[]))
            .collect();
        items[1].status = Some(Status::InProgress);
        items[2].status = Some(Status::Done);
        items[3].status = None;
        items[4].status = Some(Status::Other("Parked".to_owned()));
        items[5].status = Some(Status::Done);
        items[6].status = Some(Status::Superseded);
        let queue = vec![entry(1, QueueState::Ready, &[]), entry(8, QueueState::Decided, &[])];
        let graph = build(&items, Council::Queue(&queue), &repo("o/agenda"), false);
        let group = |g| numbers(&graph, &rows(&graph, g, &all));
        assert_eq!(group(Group::Ready), vec![1]);
        assert_eq!(group(Group::Closed), vec![8]);
        let statuses: Vec<(StatusGroup, Vec<u64>)> = status_groups(&graph, &all)
            .into_iter()
            .map(|(s, rows)| (s, numbers(&graph, &rows)))
            .collect();
        assert_eq!(
            statuses,
            vec![
                (StatusGroup::Status(Some(Status::InProgress)), vec![2]),
                (StatusGroup::Status(Some(Status::Other("Parked".to_owned()))), vec![5]),
                (StatusGroup::Status(None), vec![4]),
                (StatusGroup::Status(Some(Status::Done)), vec![6, 3]),
                (StatusGroup::Status(Some(Status::Superseded)), vec![7]),
            ]
        );
        let graph = build(&items, Council::Unreachable, &repo("o/agenda"), false);
        assert!(Group::ALL.iter().all(|&g| rows(&graph, g, &all).is_empty()));
        let todo = status_groups(&graph, &all)
            .into_iter()
            .find(|(s, _)| *s == StatusGroup::Status(Some(Status::Todo)))
            .map(|(_, rows)| numbers(&graph, &rows));
        assert_eq!(todo, Some(vec![1, 8]));
    }

    #[test]
    fn agenda_numbers_are_the_trailing_digits() {
        assert_eq!(agenda_number("D12"), Some(12));
        assert_eq!(agenda_number("议程-7"), Some(7));
        assert_eq!(agenda_number("D"), None);
        assert_eq!(agenda_number(""), None);
        assert_eq!(agenda_number(" D12 \n"), Some(12));
    }

    #[test]
    fn notes_name_an_issue_only_in_full() {
        assert!(names("Blocked by o/agenda#3 ignored", &issue(3)));
        assert!(!names("Blocked by o/agenda#31 ignored", &issue(3)));
        assert!(names("o/agenda#31 and o/agenda#3", &issue(3)));
        assert!(!names("Blocked by foo/agenda#3 ignored", &issue(3)));
        assert!(!names("Blocked by bo/agenda#3 ignored", &issue(3)));
        assert!(names("(o/agenda#3)", &issue(3)));
    }

    const SIZES: Sizes = Sizes {
        node_width: 100.0,
        node_height: 40.0,
        column_gap: 50.0,
        node_gap: 10.0,
        label: 20.0,
    };

    #[test]
    fn geometry_runs_columns_left_to_right_from_the_top() {
        let graph = build(&fixture(), Council::Unreachable, &repo("o/agenda"), false);
        let layout = layout(&graph, Closed::Fold, &all);
        let g = geometry(&graph, &layout, SIZES);
        assert_eq!(g.width, 420.0);
        assert_eq!(g.height, 130.0);
        assert_eq!(g.columns, vec![10.0, 160.0, 310.0]);
        let at = |n: u64| {
            graph
                .nodes
                .iter()
                .position(|x| x.issue.number == n)
                .unwrap()
        };
        assert_eq!(
            g.boxes[at(1)],
            Some(Rect {
                x: 10.0,
                y: 30.0,
                w: 100.0,
                h: 40.0
            })
        );
        assert_eq!(
            g.boxes[at(4)],
            Some(Rect {
                x: 10.0,
                y: 80.0,
                w: 100.0,
                h: 40.0
            })
        );
        assert_eq!(g.boxes[at(2)].map(|b| (b.x, b.y)), Some((160.0, 30.0)));
        assert_eq!(g.boxes[at(6)], None);
    }

    #[test]
    fn edges_route_out_across_and_in() {
        let from = Rect {
            x: 10.0,
            y: 30.0,
            w: 100.0,
            h: 40.0,
        };
        let to = Rect {
            x: 160.0,
            y: 80.0,
            w: 100.0,
            h: 40.0,
        };
        assert_eq!(
            route(from, to),
            [(110.0, 50.0), (135.0, 50.0), (135.0, 100.0), (160.0, 100.0)]
        );
    }
}
