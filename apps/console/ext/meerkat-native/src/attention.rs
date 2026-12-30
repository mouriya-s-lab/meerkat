
use crate::{
    auth::view::AuthProblem,
    config::Attention,
    detail::OpenEscalation,
    failure::Failure,
    gh::{
        IssueRef,
        rate::{Api, Bucket, RateLimit},
    },
    programs::{Prewarm, PrewarmState, Program, QueueEntry, QueueState, Session, SessionState},
    time,
};

#[derive(Debug, Clone, PartialEq)]
pub enum Concern {
    PrewarmFailed(Prewarm),
    RewarmFailed(Prewarm),
    PrewarmStale(Prewarm),
    SummaryFallback(Prewarm),
    Auth(AuthProblem),
    SessionFailed {
        program: Program,
        session: Session,
    },
    AgendaFailed(QueueEntry),
    EscalationOpen(OpenEscalation),
    Unreachable {
        program: Program,
        error: Failure,
        last_success: Option<f64>,
    },
    RateLow {
        api: Api,
        bucket: Bucket,
    },
}

#[derive(Debug, Clone, Copy)]
pub struct ProgramView<'a> {
    pub program: Program,
    pub unreachable: Option<(&'a Failure, Option<f64>)>,
    pub sessions: Option<&'a [Session]>,
}

#[derive(Debug, Clone, Copy)]
pub struct Inputs<'a> {
    pub prewarms: Option<&'a [Prewarm]>,
    pub auth: &'a [AuthProblem],
    pub queue: Option<&'a [QueueEntry]>,
    pub escalations: Option<&'a [OpenEscalation]>,
    pub rate: Option<&'a RateLimit>,
    pub council: ProgramView<'a>,
    pub qa: ProgramView<'a>,
    pub now_ms: f64,
}

pub fn concerns(inputs: Inputs<'_>, settings: &Attention) -> Vec<Concern> {
    let mut concerns = Vec::new();
    let prewarms = inputs.prewarms.unwrap_or_default();
    concerns.extend(
        prewarms
            .iter()
            .filter(|prewarm| prewarm.state == PrewarmState::Failed)
            .cloned()
            .map(Concern::PrewarmFailed),
    );
    concerns.extend(
        prewarms
            .iter()
            .filter(|prewarm| prewarm.state == PrewarmState::Ready && prewarm.rewarm_failed().is_some())
            .cloned()
            .map(Concern::RewarmFailed),
    );
    concerns.extend(
        prewarms
            .iter()
            .filter(|prewarm| prewarm.needs_rewarm() && prewarm.state == PrewarmState::Ready)
            .cloned()
            .map(Concern::PrewarmStale),
    );
    concerns.extend(
        prewarms
            .iter()
            .filter(|prewarm| prewarm.summary_fallback && prewarm.state != PrewarmState::Failed)
            .cloned()
            .map(Concern::SummaryFallback),
    );
    concerns.extend(inputs.auth.iter().cloned().map(Concern::Auth));
    let window_ms = f64::from(settings.session_failure_hours.get()) * 3_600_000.0;
    for view in [inputs.council, inputs.qa] {
        concerns.extend(
            view.sessions
                .unwrap_or_default()
                .iter()
                .filter(|session| {
                    let at = session.ended_at.as_deref().unwrap_or(&session.started_at);
                    session.state == SessionState::Failed
                        && time::parse_ms(at).is_some_and(|at| inputs.now_ms - at <= window_ms)
                })
                .map(|session| Concern::SessionFailed {
                    program: view.program,
                    session: session.clone(),
                }),
        );
    }
    concerns.extend(
        inputs
            .queue
            .unwrap_or_default()
            .iter()
            .filter(|entry| entry.state == QueueState::Failed)
            .cloned()
            .map(Concern::AgendaFailed),
    );
    concerns.extend(
        inputs
            .escalations
            .unwrap_or_default()
            .iter()
            .cloned()
            .map(Concern::EscalationOpen),
    );
    for view in [inputs.council, inputs.qa] {
        if let Some((error, last_success)) = view.unreachable {
            concerns.push(Concern::Unreachable {
                program: view.program,
                error: error.clone(),
                last_success,
            });
        }
    }
    if let Some(rate) = inputs.rate {
        concerns.extend(
            rate.buckets()
                .into_iter()
                .filter(|(_, bucket)| bucket.below(settings.rate_limit_percent.get()))
                .map(|(api, bucket)| Concern::RateLow { api, bucket }),
        );
    }
    concerns
}

