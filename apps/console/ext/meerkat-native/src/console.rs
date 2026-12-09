use std::{collections::BTreeMap, rc::Rc};

use nsh_core::prelude::*;
use serde::{Deserialize, Serialize};
use ts_rs::TS;

use crate::{
    config::{self, AppConfig, Appearance, ColorToken, ConfigError, FontToken, LengthToken, ThemeColor},
    configrepo::{self, ConfigRepoClient, Listing, Running},
    failure::Failure,
    gh::{
        GitHub,
        IssueRef,
        comments::{self, Comment},
        implementations::{self, Loaded as Implementations},
        project::{self, ProjectItem},
        rate::{self, RateLimit},
    },
    programs::{Base, Health, Program, ProgramClient, QueueEntry, RewarmOutcome, Session},
    target::Target,
    time,
    views::{ConfigErrorView, FailureView, SourceState},
};

#[derive(Debug, Clone, PartialEq, Eq, Serialize, TS)]
#[serde(tag = "kind", rename_all = "camelCase")]
pub enum RewarmView {
    Started,
    Warming,
    Unknown,
    Failed { error: FailureView },
    NotReady,
}

crate::js_out!(RewarmView);

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub enum AppearanceView {
    System,
    Light,
    Dark,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct ThemeVars {
    pub theme: BTreeMap<String, String>,
    pub light: BTreeMap<String, String>,
    pub dark: BTreeMap<String, String>,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct ConsoleSettings {
    pub refresh_seconds: u32,
    pub appearance: AppearanceView,
    pub css_vars: ThemeVars,
    pub session_failure_hours: u32,
    pub rate_limit_percent: u8,
    pub hide_decided: bool,
    pub human_only: bool,
    pub config_repo: String,
    pub config_branch: String,
}

crate::js_out!(AppearanceView, ThemeVars, ConsoleSettings);

fn hex(color: crate::config::HexColor) -> String {
    format!("#{:06x}", color.packed())
}

impl ConsoleSettings {
    fn of(config: &AppConfig) -> Self {
        let theme = &config.theme;
        let fonts = FontToken::ALL.iter().map(|&token| (token.name().to_owned(), theme.font(token).to_owned()));
        let lengths = LengthToken::ALL
            .iter()
            .map(|&token| (token.name().to_owned(), format!("{}px", theme.length(token))));
        let colors = |pick: fn(ThemeColor) -> crate::config::HexColor| {
            ColorToken::ALL
                .iter()
                .map(|&token| (token.name().to_owned(), hex(pick(theme.color(token)))))
                .collect()
        };
        Self {
            refresh_seconds: u32::try_from(config.refresh.as_secs()).unwrap_or(u32::MAX),
            appearance: match config.appearance {
                Appearance::System => AppearanceView::System,
                Appearance::Light => AppearanceView::Light,
                Appearance::Dark => AppearanceView::Dark,
            },
            css_vars: ThemeVars {
                theme: fonts.chain(lengths).collect(),
                light: colors(|color| color.light),
                dark: colors(|color| color.dark),
            },
            session_failure_hours: config.attention.session_failure_hours.get(),
            rate_limit_percent: config.attention.rate_limit_percent.get(),
            hide_decided: config.filters.hide_decided,
            human_only: config.filters.human_only,
            config_repo: config.config_repo.repo.to_string(),
            config_branch: config.config_repo.branch.as_str().to_owned(),
        }
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Hash, Serialize, Deserialize, TS)]
#[serde(rename_all = "camelCase")]
pub enum SourceId {
    Project,
    Implementations,
    Rate,
    CouncilHealth,
    CouncilSessions,
    CouncilConfig,
    GuardiansHealth,
    GuardiansSessions,
    GuardiansConfig,
    Queue,
    Bases,
    Listing,
}

impl SourceId {
    pub const ALL: [SourceId; 12] = [
        SourceId::Project,
        SourceId::Implementations,
        SourceId::Rate,
        SourceId::CouncilHealth,
        SourceId::CouncilSessions,
        SourceId::CouncilConfig,
        SourceId::GuardiansHealth,
        SourceId::GuardiansSessions,
        SourceId::GuardiansConfig,
        SourceId::Queue,
        SourceId::Bases,
        SourceId::Listing,
    ];
}

crate::js_serde!(SourceId);

#[derive(Debug, Clone, PartialEq)]
pub struct Loaded<T> {
    pub data: T,
    pub at: f64,
}

#[derive(Debug, Clone, Default, PartialEq)]
pub struct Meta {
    pub error: Option<Failure>,
    pub loading: bool,
    pub seq: u64,
}

#[derive(Debug, Clone, PartialEq)]
pub struct Slot<T> {
    pub value: Option<Loaded<T>>,
    pub meta: Meta,
}

impl<T> Default for Slot<T> {
    fn default() -> Self {
        Self {
            value: None,
            meta: Meta::default(),
        }
    }
}

impl<T> Slot<T> {
    fn begin(&mut self) -> u64 {
        self.meta.seq += 1;
        self.meta.loading = true;
        self.meta.seq
    }

    pub fn data(&self) -> Option<&T> {
        self.value.as_ref().map(|loaded| &loaded.data)
    }

    pub fn failed(&self) -> bool {
        self.meta.error.is_some()
    }

    pub fn state(&self) -> SourceState {
        SourceState {
            loaded: self.value.is_some(),
            at: self.value.as_ref().map(|loaded| loaded.at),
            error: self.meta.error.as_ref().map(Into::into),
            loading: self.meta.loading,
        }
    }

    fn settle(&mut self, seq: u64, result: Result<T, Failure>) {
        if seq != self.meta.seq {
            return;
        }
        self.meta.loading = false;
        match result {
            Ok(data) => {
                self.value = Some(Loaded {
                    data,
                    at: time::now_ms(),
                });
                self.meta.error = None;
            }
            Err(failure) => self.meta.error = Some(failure),
        }
    }
}

#[derive(Debug, Clone, Default, PartialEq)]
pub struct ProgramSlots {
    pub health: Slot<Health>,
    pub sessions: Slot<Vec<Session>>,
    pub config: Slot<Running>,
}

#[derive(Debug, Clone, Default, PartialEq)]
pub struct Store {
    pub project: Slot<Vec<ProjectItem>>,
    pub implementations: Slot<Implementations>,
    pub rate: Slot<RateLimit>,
    pub council: ProgramSlots,
    pub guardians: ProgramSlots,
    pub queue: Slot<Vec<QueueEntry>>,
    pub bases: Slot<Vec<Base>>,
    pub listing: Slot<Listing>,
    pub logs: crate::views::log::LogStore,
    pub comments: BTreeMap<IssueRef, Slot<Vec<Comment>>>,
}

pub fn comments<'a>(ready: &'a Ready, issue: &IssueRef) -> Option<&'a Slot<Vec<Comment>>> {
    ready.store.comments.get(issue)
}

