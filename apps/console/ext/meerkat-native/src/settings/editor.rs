use std::rc::Rc;

use futures_util::future::join_all;
use nsh_core::prelude::*;

use super::{
    form::SettingsEdit,
    session::{Refused, Session},
    view::{self, Inputs, SettingsEditError, SettingsFile, SettingsFileOutcome, SettingsSaveReport, SettingsView},
};
use crate::{
    configrepo::{ConfigRepoClient, Listing},
    console::{Console, SourceId},
};

#[class]
pub struct SettingsEditor {
    session: Session,
}

#[class]
impl SettingsEditor {
    pub fn new() -> Self {
        Self {
            session: Session::new(),
        }
    }

    pub fn view(&self, console: Instance<Console>) -> Option<SettingsView> {
        console.with(|console| {
            let ready = console.ready()?;
            Some(view::settings(&self.session, &Inputs::of(ready, &console.target)))
        })
    }

    pub fn file(&self, console: Instance<Console>, path: String) -> Option<SettingsFile> {
        console.with(|console| {
            let ready = console.ready()?;
            Some(view::file(&self.session, &Inputs::of(ready, &console.target), &path))
        })
    }

    pub fn edit(&mut self, path: String, edit: SettingsEdit) -> Option<SettingsEditError> {
        view::apply_edit(&mut self.session, &path, &edit)
    }

    pub fn set_text(&mut self, path: String, text: String) -> Option<SettingsEditError> {
        view::apply_text(&mut self.session, &path, text)
    }

    pub fn discard(&mut self, path: String) {
        self.session.discard(&path);
    }

    pub fn keep_draft(&mut self, path: String) {
        self.session.keep_draft(&path);
    }

    pub async fn open(this: Instance<Self>, console: Instance<Console>, path: String) {
        Self::pin(&this, &console).await;
        Self::load(&this, &console, &path).await;
    }

    pub async fn check(this: Instance<Self>, console: Instance<Console>) {
        Self::run_check(&this, &console).await;
    }

    pub async fn recheck(this: Instance<Self>, console: Instance<Console>) {
        if let Some(listing) = Self::stored(&console, true) {
            this.with_mut(|editor| editor.session.adopt(listing));
        }
        Self::pin(&this, &console).await;
        Self::load_drafts(&this, &console).await;
        Self::run_check(&this, &console).await;
    }

    pub async fn save(this: Instance<Self>, console: Instance<Console>) -> SettingsSaveReport {
        let Some(client) = Self::client(&console) else {
            return SettingsSaveReport::NotReady;
        };
        let begun = this.with_mut(|editor| {
            let invalid = view::invalid(&editor.session);
            editor.session.begin_save(&invalid)
        });
        let ticket = match begun {
            Ok(ticket) => ticket,
            Err(Refused::Busy) => return SettingsSaveReport::Busy,
            Err(Refused::NotReady) => return SettingsSaveReport::NotReady,
        };
        let outcomes = client.save(&ticket.listing, &ticket.drafts).await;
        let report = SettingsSaveReport::Done {
            outcomes: outcomes
                .iter()
                .map(|(path, outcome)| SettingsFileOutcome {
                    path: path.clone(),
                    outcome: outcome.into(),
                })
                .collect(),
        };
        this.with_mut(|editor| editor.session.finish_save(ticket.attempt, outcomes));
        Self::refetch(&this, &console).await;
        Self::load_drafts(&this, &console).await;
        Self::run_check(&this, &console).await;
        report
    }

    pub async fn reload(this: Instance<Self>, console: Instance<Console>, path: String) {
        Self::refetch(&this, &console).await;
        this.with_mut(|editor| editor.session.reload(&path));
        Self::load(&this, &console, &path).await;
        Self::run_check(&this, &console).await;
    }

    pub async fn behind(this: Instance<Self>, console: Instance<Console>) {
        Self::distance(&this, &console).await;
    }

    pub async fn pull(this: Instance<Self>, console: Instance<Console>) {
        Self::pulling(&this, &console).await;
    }
}