impl Concern {
    pub fn failure(&self) -> bool {
        match self {
            Concern::PrewarmFailed(_)
            | Concern::RewarmFailed(_)
            | Concern::SessionFailed { .. }
            | Concern::AgendaFailed(_)
            | Concern::Auth(_)
            | Concern::Unreachable { .. } => true,
            Concern::PrewarmStale(_)
            | Concern::SummaryFallback(_)
            | Concern::EscalationOpen(_)
            | Concern::RateLow { .. } => false,
        }
    }

    pub fn at_ms(&self) -> Option<f64> {
        match self {
            Concern::PrewarmFailed(prewarm) | Concern::RewarmFailed(prewarm) => prewarm
                .last_warm
                .as_ref()
                .and_then(|last| time::parse_ms(&last.at))
                .or_else(|| prewarm.warmed_at.as_deref().and_then(time::parse_ms)),
            Concern::PrewarmStale(prewarm) | Concern::SummaryFallback(prewarm) => {
                prewarm.warmed_at.as_deref().and_then(time::parse_ms)
            }
            Concern::SessionFailed { session, .. } => {
                time::parse_ms(session.ended_at.as_deref().unwrap_or(&session.started_at))
            }
            Concern::EscalationOpen(escalation) => time::parse_ms(&escalation.created_at),
            Concern::AgendaFailed(_)
            | Concern::Auth(_)
            | Concern::Unreachable { .. }
            | Concern::RateLow { .. } => None,
        }
    }
}

#[derive(Debug, Clone, PartialEq)]
pub enum Need {
    One(Concern),
    Sessions(SessionGroup),
}

#[derive(Debug, Clone, PartialEq)]
pub struct SessionGroup {
    pub program: Program,
    pub kind: String,
    pub sessions: Vec<Session>,
    pub causes: Vec<Cause>,
}

#[derive(Debug, Clone, PartialEq)]
pub struct Cause {
    pub line: String,
    pub count: usize,
    pub issues: Vec<(IssueRef, usize)>,
    pub last_ms: Option<f64>,
}

impl SessionGroup {
    pub fn last_ms(&self) -> Option<f64> {
        self.sessions.first().and_then(session_ms)
    }

    pub fn issues(&self) -> Vec<(IssueRef, usize)> {
        tally(self.sessions.iter().filter_map(|s| s.reference.clone()))
    }

    pub fn models(&self) -> Vec<&str> {
        let mut models: Vec<&str> = Vec::new();
        for session in &self.sessions {
            if !models.contains(&session.model.as_str()) {
                models.push(&session.model);
            }
        }
        models
    }
}

impl Need {
    fn rank(&self) -> u8 {
        match self {
            Need::One(Concern::AgendaFailed(_)) => 0,
            Need::One(Concern::Unreachable { .. } | Concern::Auth(_)) => 1,
            Need::One(Concern::PrewarmFailed(_) | Concern::RewarmFailed(_)) => 2,
            Need::Sessions(_) | Need::One(Concern::SessionFailed { .. }) => 3,
            Need::One(Concern::EscalationOpen(_)) => 4,
            Need::One(Concern::PrewarmStale(_) | Concern::SummaryFallback(_)) => 5,
            Need::One(Concern::RateLow { .. }) => 6,
        }
    }

    pub fn failure(&self) -> bool {
        match self {
            Need::One(concern) => concern.failure(),
            Need::Sessions(_) => true,
        }
    }