impl Store {
    pub fn program(&self, program: Program) -> &ProgramSlots {
        match program {
            Program::Council => &self.council,
            Program::Guardians => &self.guardians,
        }
    }

    fn meta(&mut self, source: SourceId) -> &mut Meta {
        match source {
            SourceId::Project => &mut self.project.meta,
            SourceId::Implementations => &mut self.implementations.meta,
            SourceId::Rate => &mut self.rate.meta,
            SourceId::CouncilHealth => &mut self.council.health.meta,
            SourceId::CouncilSessions => &mut self.council.sessions.meta,
            SourceId::CouncilConfig => &mut self.council.config.meta,
            SourceId::GuardiansHealth => &mut self.guardians.health.meta,
            SourceId::GuardiansSessions => &mut self.guardians.sessions.meta,
            SourceId::GuardiansConfig => &mut self.guardians.config.meta,
            SourceId::Queue => &mut self.queue.meta,
            SourceId::Bases => &mut self.bases.meta,
            SourceId::Listing => &mut self.listing.meta,
        }
    }

    pub fn state(&self, source: SourceId) -> SourceState {
        match source {
            SourceId::Project => self.project.state(),
            SourceId::Implementations => self.implementations.state(),
            SourceId::Rate => self.rate.state(),
            SourceId::CouncilHealth => self.council.health.state(),
            SourceId::CouncilSessions => self.council.sessions.state(),
            SourceId::CouncilConfig => self.council.config.state(),
            SourceId::GuardiansHealth => self.guardians.health.state(),
            SourceId::GuardiansSessions => self.guardians.sessions.state(),
            SourceId::GuardiansConfig => self.guardians.config.state(),
            SourceId::Queue => self.queue.state(),
            SourceId::Bases => self.bases.state(),
            SourceId::Listing => self.listing.state(),
        }
    }
}

#[derive(Debug, Clone)]
pub struct Clients {
    pub github: Rc<GitHub>,
    pub council: Rc<ProgramClient>,
    pub guardians: Rc<ProgramClient>,
    pub config_repo: Rc<ConfigRepoClient>,
}

impl Clients {
    fn of(config: &AppConfig, target: &Target) -> Self {
        let github = Rc::new(GitHub::new(config.endpoints.github_api.clone(), target.credential));
        Self {
            council: Rc::new(ProgramClient::new(Program::Council, config.endpoints.council.clone())),
            guardians: Rc::new(ProgramClient::new(Program::Guardians, config.endpoints.guardians.clone())),
            config_repo: Rc::new(ConfigRepoClient::new(
                github.clone(),
                config.config_repo.clone(),
                config.endpoints.clone(),
            )),
            github,
        }
    }

