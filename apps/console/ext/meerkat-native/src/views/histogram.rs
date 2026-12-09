use crate::{
    programs::{Program, Session, SessionState},
    time,
};
use serde::Serialize;
use ts_rs::TS;

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct Histogram {
    pub all: Vec<u32>,
    pub failed: Vec<u32>,
    pub most: u32,
    pub ticks: Vec<HistogramTick>,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(tag = "kind", rename_all = "camelCase")]
pub enum HistogramTick {
    Hour { index: usize, at: f64 },
    Now { index: usize },
}

pub fn histogram(sessions: &[(Program, &Session)], now: f64, hours: usize) -> Histogram {
    let counts = |failed: bool| {
        time::hourly(
            sessions
                .iter()
                .filter(|(_, s)| !failed || s.state == SessionState::Failed)
                .filter_map(|(_, s)| time::parse_ms(&s.started_at)),
            now,
            hours,
        )
    };
    let all = counts(false);
    let failed = counts(true);
    let most = all.iter().copied().max().unwrap_or(0).max(1);
    let n = hours.min(5);
    let ticks = (0..n)
        .map(|k| {
            if k + 1 == n {
                HistogramTick::Now { index: hours - 1 }
            } else {
                let index = k * (hours - 1) / (n - 1);
                HistogramTick::Hour {
                    index,
                    at: now - (hours - 1 - index) as f64 * 3_600_000.0,
                }
            }
        })
        .collect();
    Histogram {
        all,
        failed,
        most,
        ticks,
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn only_distinct_hours_are_labeled_and_the_last_is_now() {
        assert_eq!(
            histogram(&[], 0., 1).ticks,
            [HistogramTick::Now { index: 0 }]
        );
        let ticks = histogram(&[], 0., 24).ticks;
        let indexes: Vec<_> = ticks
            .iter()
            .map(|t| match t {
                HistogramTick::Hour { index, .. } | HistogramTick::Now { index } => *index,
            })
            .collect();
        assert_eq!(indexes, [0, 5, 11, 17, 23]);
        assert_eq!(ticks.last(), Some(&HistogramTick::Now { index: 23 }));
    }

    #[test]
    fn bins_exclude_the_old_edge_and_future_starts() {
        let sessions: Vec<_> = [
            "2026-11-06T13:00:00Z",
            "2026-11-06T13:00:00.001Z",
            "2026-11-07T13:00:00Z",
            "2026-11-07T13:00:00.001Z",
        ]
        .map(|start| Session {
            id: String::new(),
            kind: String::new(),
            label: String::new(),
            model: String::new(),
            started_at: start.into(),
            ended_at: None,
            state: SessionState::Failed,
            error: None,
            reference: None,
            parent: None,
            usage: None,
        })
        .into();
        let rows: Vec<_> = sessions.iter().map(|s| (Program::Council, s)).collect();
        let h = histogram(&rows, time::parse_ms("2026-11-07T13:00:00Z").unwrap(), 24);
        assert_eq!((h.all[0], h.all[23], h.all.iter().sum::<u32>()), (1, 1, 2));
        assert_eq!(h.failed, h.all);
    }
}