    pub fn at_ms(&self) -> Option<f64> {
        match self {
            Need::One(concern) => concern.at_ms(),
            Need::Sessions(group) => group.last_ms(),
        }
    }
}

fn session_ms(session: &Session) -> Option<f64> {
    time::parse_ms(session.ended_at.as_deref().unwrap_or(&session.started_at))
}

fn tally<T: PartialEq>(values: impl Iterator<Item = T>) -> Vec<(T, usize)> {
    let mut counts: Vec<(T, usize)> = Vec::new();
    for value in values {
        match counts.iter_mut().find(|(v, _)| *v == value) {
            Some((_, n)) => *n += 1,
            None => counts.push((value, 1)),
        }
    }
    counts.sort_by_key(|c| std::cmp::Reverse(c.1));
    counts
}

pub fn needs(concerns: Vec<Concern>) -> Vec<Need> {
    let mut needs: Vec<Need> = Vec::new();
    let mut groups: Vec<SessionGroup> = Vec::new();
    for concern in concerns {
        match concern {
            Concern::SessionFailed { program, session } => {
                match groups
                    .iter_mut()
                    .find(|g| g.program == program && g.kind == session.kind)
                {
                    Some(group) => group.sessions.push(session),
                    None => groups.push(SessionGroup {
                        program,
                        kind: session.kind.clone(),
                        sessions: vec![session],
                        causes: Vec::new(),
                    }),
                }
            }
            other => needs.push(Need::One(other)),
        }
    }
    for mut group in groups {
        group
            .sessions
            .sort_by(|a, b| newest_first(session_ms(a), session_ms(b)));
        let lines = tally(group.sessions.iter().map(|s| error_line(s).to_owned()));
        group.causes = lines
            .into_iter()
            .map(|(line, count)| {
                let members = || group.sessions.iter().filter(|s| error_line(s) == line);
                Cause {
                    issues: tally(members().filter_map(|s| s.reference.clone())),
                    last_ms: members().find_map(session_ms),
                    line,
                    count,
                }
            })
            .collect();
        needs.push(Need::Sessions(group));
    }
    needs.sort_by(|a, b| {
        a.rank().cmp(&b.rank()).then_with(|| match a.rank() {
            3 => newest_first(a.at_ms(), b.at_ms()),
            _ => std::cmp::Ordering::Equal,
        })
    });
    needs
}

fn newest_first(a: Option<f64>, b: Option<f64>) -> std::cmp::Ordering {
    match (a, b) {
        (Some(a), Some(b)) => b.total_cmp(&a),
        (Some(_), None) => std::cmp::Ordering::Less,
        (None, Some(_)) => std::cmp::Ordering::Greater,
        (None, None) => std::cmp::Ordering::Equal,
    }
}

pub fn error_line(session: &Session) -> &str {
    first_line(session.error.as_deref().unwrap_or_default())
}

