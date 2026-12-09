
use serde::Deserialize;

use super::{GitHub, IssueRef};

#[derive(Debug, Clone, PartialEq, Eq, Deserialize)]
pub struct Comment {
    pub id: u64,
    #[serde(default, deserialize_with = "super::null_default")]
    pub body: String,
    pub html_url: String,
    pub created_at: String,
}

const PAGE: usize = 100;

pub async fn comments(github: &GitHub, issue: &IssueRef) -> Result<Vec<Comment>, crate::failure::Failure> {
    let mut all = Vec::new();
    for page in 1.. {
        let batch: Vec<Comment> = github
            .get(&format!(
                "/repos/{}/issues/{}/comments?per_page={PAGE}&page={page}",
                issue.repo, issue.number
            ))
            .await?;
        let last = batch.len() < PAGE;
        all.extend(batch);
        if last {
            break;
        }
    }
    Ok(all)
}
