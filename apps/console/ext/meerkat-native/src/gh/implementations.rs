
use futures_util::{StreamExt, stream};

use super::{
    GitHub,
    comments::{Comment, comments},
    project::{IssueState, Kind, ProjectItem, Status},
};
use super::IssueRef;
use crate::failure::Failure;

#[derive(Debug, Clone, PartialEq)]
pub struct Implementation {
    pub item: ProjectItem,
    pub comments: Vec<Comment>,
}

const CONCURRENT_READS: usize = 4;

pub fn finished(item: &ProjectItem) -> bool {
    item.state == IssueState::Closed
        || matches!(item.status, Some(Status::Done | Status::Superseded))
}

pub fn unfinished(items: &[ProjectItem]) -> Vec<ProjectItem> {
    items
        .iter()
        .filter(|item| item.kind == Some(Kind::Implementation) && !finished(item))
        .cloned()
        .collect()
}

#[derive(Debug, Clone, PartialEq, Default)]
pub struct Loaded {
    pub implementations: Vec<Implementation>,
    pub failed: Vec<(IssueRef, Failure)>,
}

pub async fn load(github: &GitHub, items: Vec<ProjectItem>) -> Result<Loaded, Failure> {
    let read: Vec<(ProjectItem, Result<Vec<Comment>, Failure>)> = stream::iter(items)
        .map(|item| async move {
            let comments = comments(github, &item.issue).await;
            (item, comments)
        })
        .buffered(CONCURRENT_READS)
        .collect()
        .await;
    gather(read)
}

fn gather(read: Vec<(ProjectItem, Result<Vec<Comment>, Failure>)>) -> Result<Loaded, Failure> {
    let total = read.len();
    let mut loaded = Loaded::default();
    for (item, comments) in read {
        match comments {
            Ok(comments) => loaded.implementations.push(Implementation { item, comments }),
            Err(failure) => loaded.failed.push((item.issue, failure)),
        }
    }
    match loaded.failed.first() {
        Some((_, failure)) if loaded.failed.len() == total => Err(failure.clone()),
        _ => Ok(loaded),
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::gh::project::{IssueState, SubIssues};

    fn item(number: u64) -> ProjectItem {
        ProjectItem {
            issue: IssueRef::try_from(format!("o/code#{number}")).unwrap(),
            title: format!("issue {number}"),
            url: String::new(),
            body: String::new(),
            created_at: String::new(),
            updated_at: String::new(),
            state: IssueState::Open,
            status: None,
            kind: Some(Kind::Implementation),
            agenda: None,
            proposer: None,
            parent: None,
            blocked_by: Vec::new(),
            sub_issues: SubIssues::default(),
            pulls: Vec::new(),
        }
    }

    #[test]
    fn one_unreadable_issue_keeps_the_others() {
        let loaded = gather(vec![
            (item(1), Ok(Vec::new())),
            (item(2), Err(Failure::Said("HTTP 502".to_owned()))),
        ])
        .unwrap();
        assert_eq!(loaded.implementations.len(), 1);
        assert_eq!(loaded.failed.len(), 1);
        assert_eq!(loaded.failed[0].0.number, 2);
    }

    #[test]
    fn every_issue_unreadable_is_a_failure() {
        assert_eq!(
            gather(vec![(item(1), Err(Failure::Said("down".to_owned())))]),
            Err(Failure::Said("down".to_owned()))
        );
        assert_eq!(gather(Vec::new()), Ok(Loaded::default()));
    }
}