pub fn first_line(text: &str) -> &str {
    text.lines()
        .map(str::trim)
        .find(|line| !line.is_empty())
        .unwrap_or_default()
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::{
        auth::AuthRuntime,
        config::RepoName,
        programs::{Freshness, IssueKind, LastWarm, WarmOutcome},
        views::shell::ProgramId,
    };

    fn issue(n: u64) -> IssueRef {
        IssueRef {
            repo: RepoName::try_from("o/agenda".to_owned()).unwrap(),
            number: n,
        }
    }

    fn failed(id: &str, kind: &str, minute: u32, error: &str, about: u64) -> Session {
        Session {
            id: id.to_owned(),
            kind: kind.to_owned(),
            label: format!("{kind} {id}"),
            model: "m".to_owned(),
            started_at: format!("2026-11-07T10:{minute:02}:00Z"),
            ended_at: Some(format!("2026-11-07T10:{minute:02}:30Z")),
            state: SessionState::Failed,
            error: Some(format!("{error}\nmore")),
            reference: Some(issue(about)),
            parent: None,
            usage: None,
        }
    }

    fn session(program: Program, session: Session) -> Concern {
        Concern::SessionFailed { program, session }
    }

    #[test]
    fn failed_sessions_group_by_program_and_kind_with_their_causes() {
        let needs = needs(vec![
            session(Program::Qa, failed("a", "lookup", 1, "timeout", 30)),
            session(Program::Qa, failed("b", "lookup", 5, "timeout", 38)),
            session(Program::Qa, failed("c", "lookup", 3, "aborted", 30)),
            session(Program::Council, failed("d", "vote", 4, "ECONNRESET", 45)),
            session(Program::Qa, failed("e", "lookup", 2, "timeout", 30)),
        ]);
        assert_eq!(needs.len(), 2);
        let Need::Sessions(vote) = &needs[1] else {
            panic!("{needs:?}")
        };
        assert_eq!(
            (vote.program, vote.kind.as_str()),
            (Program::Council, "vote")
        );
        let Need::Sessions(lookup) = &needs[0] else {
            panic!("{needs:?}")
        };
        assert_eq!(lookup.kind, "lookup");
        let ids: Vec<&str> = lookup.sessions.iter().map(|s| s.id.as_str()).collect();
        assert_eq!(ids, vec!["b", "c", "e", "a"]);
        assert_eq!(lookup.issues(), vec![(issue(30), 3), (issue(38), 1)]);
        let causes: Vec<(&str, usize)> = lookup
            .causes
            .iter()
            .map(|c| (c.line.as_str(), c.count))
            .collect();
        assert_eq!(causes, vec![("timeout", 3), ("aborted", 1)]);
        assert_eq!(lookup.causes[0].issues, vec![(issue(30), 2), (issue(38), 1)]);
        assert_eq!(lookup.models(), vec!["m"]);
    }

    #[test]
    fn needs_follow_the_consequence_order() {
        let entry = QueueEntry {
            reference: issue(41),
            agenda: Some("D41".to_owned()),
            kind: IssueKind::Proposal,
            status: None,
            blocked_by: Vec::new(),
            state: QueueState::Failed,
            notes: Vec::new(),
            review: None,
        };
        let needs = needs(vec![
            Concern::RateLow {
                api: Api::Rest,
                bucket: Bucket {
                    limit: 5000,
                    remaining: 10,
                    reset: 0,
                },
            },
            session(Program::Council, failed("d", "vote", 4, "x", 45)),
            Concern::Unreachable {
                program: Program::Qa,
                error: Failure::Said("refused".to_owned()),
                last_success: None,
            },
            Concern::AgendaFailed(entry),
            Concern::SummaryFallback(prewarm(PrewarmState::Ready, false, None)),
            Concern::Auth(AuthProblem::SignedOut {
                runtime: AuthRuntime::Agy,
                provider: "google".to_owned(),
                name: "Antigravity".to_owned(),
                programs: vec![ProgramId::Council],
            }),
        ]);
        let ranks: Vec<u8> = needs.iter().map(Need::rank).collect();
        assert_eq!(ranks, vec![0, 1, 1, 3, 5, 6]);
        assert!(needs[0].failure());
        assert!(needs[2].failure());
        assert!(!needs[4].failure());
        assert!(!needs[5].failure());
    }

    #[test]
    fn a_summary_fallback_needs_a_rewarm_unless_the_prewarm_already_failed() {
        let fallback = |state| Prewarm { summary_fallback: true, ..prewarm(state, false, None) };
        assert!(matches!(
            prewarm_concerns(&[fallback(PrewarmState::Ready)]).as_slice(),
            [Concern::SummaryFallback(_)]
        ));
        assert!(matches!(
            prewarm_concerns(&[fallback(PrewarmState::Failed)]).as_slice(),
            [Concern::PrewarmFailed(_)]
        ));
        assert!(prewarm_concerns(&[prewarm(PrewarmState::Ready, false, None)]).is_empty());
    }

    fn prewarm(state: PrewarmState, stale: bool, last_warm: Option<(&str, WarmOutcome)>) -> Prewarm {
        Prewarm {
            id: "b".to_owned(),
            agent: "g".to_owned(),
            repo: "o/code".to_owned(),
            model: "m".to_owned(),
            state,
            session: None,
            warmed_at: Some("2026-11-07T10:00:00Z".to_owned()),
            error: None,
            freshness: None,
            delta: None,
            fork_read: None,
            stale,
            stale_reason: if stale { "branch moved".to_owned() } else { String::new() },
            last_warm: last_warm.map(|(at, outcome)| LastWarm {
                at: at.to_owned(),
                outcome,
                error: (outcome == WarmOutcome::Failed).then(|| "session timeout after 300s".to_owned()),
            }),
            summary_fallback: false,
        }
    }

    fn prewarm_concerns(prewarms: &[Prewarm]) -> Vec<Concern> {
        let settings: crate::config::schema::Meerkat = serde_yaml_ng::from_str(include_str!(
            "../../../../../config.example/meerkat/meerkat.yaml"
        ))
        .unwrap();
        let quiet = |program| ProgramView { program, unreachable: None, sessions: None };
        concerns(
            Inputs {
                prewarms: Some(prewarms),
                auth: &[],
                queue: None,
                escalations: None,
                rate: None,
                council: quiet(Program::Council),
                qa: quiet(Program::Qa),
                now_ms: 0.0,
            },
            &settings.attention,
        )
    }

    #[test]
    fn a_warming_stale_prewarm_is_not_stale_yet() {
        assert!(prewarm_concerns(&[prewarm(PrewarmState::Warming, true, None)]).is_empty());
        assert!(matches!(
            prewarm_concerns(&[prewarm(PrewarmState::Ready, true, None)]).as_slice(),
            [Concern::PrewarmStale(_)]
        ));
    }

    #[test]
    fn freshness_gates_prewarm_stale_concerns() {
        let with_freshness = |freshness, stale| Prewarm {
            freshness: Some(freshness),
            stale,
            stale_reason: "fork read ratio 42% reached threshold 35%".to_owned(),
            ..prewarm(PrewarmState::Ready, stale, None)
        };
        assert!(prewarm_concerns(&[with_freshness(Freshness::Fresh, false)]).is_empty());
        assert!(prewarm_concerns(&[with_freshness(Freshness::Incremental, false)]).is_empty());
        assert!(prewarm_concerns(&[with_freshness(Freshness::Incremental, true)]).is_empty());
        assert!(matches!(
            prewarm_concerns(&[with_freshness(Freshness::RewarmRecommended, true)]).as_slice(),
            [Concern::PrewarmStale(_)]
        ));
        assert!(matches!(
            prewarm_concerns(&[with_freshness(Freshness::Stale, true)]).as_slice(),
            [Concern::PrewarmStale(_)]
        ));
    }

    #[test]
    fn a_failed_rewarm_of_a_ready_prewarm_needs_a_person() {
        let found = prewarm_concerns(&[prewarm(
            PrewarmState::Ready,
            false,
            Some(("2026-11-07T11:00:00Z", WarmOutcome::Failed)),
        )]);
        let [Concern::RewarmFailed(failed)] = found.as_slice() else {
            panic!("{found:?}")
        };
        assert_eq!(Concern::RewarmFailed(failed.clone()).at_ms(), time::parse_ms("2026-11-07T11:00:00Z"));
        assert!(prewarm_concerns(&[prewarm(PrewarmState::Ready, false, Some(("2026-11-07T11:00:00Z", WarmOutcome::Done)))]).is_empty());
        assert!(matches!(
            prewarm_concerns(&[prewarm(PrewarmState::Failed, false, Some(("2026-11-07T11:00:00Z", WarmOutcome::Failed)))]).as_slice(),
            [Concern::PrewarmFailed(_)]
        ));
    }
}