    pub fn program(&self, program: Program) -> Rc<ProgramClient> {
        match program {
            Program::Council => self.council.clone(),
            Program::Guardians => self.guardians.clone(),
        }
    }
}

#[derive(Debug, Clone)]
pub struct Ready {
    pub config: AppConfig,
    pub clients: Clients,
    pub store: Store,
    pub last_refresh: f64,
}

#[derive(Debug, Clone)]
pub enum Phase {
    Loading,
    Failed(ConfigError),
    Ready(Box<Ready>),
}

#[class]
pub struct Console {
    pub(crate) target: Target,
    pub(crate) phase: Phase,
}

impl Console {
    pub fn ready(&self) -> Option<&Ready> {
        match &self.phase {
            Phase::Ready(ready) => Some(ready),
            Phase::Loading | Phase::Failed(_) => None,
        }
    }

    pub fn ready_mut(&mut self) -> Option<&mut Ready> {
        match &mut self.phase {
            Phase::Ready(ready) => Some(ready),
            Phase::Loading | Phase::Failed(_) => None,
        }
    }

    fn begin(&mut self, source: SourceId) -> Option<(Clients, u64)> {
        let ready = self.ready_mut()?;
        let meta = ready.store.meta(source);
        meta.seq += 1;
        meta.loading = true;
        Some((ready.clients.clone(), meta.seq))
    }

    fn with_store(this: &Instance<Self>, f: impl FnOnce(&mut Store)) {
        this.with_mut(|console| {
            if let Some(ready) = console.ready_mut() {
                f(&mut ready.store);
            }
        });
    }
}

#[cfg(test)]
mod comments_tests {
    use super::*;

    #[test]
    fn comments_reload_ignores_stale_settlements() {
        let mut store = Store::default();
        let issue = IssueRef::try_from("owner/repo#1".to_owned()).unwrap();
        let slot = store.comments.entry(issue).or_default();
        let first = slot.begin();
        slot.settle(first, Ok(Vec::new()));
        let previous = slot.value.clone();

        let older = slot.begin();
        let latest = slot.begin();
        slot.settle(older, Err(Failure::Said("stale".into())));
        assert_eq!(slot.value, previous);
        assert!(slot.state().loading);
        assert!(!slot.failed());

        let comment = Comment { id: 7, body: "latest".into(), html_url: String::new(), created_at: String::new() };
        slot.settle(latest, Ok(vec![comment.clone()]));
        slot.settle(older, Ok(Vec::new()));
        assert_eq!(slot.data().map(Vec::as_slice), Some([comment].as_slice()));
        assert!(!slot.state().loading);
    }
}

#[class]
impl Console {
    pub fn new(target: Target) -> Self {
        Console {
            target,
            phase: Phase::Loading,
        }
    }

    #[getter]
    pub fn target(&self) -> Target {
        self.target.clone()
    }

    pub async fn load(this: Instance<Self>) -> Option<ConfigErrorView> {
        let target = this.with(|console| console.target.clone());
        let loaded = config::load(&target.source, target.platform).await;
        this.with_mut(|console| match loaded {
            Ok(config) => {
                let clients = Clients::of(&config, &console.target);
                console.phase = Phase::Ready(Box::new(Ready {
                    config,
                    clients,
                    store: Store::default(),
                    last_refresh: time::now_ms(),
                }));
                None
            }
            Err(error) => {
                let view = ConfigErrorView::from(&error);
                console.phase = Phase::Failed(error);
                Some(view)
            }
        })
    }

    pub fn mark_refresh(&mut self) {
        if let Some(ready) = self.ready_mut() {
            ready.last_refresh = time::now_ms();
        }
    }

    #[getter]
    pub fn settings(&self) -> Option<ConsoleSettings> {
        self.ready().map(|ready| ConsoleSettings::of(&ready.config))
    }

    #[getter]
    pub fn last_refresh(&self) -> f64 {
        self.ready().map_or(0.0, |ready| ready.last_refresh)
    }

    pub fn source(&self, source: SourceId) -> SourceState {
        self.ready().map_or(
            SourceState {
                loaded: false,
                at: None,
                error: None,
                loading: false,
            },
            |ready| ready.store.state(source),
        )
    }

    pub async fn rewarm(this: Instance<Self>, base: String) -> RewarmView {
        let Some(client) = this.with(|console| console.ready().map(|ready| ready.clients.guardians.clone())) else {
            return RewarmView::NotReady;
        };
        match client.rewarm(&base).await {
            Ok(RewarmOutcome::Started) => RewarmView::Started,
            Ok(RewarmOutcome::Warming) => RewarmView::Warming,
            Ok(RewarmOutcome::Unknown) => RewarmView::Unknown,
            Err(failure) => RewarmView::Failed {
                error: FailureView::from(&failure),
            },
        }
    }

