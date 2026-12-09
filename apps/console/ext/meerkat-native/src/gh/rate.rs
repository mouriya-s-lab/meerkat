
use serde::Deserialize;

use super::GitHub;

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub struct RateLimit {
    pub rest: Bucket,
    pub graphql: Bucket,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Deserialize)]
pub struct Bucket {
    pub limit: u64,
    pub remaining: u64,
    pub reset: u64,
}

impl Bucket {
    pub fn below(&self, percent: u8) -> bool {
        u128::from(self.remaining) * 100 < u128::from(self.limit) * u128::from(percent)
    }

    pub fn left_percent(&self) -> u8 {
        if self.limit == 0 {
            return 0;
        }
        (u128::from(self.remaining.min(self.limit)) * 100 / u128::from(self.limit)) as u8
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Api {
    Rest,
    GraphQl,
}

impl RateLimit {
    pub fn buckets(&self) -> [(Api, Bucket); 2] {
        [(Api::Rest, self.rest), (Api::GraphQl, self.graphql)]
    }
}

pub async fn rate_limit(github: &GitHub) -> Result<RateLimit, crate::failure::Failure> {
    #[derive(Deserialize)]
    struct Answer {
        resources: Resources,
    }
    #[derive(Deserialize)]
    struct Resources {
        core: Bucket,
        graphql: Bucket,
    }
    let answer: Answer = github.get("/rate_limit").await?;
    Ok(RateLimit {
        rest: answer.resources.core,
        graphql: answer.resources.graphql,
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn huge_limits_do_not_overflow() {
        let bucket = Bucket { limit: u64::MAX, remaining: u64::MAX / 2, reset: 0 };
        assert!(!bucket.below(10));
        assert_eq!(bucket.left_percent(), 49);
        let low = Bucket { limit: u64::MAX, remaining: 1, reset: 0 };
        assert!(low.below(10));
        assert_eq!(Bucket { limit: 0, remaining: 0, reset: 0 }.left_percent(), 0);
        assert!(!Bucket { limit: 0, remaining: 0, reset: 0 }.below(10));
    }
}