impl SettingsEditor {
    fn client(console: &Instance<Console>) -> Option<Rc<ConfigRepoClient>> {
        console.with(|console| console.ready().map(|ready| ready.clients.config_repo.clone()))
    }

    fn stored(console: &Instance<Console>, fresh: bool) -> Option<Listing> {
        console.with(|console| {
            let slot = &console.ready()?.store.listing;
            if fresh && slot.failed() {
                return None;
            }
            slot.data().cloned()
        })
    }

    async fn pin(this: &Instance<Self>, console: &Instance<Console>) {
        if this.with(|editor| editor.session.listing().is_some()) {
            return;
        }
        if Self::stored(console, false).is_none() {
            Console::fetch(console.clone(), SourceId::Listing).await;
        }
        if let Some(listing) = Self::stored(console, false) {
            this.with_mut(|editor| editor.session.adopt(listing));
        }
    }

    async fn refetch(this: &Instance<Self>, console: &Instance<Console>) {
        Console::fetch(console.clone(), SourceId::Listing).await;
        if let Some(listing) = Self::stored(console, true) {
            this.with_mut(|editor| editor.session.adopt(listing));
        }
    }

    async fn load(this: &Instance<Self>, console: &Instance<Console>, path: &str) {
        let Some(client) = Self::client(console) else {
            return;
        };
        let Some(ticket) = this.with_mut(|editor| editor.session.begin_open(path)) else {
            return;
        };
        let result = client.blob(&ticket.path, &ticket.sha).await;
        this.with_mut(|editor| editor.session.finish_open(ticket, result));
    }

    async fn load_drafts(this: &Instance<Self>, console: &Instance<Console>) {
        let paths: Vec<String> = this.with(|editor| editor.session.drafts().into_keys().collect());
        join_all(paths.iter().map(|path| Self::load(this, console, path))).await;
    }

    async fn run_check(this: &Instance<Self>, console: &Instance<Console>) {
        let Some(client) = Self::client(console) else {
            return;
        };
        let Some(ticket) = this.with_mut(|editor| editor.session.begin_check()) else {
            return;
        };
        let verdicts = client.checks(&ticket.listing, &ticket.drafts).await;
        this.with_mut(|editor| editor.session.finish_check(ticket.seq, verdicts));
    }

    #[cfg(not(target_arch = "wasm32"))]
    fn checkout_of(console: &Instance<Console>) -> Option<(std::path::PathBuf, String)> {
        console.with(|console| {
            let dir = console.target.checkout()?;
            let branch = console.ready()?.config.config_repo.branch.as_str().to_owned();
            Some((dir, branch))
        })
    }

    #[cfg(not(target_arch = "wasm32"))]
    async fn distance(this: &Instance<Self>, console: &Instance<Console>) {
        let Some((dir, branch)) = Self::checkout_of(console) else {
            return;
        };
        let Some(seq) = this.with_mut(|editor| editor.session.begin_behind()) else {
            return;
        };
        let result = crate::configrepo::checkout::behind(dir, branch).await;
        this.with_mut(|editor| editor.session.finish_behind(seq, result));
    }

    #[cfg(not(target_arch = "wasm32"))]
    async fn pulling(this: &Instance<Self>, console: &Instance<Console>) {
        let Some((dir, branch)) = Self::checkout_of(console) else {
            return;
        };
        let Some(seq) = this.with_mut(|editor| editor.session.begin_pull()) else {
            return;
        };
        let result = crate::configrepo::checkout::pull(dir, branch).await;
        if this.with_mut(|editor| editor.session.finish_pull(seq, result)) {
            Self::distance(this, console).await;
        }
    }

    #[cfg(target_arch = "wasm32")]
    async fn distance(_: &Instance<Self>, _: &Instance<Console>) {}

    #[cfg(target_arch = "wasm32")]
    async fn pulling(_: &Instance<Self>, _: &Instance<Console>) {}
}
