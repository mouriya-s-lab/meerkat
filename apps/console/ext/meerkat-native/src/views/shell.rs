use std::collections::BTreeSet;

use nsh_core::prelude::*;
use serde::Serialize;
use ts_rs::TS;

use crate::{
    attention::{self, Concern, Inputs, Need, ProgramView},
    auth::view::{self as auth_view, StoreView},
    configrepo::{self, Version},
    console::{Console, Ready},
    dag::{self, Council, Graph},
    detail::{self, OpenEscalation, QuestionProgress, QuestionThread, TimelineItem},
    gh::rate::{Api, Bucket},
    programs::{PrewarmState, Program, Session, SessionState},
    time,
};

pub fn graph(ready: &Ready, user_only: bool) -> Option<Graph> {
    let items = ready.store.project.data()?;
    let council = if ready.store.queue.failed() {
        Council::Unreachable
    } else {
        Council::Queue(ready.store.queue.data()?.as_slice())
    };
    Some(dag::build(items, council, &ready.config.repos.agenda.repo, user_only))
}

pub fn sessions(ready: &Ready) -> Vec<(Program, &Session)> {
    let mut all: Vec<(Program, &Session)> = [Program::Council, Program::Qa]
        .into_iter()
        .flat_map(|program| {
            ready
                .store
                .program(program)
                .sessions
                .data()
                .into_iter()
                .flatten()
                .map(move |session| (program, session))
        })
        .collect();
    all.sort_by(|a, b| detail::started_ms(b.1).total_cmp(&detail::started_ms(a.1)));
    all
}

pub fn escalations(ready: &Ready, now: f64) -> Option<Vec<OpenEscalation>> {
    let loaded = ready.store.implementations.data()?;
    let now = time::instant(now);
    Some(
        loaded
            .implementations
            .iter()
            .flat_map(|implementation| {
                let timeline = detail::question_timeline(implementation.item.text(), &implementation.comments, now);
                detail::open_escalations(&implementation.item.issue, &timeline)
            })
            .collect(),
    )
}

pub fn auth_stores(ready: &Ready) -> Vec<StoreView> {
    auth_view::stores(&[
        (ProgramId::Council, ready.store.council.auth.data()),
        (ProgramId::Qa, ready.store.qa.auth.data()),
    ])
}

pub fn concerns(ready: &Ready, now: f64) -> Vec<Concern> {
    let store = &ready.store;
    let escalations = escalations(ready, now);
    let auth = auth_view::problems(&auth_stores(ready));
    let view = |program: Program| {
        let slots = store.program(program);
        ProgramView {
            program,
            unreachable: slots
                .health
                .meta
                .error
                .as_ref()
                .map(|error| (error, slots.health.value.as_ref().map(|loaded| loaded.at))),
            sessions: slots.sessions.data().map(Vec::as_slice),
        }
    };
    attention::concerns(
        Inputs {
            prewarms: store.prewarms.data().map(Vec::as_slice),
            auth: &auth,
            queue: store.queue.data().map(Vec::as_slice),
            escalations: escalations.as_deref(),
            rate: store.rate.data(),
            council: view(Program::Council),
            qa: view(Program::Qa),
            now_ms: now,
        },
        &ready.config.attention,
    )
}

pub fn needs(ready: &Ready, now: f64) -> Vec<Need> {
    attention::needs(concerns(ready, now))
}

pub fn waiting(ready: &Ready, now: f64) -> Option<usize> {
    let loaded = ready.store.implementations.data()?;
    let now = time::instant(now);
    Some(
        loaded
            .implementations
            .iter()
            .filter(|implementation| {
                detail::question_timeline(implementation.item.text(), &implementation.comments, now)
                    .iter()
                    .any(|item| {
                        matches!(
                            item,
                            TimelineItem::Question(QuestionThread {
                                progress: QuestionProgress::Open { .. },
                                ..
                            })
                        )
                    })
            })
            .count(),
    )
}