    pub async fn fetch(this: Instance<Self>, source: SourceId) {
        let Some((clients, seq)) = this.with_mut(|console| console.begin(source)) else {
            return;
        };
        match source {
            SourceId::Project => {
                let (project_ref, fields) = this.with(|console| {
                    console.ready().map(|ready| {
                        (
                            ready.config.repos.agenda.project.clone(),
                            ready.config.fields.clone(),
                        )
                    })
                })
                .expect("a source begins only once the console is ready");
                let result = project::items(&clients.github, &project_ref, &fields).await;
                Self::with_store(&this, |store| store.project.settle(seq, result));
            }
            SourceId::Implementations => {
                let items = this.with(|console| {
                    console
                        .ready()
                        .and_then(|ready| ready.store.project.data().map(|items| implementations::unfinished(items)))
                });
                match items {
                    Some(items) => {
                        let result = implementations::load(&clients.github, items).await;
                        Self::with_store(&this, |store| store.implementations.settle(seq, result));
                    }
                    None => Self::with_store(&this, |store| {
                        if store.implementations.meta.seq == seq {
                            store.implementations.meta.loading = false;
                        }
                    }),
                }
            }
            SourceId::Rate => {
                let result = rate::rate_limit(&clients.github).await;
                Self::with_store(&this, |store| store.rate.settle(seq, result));
            }
            SourceId::CouncilHealth => {
                let result = clients.council.health().await;
                Self::with_store(&this, |store| store.council.health.settle(seq, result));
            }
            SourceId::CouncilSessions => {
                let result = clients.council.sessions().await;
                Self::with_store(&this, |store| store.council.sessions.settle(seq, result));
            }
            SourceId::CouncilConfig => {
                let result = configrepo::running(&clients.council.base).await;
                Self::with_store(&this, |store| store.council.config.settle(seq, result));
            }
            SourceId::GuardiansHealth => {
                let result = clients.guardians.health().await;
                Self::with_store(&this, |store| store.guardians.health.settle(seq, result));
            }
            SourceId::GuardiansSessions => {
                let result = clients.guardians.sessions().await;
                Self::with_store(&this, |store| store.guardians.sessions.settle(seq, result));
            }
            SourceId::GuardiansConfig => {
                let result = configrepo::running(&clients.guardians.base).await;
                Self::with_store(&this, |store| store.guardians.config.settle(seq, result));
            }
            SourceId::Queue => {
                let result = clients.council.queue().await;
                Self::with_store(&this, |store| store.queue.settle(seq, result));
            }
            SourceId::Bases => {
                let result = clients.guardians.bases().await;
                Self::with_store(&this, |store| store.bases.settle(seq, result));
            }
            SourceId::Listing => {
                let result = clients.config_repo.listing().await;
                Self::with_store(&this, |store| store.listing.settle(seq, result));
            }
        }
    }

    pub async fn load_log(this: Instance<Self>, program: crate::views::shell::ProgramId, id: String) {
        let program = program.into();
        let Some((client, seq)) = this.with_mut(|console| {
            let ready = console.ready_mut()?;
            Some((ready.clients.program(program), ready.store.logs.begin(program, &id)))
        }) else { return };
        let result = client.log(&id).await;
        this.with_mut(|console| {
            if let Some(ready) = console.ready_mut()
                && Rc::ptr_eq(&ready.clients.program(program), &client)
                && let Some(slot) = ready.store.logs.pending(seq)
            {
                slot.settle(seq, result.map(|bytes| crate::views::log::SessionRecord::parse(&bytes, &ready.config.digest)));
            }
        });
    }

    pub async fn load_comments(this: Instance<Self>, issue: String) {
        let Ok(issue) = IssueRef::try_from(issue) else { return };
        let Some((github, seq)) = this.with_mut(|console| {
            let ready = console.ready_mut()?;
            let seq = ready.store.comments.entry(issue.clone()).or_default().begin();
            Some((ready.clients.github.clone(), seq))
        }) else { return };
        let result = comments::comments(&github, &issue).await;
        this.with_mut(|console| {
            if let Some(ready) = console.ready_mut()
                && Rc::ptr_eq(&ready.clients.github, &github)
                && let Some(slot) = ready.store.comments.get_mut(&issue)
            {
                slot.settle(seq, result);
            }
        });
    }

    pub fn comments_state(&self, issue: String) -> SourceState {
        IssueRef::try_from(issue)
            .ok()
            .and_then(|issue| comments(self.ready()?, &issue))
            .map_or_else(|| Slot::<Vec<Comment>>::default().state(), Slot::state)
    }
}
