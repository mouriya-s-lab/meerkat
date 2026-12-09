
use serde::{Deserialize, Serialize};

use super::{GitHub, IssueRef};
use crate::{
    config::{Fields, ProjectRef, RepoName},
    failure::Failure,
};

#[derive(Debug, Clone, PartialEq)]
pub struct ProjectItem {
    pub issue: IssueRef,
    pub title: String,
    pub url: String,
    pub body: String,
    pub created_at: String,
    pub updated_at: String,
    pub state: IssueState,
    pub status: Option<Status>,
    pub kind: Option<Kind>,
    pub agenda: Option<String>,
    pub proposer: Option<Proposer>,
    pub parent: Option<IssueRef>,
    pub blocked_by: Vec<IssueRef>,
    pub sub_issues: SubIssues,
    pub pulls: Vec<PullRef>,
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct PullRef {
    pub repo: RepoName,
    pub number: u64,
    pub url: String,
    pub state: PullState,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Deserialize)]
#[serde(rename_all = "SCREAMING_SNAKE_CASE")]
pub enum PullState {
    Open,
    Closed,
    Merged,
}

impl ProjectItem {
    pub fn text(&self) -> crate::detail::IssueText<'_> {
        crate::detail::IssueText {
            url: &self.url,
            body: &self.body,
            created_at: &self.created_at,
        }
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum IssueState {
    Open,
    Closed,
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub enum Status {
    Todo,
    InProgress,
    Done,
    Superseded,
    Other(String),
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub enum Kind {
    Human,
    Agenda,
    Implementation,
    Other(String),
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub enum Proposer {
    Human,
    Guardians,
    Coordination,
    Other(String),
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Default, Deserialize)]
pub struct SubIssues {
    pub total: u32,
    pub completed: u32,
}

const QUERY: &str = r#"
query($owner: String!, $number: Int!, $after: String) {
  repositoryOwner(login: $owner) {
    ... on ProjectV2Owner {
      projectV2(number: $number) {
        items(first: 100, after: $after) {
          pageInfo { hasNextPage endCursor }
          nodes {
            fieldValues(first: 50) {
              nodes {
                ... on ProjectV2ItemFieldSingleSelectValue {
                  name
                  field { ... on ProjectV2FieldCommon { name } }
                }
                ... on ProjectV2ItemFieldTextValue {
                  text
                  field { ... on ProjectV2FieldCommon { name } }
                }
              }
            }
            content {
              __typename
              ... on Issue {
                number
                title
                url
                body
                createdAt
                updatedAt
                state
                repository { nameWithOwner }
                parent { number repository { nameWithOwner } }
                blockedBy(first: 100) { nodes { number repository { nameWithOwner } } }
                subIssuesSummary { total completed }
                closedByPullRequestsReferences(first: 10, includeClosedPrs: true) {
                  nodes { number url state repository { nameWithOwner } }
                }
              }
            }
          }
        }
      }
    }
  }
}
"#;

#[derive(Serialize)]
struct Variables<'a> {
    owner: &'a str,
    number: u32,
    after: Option<String>,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct Data {
    repository_owner: Option<Owner>,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct Owner {
    #[serde(rename = "projectV2")]
    project: Option<ProjectNode>,
}

#[derive(Deserialize)]
struct ProjectNode {
    items: Connection<ItemNode>,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase", bound(deserialize = "T: Deserialize<'de>"))]
struct Connection<T> {
    page_info: PageInfo,
    #[serde(default, deserialize_with = "super::null_default")]
    nodes: Vec<Option<T>>,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct PageInfo {
    has_next_page: bool,
    end_cursor: Option<String>,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct ItemNode {
    #[serde(default, deserialize_with = "super::null_default")]
    field_values: Nodes<FieldValueNode>,
    content: Option<Content>,
}

#[derive(Deserialize)]
#[serde(bound(deserialize = "T: Deserialize<'de>"))]
struct Nodes<T> {
    #[serde(default, deserialize_with = "super::null_default")]
    nodes: Vec<Option<T>>,
}

impl<T> Default for Nodes<T> {
    fn default() -> Self {
        Self { nodes: Vec::new() }
    }
}

#[derive(Deserialize)]
struct FieldValueNode {
    name: Option<String>,
    text: Option<String>,
    field: Option<FieldNode>,
}

#[derive(Deserialize)]
struct FieldNode {
    name: Option<String>,
}

#[derive(Deserialize)]
#[serde(tag = "__typename")]
enum Content {
    Issue(Box<IssueNode>),
    #[serde(other)]
    Other,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct IssueNode {
    number: u64,
    title: String,
    url: String,
    #[serde(default, deserialize_with = "super::null_default")]
    body: String,
    created_at: String,
    updated_at: String,
    state: String,
    repository: RepositoryNode,
    parent: Option<IssueRefNode>,
    #[serde(default, deserialize_with = "super::null_default")]
    blocked_by: Nodes<IssueRefNode>,
    #[serde(default, deserialize_with = "super::null_default")]
    sub_issues_summary: SubIssues,
    #[serde(default, deserialize_with = "super::null_default")]
    closed_by_pull_requests_references: Nodes<PullNode>,
}

#[derive(Deserialize)]
struct PullNode {
    number: u64,
    url: String,
    state: PullState,
    repository: RepositoryNode,
}

impl From<PullNode> for PullRef {
    fn from(node: PullNode) -> Self {
        PullRef {
            repo: node.repository.name_with_owner,
            number: node.number,
            url: node.url,
            state: node.state,
        }
    }
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct RepositoryNode {
    name_with_owner: RepoName,
}

#[derive(Deserialize)]
struct IssueRefNode {
    number: u64,
    repository: RepositoryNode,
}

impl From<IssueRefNode> for IssueRef {
    fn from(node: IssueRefNode) -> Self {
        IssueRef {
            repo: node.repository.name_with_owner,
            number: node.number,
        }
    }
}

pub async fn items(
    github: &GitHub,
    project: &ProjectRef,
    fields: &Fields,
) -> Result<Vec<ProjectItem>, Failure> {
    let mut items = Vec::new();
    let mut after = None;
    loop {
        let data: Data = github
            .graphql(
                QUERY,
                &Variables {
                    owner: project.owner.as_str(),
                    number: project.number.get(),
                    after,
                },
            )
            .await?;
        let connection = data
            .repository_owner
            .and_then(|owner| owner.project)
            .ok_or_else(|| Failure::ProjectNotFound {
                owner: project.owner.to_string(),
                number: project.number.get().into(),
            })?
            .items;
        items.extend(
            connection
                .nodes
                .into_iter()
                .flatten()
                .filter_map(|node| item(node, fields)),
        );
        match (
            connection.page_info.has_next_page,
            connection.page_info.end_cursor,
        ) {
            (true, Some(cursor)) => after = Some(cursor),
            _ => return Ok(items),
        }
    }
}

fn item(node: ItemNode, fields: &Fields) -> Option<ProjectItem> {
    let Some(Content::Issue(issue)) = node.content else {
        return None;
    };
    let issue = *issue;
    let mut item = ProjectItem {
        issue: IssueRef {
            repo: issue.repository.name_with_owner,
            number: issue.number,
        },
        title: issue.title,
        url: issue.url,
        body: issue.body,
        created_at: issue.created_at,
        updated_at: issue.updated_at,
        state: if issue.state == "OPEN" {
            IssueState::Open
        } else {
            IssueState::Closed
        },
        status: None,
        kind: None,
        agenda: None,
        proposer: None,
        parent: issue.parent.map(IssueRef::from),
        blocked_by: issue
            .blocked_by
            .nodes
            .into_iter()
            .flatten()
            .map(IssueRef::from)
            .collect(),
        sub_issues: issue.sub_issues_summary,
        pulls: issue
            .closed_by_pull_requests_references
            .nodes
            .into_iter()
            .flatten()
            .map(PullRef::from)
            .collect(),
    };
    for value in node.field_values.nodes.into_iter().flatten() {
        let Some(field) = value.field.and_then(|field| field.name) else {
            continue;
        };
        if field == fields.status.name.as_str() {
            item.status = value.name.map(|name| status(&name, fields));
        } else if field == fields.kind.name.as_str() {
            item.kind = value.name.map(|name| kind(&name, fields));
        } else if field == fields.proposer.name.as_str() {
            item.proposer = value.name.map(|name| proposer(&name, fields));
        } else if field == fields.agenda.name.as_str() {
            item.agenda = value.text;
        }
    }
    Some(item)
}

fn status(name: &str, fields: &Fields) -> Status {
    let options = &fields.status.options;
    match name {
        n if n == options.todo.as_str() => Status::Todo,
        n if n == options.in_progress.as_str() => Status::InProgress,
        n if n == options.done.as_str() => Status::Done,
        n if n == options.superseded.as_str() => Status::Superseded,
        n => Status::Other(n.to_owned()),
    }
}

fn kind(name: &str, fields: &Fields) -> Kind {
    let options = &fields.kind.options;
    match name {
        n if n == options.human.as_str() => Kind::Human,
        n if n == options.agenda.as_str() => Kind::Agenda,
        n if n == options.implementation.as_str() => Kind::Implementation,
        n => Kind::Other(n.to_owned()),
    }
}

fn proposer(name: &str, fields: &Fields) -> Proposer {
    let options = &fields.proposer.options;
    match name {
        n if n == options.human.as_str() => Proposer::Human,
        n if n == options.guardians.as_str() => Proposer::Guardians,
        n if n == options.coordination.as_str() => Proposer::Coordination,
        n => Proposer::Other(n.to_owned()),
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn explicit_nulls_read_as_empty() {
        let node: ItemNode = serde_json::from_value(serde_json::json!({
            "fieldValues": null,
            "content": {
                "__typename": "Issue",
                "number": 3,
                "title": "t",
                "url": "https://github.com/o/r/issues/3",
                "body": null,
                "createdAt": "2026-11-07T00:00:00Z",
                "updatedAt": "2026-11-07T00:00:00Z",
                "state": "OPEN",
                "repository": { "nameWithOwner": "o/r" },
                "parent": null,
                "blockedBy": { "nodes": null },
                "subIssuesSummary": null,
                "closedByPullRequestsReferences": null
            }
        }))
        .unwrap();
        let fields: crate::config::schema::Project = serde_yaml_ng::from_str(include_str!(
            "../../../../../../config.example/shared/project.yaml"
        ))
        .unwrap();
        let item = item(node, &fields.fields).unwrap();
        assert_eq!(item.body, "");
        assert!(item.blocked_by.is_empty());
        assert_eq!(item.sub_issues, SubIssues::default());
        assert!(item.pulls.is_empty());
        let comment: super::super::comments::Comment = serde_json::from_value(serde_json::json!({
            "id": 1, "body": null, "html_url": "u", "created_at": "2026-11-07T00:00:00Z"
        }))
        .unwrap();
        assert_eq!(comment.body, "");
    }
}

#[cfg(test)]
pub(crate) fn recorded_items(body: &[u8], fields: &Fields) -> Vec<ProjectItem> {
    #[derive(Deserialize)]
    struct Response { data: Data }
    serde_json::from_slice::<Response>(body).unwrap().data.repository_owner.unwrap().project.unwrap()
        .items.nodes.into_iter().flatten().filter_map(|node| item(node, fields)).collect()
}