pub fn older_files(ready: &Ready) -> BTreeSet<String> {
    let Some(listing) = ready.store.listing.data() else {
        return BTreeSet::new();
    };
    let mut out = BTreeSet::new();
    for program in [Program::Council, Program::Qa] {
        if let Some(running) = ready.store.program(program).config.data() {
            let files = running.files.iter().map(|file| (file.path.as_str(), file.sha.as_str()));
            if let Version::Older(files) = configrepo::compare(files, listing) {
                out.extend(files);
            }
        }
    }
    let own = ready.config.loaded.iter().map(|file| (file.file.as_str(), file.sha.as_str()));
    if let Version::Older(files) = configrepo::compare(own, listing) {
        out.extend(files);
    }
    out
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub enum Tone {
    Neutral,
    Warn,
    Fail,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct Count {
    pub n: u32,
    pub tone: Tone,
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct NavCounts {
    pub overview: Option<Count>,
    pub issues: Option<Count>,
    pub implementations: Option<Count>,
    pub sessions: Option<Count>,
    pub runtime: Option<Count>,
    pub settings: Option<Count>,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, serde::Deserialize, TS)]
#[serde(rename_all = "camelCase")]
pub enum ProgramId {
    Council,
    Qa,
}

crate::js_serde!(ProgramId);
impl From<Program> for ProgramId {
    fn from(program: Program) -> Self {
        match program {
            Program::Council => ProgramId::Council,
            Program::Qa => ProgramId::Qa,
        }
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub enum Reach {
    Checking,
    Online,
    Unreachable,
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct ProgramStatus {
    pub program: ProgramId,
    pub reach: Reach,
    pub version: Option<String>,
    pub short_version: Option<String>,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub enum ApiId {
    Rest,
    GraphQl,
}

impl From<Api> for ApiId {
    fn from(api: Api) -> Self {
        match api {
            Api::Rest => ApiId::Rest,
            Api::GraphQl => ApiId::GraphQl,
        }
    }
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct RateView {
    pub api: ApiId,
    pub remaining: u64,
    pub limit: u64,
    pub reset_ms: f64,
    pub low: bool,
    pub fill: f64,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct ShellView {
    pub counts: NavCounts,
    pub programs: Vec<ProgramStatus>,
    pub rate: Option<RateView>,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct PaletteIssue {
    pub key: String,
    pub number: u64,
    pub agenda: String,
    pub title: String,
    pub closed: bool,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub enum SessionStateId {
    Running,
    Done,
    Failed,
}

impl From<SessionState> for SessionStateId {
    fn from(state: SessionState) -> Self {
        match state {
            SessionState::Running => SessionStateId::Running,
            SessionState::Done => SessionStateId::Done,
            SessionState::Failed => SessionStateId::Failed,
        }
    }
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct PaletteSession {
    pub program: ProgramId,
    pub id: String,
    pub kind: String,
    pub subject: String,
    pub state: SessionStateId,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct PaletteData {
    pub issues: Vec<PaletteIssue>,
    pub sessions: Vec<PaletteSession>,
    pub prewarms: Vec<String>,
}

crate::js_out!(ShellView, PaletteData);

pub fn subject(session: &Session) -> String {
    let label = session
        .label
        .strip_prefix(session.kind.as_str())
        .map(str::trim_start)
        .unwrap_or(&session.label);
    match &session.reference {
        Some(issue) => label.replace(&issue.to_string(), &format!("#{}", issue.number)),
        None => label.to_owned(),
    }
}

fn palette(ready: &Ready) -> PaletteData {
    let issues = graph(ready, false)
        .map(|graph| {
            graph
                .nodes
                .iter()
                .map(|node| PaletteIssue {
                    key: node.issue.to_string(),
                    number: node.issue.number,
                    agenda: node.agenda.clone().unwrap_or_else(|| format!("#{}", node.issue.number)),
                    title: node.title.clone(),
                    closed: node.state.closed(),
                })
                .collect()
        })
        .unwrap_or_default();
    let sessions = sessions(ready)
        .into_iter()
        .map(|(program, session)| PaletteSession {
            program: program.into(),
            id: session.id.clone(),
            kind: session.kind.clone(),
            subject: subject(session),
            state: session.state.into(),
        })
        .collect();
    let prewarms = ready
        .store
        .prewarms
        .data()
        .map(|prewarms| prewarms.iter().map(|prewarm| prewarm.id.clone()).collect())
        .unwrap_or_default();
    PaletteData { issues, sessions, prewarms }
}

fn share(bucket: &Bucket) -> u128 {
    u128::from(bucket.remaining) * 1000 / u128::from(bucket.limit.max(1))
}

pub fn tightest(buckets: [(Api, Bucket); 2]) -> (Api, Bucket) {
    buckets
        .into_iter()
        .min_by_key(|(_, bucket)| share(bucket))
        .expect("there are two buckets")
}

pub fn rate_view(ready: &Ready) -> Option<RateView> {
    let rate = ready.store.rate.data()?;
    let (api, bucket) = tightest(rate.buckets());
    Some(RateView {
        api: api.into(),
        remaining: bucket.remaining,
        limit: bucket.limit,
        reset_ms: bucket.reset as f64 * 1000.0,
        low: bucket.below(ready.config.attention.rate_limit_percent.get()),
        fill: (bucket.remaining as f64 / bucket.limit.max(1) as f64).clamp(0.0, 1.0),
    })
}

fn program_status(ready: &Ready, program: Program) -> ProgramStatus {
    let health = &ready.store.program(program).health;
    let reach = match (health.meta.error.is_some(), health.value.is_some()) {
        (true, _) => Reach::Unreachable,
        (false, true) => Reach::Online,
        (false, false) => Reach::Checking,
    };
    ProgramStatus {
        program: program.into(),
        reach,
        version: health.data().map(|health| health.version.clone()),
        short_version: health.data().map(|health| health.short_version().to_owned()),
    }
}

fn plain(n: usize) -> Count {
    Count {
        n: n as u32,
        tone: Tone::Neutral,
    }
}

pub fn counts(ready: &Ready, now: f64) -> NavCounts {
    let store = &ready.store;
    let needs = needs(ready, now);
    let overview = (!needs.is_empty()).then(|| Count {
        n: needs.len() as u32,
        tone: if needs.iter().any(Need::failure) { Tone::Fail } else { Tone::Neutral },
    });
    let issues = store
        .queue
        .data()
        .map(|queue| plain(queue.iter().filter(|entry| !entry.state.finished()).count()));
    let implementations = waiting(ready, now).filter(|n| *n > 0).map(plain);
    let running = [Program::Council, Program::Qa]
        .into_iter()
        .map(|program| {
            store.program(program).sessions.data().map_or(0, |sessions| {
                sessions
                    .iter()
                    .filter(|session| session.state == SessionState::Running)
                    .count()
            })
        })
        .sum();
    let runtime = store.prewarms.data().and_then(|prewarms| {
        let failed = prewarms.iter().any(|prewarm| prewarm.state == PrewarmState::Failed);
        let n = prewarms
            .iter()
            .filter(|prewarm| prewarm.state == PrewarmState::Failed || prewarm.needs_rewarm())
            .count();
        (n > 0).then(|| Count {
            n: n as u32,
            tone: if failed { Tone::Fail } else { Tone::Neutral },
        })
    });
    let older = older_files(ready).len();
    NavCounts {
        overview,
        issues,
        implementations,
        sessions: Some(plain(running)),
        runtime,
        settings: (older > 0).then(|| Count {
            n: older as u32,
            tone: Tone::Warn,
        }),
    }
}

#[module]
pub struct Shell;

#[module]
impl Shell {
    pub fn view(console: Instance<Console>, now: f64) -> Option<ShellView> {
        console.with(|console| {
            let ready = console.ready()?;
            Some(ShellView {
                counts: counts(ready, now),
                programs: vec![
                    program_status(ready, Program::Council),
                    program_status(ready, Program::Qa),
                ],
                rate: rate_view(ready),
            })
        })
    }

    pub fn palette(console: Instance<Console>) -> Option<PaletteData> {
        console.with(|console| console.ready().map(palette))
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn bucket(remaining: u64, limit: u64) -> Bucket {
        Bucket {
            limit,
            remaining,
            reset: 0,
        }
    }

    #[test]
    fn the_tightest_bucket_wins_and_ties_go_to_rest() {
        let (api, _) = tightest([(Api::Rest, bucket(500, 1000)), (Api::GraphQl, bucket(100, 1000))]);
        assert_eq!(api, Api::GraphQl);
        let (api, _) = tightest([(Api::Rest, bucket(5, 10)), (Api::GraphQl, bucket(50, 100))]);
        assert_eq!(api, Api::Rest);
    }

    #[test]
    fn huge_buckets_rank_without_overflow() {
        let (api, _) = tightest([
            (Api::Rest, bucket(u64::MAX, u64::MAX)),
            (Api::GraphQl, bucket(u64::MAX / 2, u64::MAX)),
        ]);
        assert_eq!(api, Api::GraphQl);
    }
}
