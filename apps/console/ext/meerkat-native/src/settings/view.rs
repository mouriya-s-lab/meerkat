use std::collections::{BTreeMap, BTreeSet};

use serde::Serialize;
use ts_rs::TS;

use super::{
    change::{self, EditError, Format},
    files::{self, CATEGORIES, SettingsCategoryId},
    form::{self, SettingsEdit, SettingsIssue, SettingsReader, SettingsSection},
    session::{BaseText, Block, CheckoutOp, EditRefused, Gate, Session},
};
use crate::{
    config::{LoadedFile, Reader, Readers},
    configrepo::{self, Listing, Outcome, Running, Verdict, Version},
    console::{Ready, Slot},
    target::Target,
    views::{FailureView, ProblemView, shell::older_files},
};

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct SettingsView {
    pub repo: String,
    pub branch: String,
    pub head: Option<String>,
    pub moved: bool,
    pub listing: SettingsListing,
    pub categories: Vec<SettingsCategory>,
    pub gate: SettingsGate,
    pub readers: Vec<SettingsReaderState>,
    pub summary: Vec<SettingsIssue>,
    pub sync: SettingsSync,
    pub drafts: u32,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(tag = "kind", rename_all = "camelCase")]
pub enum SettingsListing {
    Loading,
    Ready,
    Failed { error: FailureView },
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct SettingsCategory {
    pub id: SettingsCategoryId,
    pub files: Vec<SettingsFileEntry>,
    pub dirty: u32,
    pub errors: u32,
    pub older: bool,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct SettingsFileEntry {
    pub path: String,
    pub present: bool,
    pub dirty: bool,
    pub errors: u32,
    pub conflict: bool,
    pub older: bool,
    pub outcome: Option<SettingsOutcome>,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct SettingsFile {
    pub path: String,
    pub category: SettingsCategoryId,
    pub language: String,
    pub structured: bool,
    pub present: bool,
    pub base: SettingsBase,
    pub branch_text: String,
    pub text: String,
    pub dirty: bool,
    pub form: Option<SettingsForm>,
    pub issues: Vec<SettingsIssue>,
    pub conflict: Option<SettingsConflict>,
    pub outcome: Option<SettingsOutcome>,
    pub template: Option<String>,
    pub readers: Vec<SettingsReader>,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(tag = "kind", rename_all = "camelCase")]
pub enum SettingsBase {
    Loading,
    Ready,
    Absent,
    Failed { error: FailureView },
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(tag = "kind", rename_all = "camelCase")]
pub enum SettingsForm {
    Ready { sections: Vec<SettingsSection> },
    Invalid { message: String },
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct SettingsReaderState {
    pub reader: SettingsReader,
    pub verdict: SettingsVerdict,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(tag = "kind", rename_all = "camelCase")]
pub enum SettingsVerdict {
    Pending,
    Pass,
    Rejected { count: u32 },
    Unreachable { error: FailureView },
    NoInput { error: FailureView },
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(tag = "kind", rename_all = "camelCase")]
pub enum SettingsGate {
    Clean,
    Checking,
    Pass,
    Saving,
    Blocked { reasons: Vec<SettingsBlock> },
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(tag = "kind", rename_all = "camelCase")]
pub enum SettingsBlock {
    Invalid { path: String },
    Conflict { path: String },
    Rejected { reader: SettingsReader },
    Unreachable { reader: SettingsReader },
    NoInput { reader: SettingsReader },
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(tag = "kind", rename_all = "camelCase")]
pub enum SettingsOutcome {
    Committed { commit: String, url: String },
    Conflict,
    Failed { error: FailureView },
    Skipped,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct SettingsConflict {
    pub dismissed: bool,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct SettingsSync {
    pub programs: Vec<SettingsProgramSync>,
    pub checkout: SettingsCheckout,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct SettingsProgramSync {
    pub program: SettingsProgram,
    pub state: SettingsSyncState,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub enum SettingsProgram {
    Council,
    Guardians,
    Meerkat,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(tag = "kind", rename_all = "camelCase")]
pub enum SettingsSyncState {
    Unknown,
    Same,
    Older { files: Vec<String> },
    Unreachable { error: FailureView },
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(tag = "kind", rename_all = "camelCase")]
pub enum SettingsCheckout {
    Unavailable,
    Available {
        behind: Option<u32>,
        op: SettingsCheckoutOp,
        error: Option<FailureView>,
        #[serde(rename = "pullError")]
        pull_error: Option<FailureView>,
    },
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub enum SettingsCheckoutOp {
    Idle,
    Checking,
    Pulling,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(tag = "kind", rename_all = "camelCase")]
pub enum SettingsEditError {
    Unloaded,
    Parse { message: String },
    Missing { path: String },
    Shape { path: String, found: String },
    Exists { path: String },
    NotStructured,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(tag = "kind", rename_all = "camelCase")]
pub enum SettingsSaveReport {
    Busy,
    NotReady,
    Done { outcomes: Vec<SettingsFileOutcome> },
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct SettingsFileOutcome {
    pub path: String,
    pub outcome: SettingsOutcome,
}

crate::js_out!(
    SettingsView,
    SettingsListing,
    SettingsCategory,
    SettingsFileEntry,
    SettingsFile,
    SettingsBase,
    SettingsForm,
    SettingsReaderState,
    SettingsVerdict,
    SettingsGate,
    SettingsBlock,
    SettingsOutcome,
    SettingsConflict,
    SettingsSync,
    SettingsProgramSync,
    SettingsProgram,
    SettingsSyncState,
    SettingsCheckout,
    SettingsCheckoutOp,
    SettingsEditError,
    SettingsSaveReport,
    SettingsFileOutcome
);

pub struct Inputs<'a> {
    pub repo: &'a str,
    pub branch: &'a str,
    pub listing: &'a Slot<Listing>,
    pub council: &'a Slot<Running>,
    pub guardians: &'a Slot<Running>,
    pub loaded: &'a [LoadedFile],
    pub older: BTreeSet<String>,
    pub readers: &'a Readers,
    pub checkout: bool,
}

impl<'a> Inputs<'a> {
    pub fn of(ready: &'a Ready, target: &Target) -> Self {
        Self {
            repo: ready.config.config_repo.repo.as_str(),
            branch: ready.config.config_repo.branch.as_str(),
            listing: &ready.store.listing,
            council: &ready.store.council.config,
            guardians: &ready.store.guardians.config,
            loaded: &ready.config.loaded,
            older: older_files(ready),
            readers: &ready.config.config_repo.readers,
            checkout: target.checkout().is_some(),
        }
    }
}

fn known<'s>(session: &'s Session, inputs: &Inputs<'s>) -> Option<&'s Listing> {
    session.listing().or_else(|| inputs.listing.data())
}

impl From<&Outcome> for SettingsOutcome {
    fn from(outcome: &Outcome) -> Self {
        match outcome {
            Outcome::Committed { commit, url, .. } => Self::Committed {
                commit: commit.clone(),
                url: url.clone(),
            },
            Outcome::Conflict => Self::Conflict,
            Outcome::Failed(failure) => Self::Failed { error: failure.into() },
            Outcome::Skipped => Self::Skipped,
        }
    }
}

impl From<&EditError> for SettingsEditError {
    fn from(error: &EditError) -> Self {
        match error {
            EditError::Parse(message) => Self::Parse {
                message: message.clone(),
            },
            EditError::Missing(path) => Self::Missing { path: path.to_string() },
            EditError::Shape { path, found } => Self::Shape {
                path: path.to_string(),
                found: found.clone(),
            },
            EditError::Exists { path } => Self::Exists { path: path.to_string() },
            EditError::NotStructured => Self::NotStructured,
        }
    }
}

impl From<EditRefused> for SettingsEditError {
    fn from(refused: EditRefused) -> Self {
        match refused {
            EditRefused::Unloaded => Self::Unloaded,
        }
    }
}

impl From<&Block> for SettingsBlock {
    fn from(block: &Block) -> Self {
        match block {
            Block::Invalid(path) => Self::Invalid { path: path.clone() },
            Block::Conflict(path) => Self::Conflict { path: path.clone() },
            Block::Rejected(reader) => Self::Rejected {
                reader: (*reader).into(),
            },
            Block::Unreachable(reader) => Self::Unreachable {
                reader: (*reader).into(),
            },
            Block::NoInput(reader) => Self::NoInput {
                reader: (*reader).into(),
            },
        }
    }
}

impl From<&Gate> for SettingsGate {
    fn from(gate: &Gate) -> Self {
        match gate {
            Gate::Clean => Self::Clean,
            Gate::Saving => Self::Saving,
            Gate::Checking => Self::Checking,
            Gate::Pass => Self::Pass,
            Gate::Blocked(blocks) => Self::Blocked {
                reasons: blocks.iter().map(Into::into).collect(),
            },
        }
    }
}

impl From<&Verdict> for SettingsVerdict {
    fn from(verdict: &Verdict) -> Self {
        match verdict {
            Verdict::Pass => Self::Pass,
            Verdict::Fail(violations) => Self::Rejected {
                count: u32::try_from(violations.len()).unwrap_or(u32::MAX),
            },
            Verdict::Unreachable(failure) => Self::Unreachable { error: failure.into() },
            Verdict::NoInput(failure) => Self::NoInput { error: failure.into() },
        }
    }
}

impl From<Version> for SettingsSyncState {
    fn from(version: Version) -> Self {
        match version {
            Version::Same => Self::Same,
            Version::Older(files) => Self::Older { files },
        }
    }
}

pub fn invalid(session: &Session) -> BTreeSet<String> {
    session
        .drafts()
        .into_iter()
        .filter(|(path, text)| match files::format_of(path) {
            Format::Text => false,
            format @ (Format::Yaml | Format::Json) => change::parse_doc(format, text).is_err(),
        })
        .map(|(path, _)| path)
        .collect()
}

pub fn issues(session: &Session) -> Vec<SettingsIssue> {
    session
        .verdicts()
        .unwrap_or_default()
        .iter()
        .flat_map(|(reader, verdict)| match verdict {
            Verdict::Fail(violations) => violations
                .iter()
                .filter(|violation| session.current_for(&violation.file))
                .map(|violation| SettingsIssue {
                    reader: (*reader).into(),
                    file: violation.file.clone(),
                    key: violation.key.clone(),
                    message: ProblemView::from(&violation.message),
                })
                .collect(),
            Verdict::Pass | Verdict::Unreachable(_) | Verdict::NoInput(_) => Vec::new(),
        })
        .collect()
}

fn by_file(issues: Vec<SettingsIssue>) -> BTreeMap<String, Vec<SettingsIssue>> {
    let mut out: BTreeMap<String, Vec<SettingsIssue>> = BTreeMap::new();
    for issue in issues {
        out.entry(issue.file.clone()).or_default().push(issue);
    }
    out
}

fn form_of(path: &str, text: Option<&str>, issues: Vec<SettingsIssue>) -> (Option<SettingsForm>, Vec<SettingsIssue>) {
    let Some(text) = text else {
        return (None, issues);
    };
    match files::format_of(path) {
        Format::Text => (None, issues),
        format @ (Format::Yaml | Format::Json) => match change::parse_doc(format, text) {
            Ok(doc) => {
                let mut sections = match files::spec_of(path) {
                    Some(spec) => form::build(&spec, &doc),
                    None => form::derive(&doc),
                };
                let rest = form::attach(&mut sections, issues);
                (Some(SettingsForm::Ready { sections }), rest)
            }
            Err(message) => (Some(SettingsForm::Invalid { message }), issues),
        },
    }
}

fn readers_of(readers: &Readers, path: &str) -> Vec<SettingsReader> {
    readers.of(path).into_iter().map(Into::into).collect()
}

fn verdict_of(session: &Session, reader: Reader) -> SettingsVerdict {
    if !session.current() || session.checking() {
        return SettingsVerdict::Pending;
    }
    session
        .verdicts()
        .unwrap_or_default()
        .iter()
        .find(|(each, _)| *each == reader)
        .map_or(SettingsVerdict::Pending, |(_, verdict)| verdict.into())
}

fn program_sync(slot: &Slot<Running>, listing: Option<&Listing>) -> SettingsSyncState {
    if let Some(error) = &slot.meta.error {
        return SettingsSyncState::Unreachable { error: error.into() };
    }
    match (slot.data(), listing) {
        (Some(running), Some(listing)) => configrepo::compare(
            running.files.iter().map(|file| (file.path.as_str(), file.sha.as_str())),
            listing,
        )
        .into(),
        (None, _) | (_, None) => SettingsSyncState::Unknown,
    }
}

fn sync(session: &Session, inputs: &Inputs<'_>) -> SettingsSync {
    let listing = inputs.listing.data();
    let meerkat = match listing {
        Some(listing) => configrepo::compare(
            inputs.loaded.iter().map(|file| (file.file.as_str(), file.sha.as_str())),
            listing,
        )
        .into(),
        None => SettingsSyncState::Unknown,
    };
    let checkout = if inputs.checkout {
        let state = session.checkout();
        SettingsCheckout::Available {
            behind: state.behind,
            op: match state.op {
                CheckoutOp::Idle => SettingsCheckoutOp::Idle,
                CheckoutOp::Checking(_) => SettingsCheckoutOp::Checking,
                CheckoutOp::Pulling(_) => SettingsCheckoutOp::Pulling,
            },
            error: state.error.map(Into::into),
            pull_error: state.pull_error.map(Into::into),
        }
    } else {
        SettingsCheckout::Unavailable
    };
    SettingsSync {
        programs: vec![
            SettingsProgramSync {
                program: SettingsProgram::Council,
                state: program_sync(inputs.council, listing),
            },
            SettingsProgramSync {
                program: SettingsProgram::Guardians,
                state: program_sync(inputs.guardians, listing),
            },
            SettingsProgramSync {
                program: SettingsProgram::Meerkat,
                state: meerkat,
            },
        ],
        checkout,
    }
}

fn count(n: usize) -> u32 {
    u32::try_from(n).unwrap_or(u32::MAX)
}

pub fn settings(session: &Session, inputs: &Inputs<'_>) -> SettingsView {
    let grouped = by_file(issues(session));
    let invalid = invalid(session);
    let listing = known(session, inputs);
    let mut summary = Vec::new();
    for (path, list) in &grouped {
        match files::category_of(path) {
            SettingsCategoryId::Other => summary.extend(list.iter().cloned()),
            SettingsCategoryId::Console
            | SettingsCategoryId::Repos
            | SettingsCategoryId::Council
            | SettingsCategoryId::Guardians
            | SettingsCategoryId::Delivery
            | SettingsCategoryId::Appearance => {
                let (_, rest) = form_of(path, session.text(path), list.clone());
                summary.extend(rest);
            }
        }
    }
    let entry = |path: String| {
        let errors = grouped.get(&path).map_or(0, Vec::len)
            + usize::from(invalid.contains(&path))
            + usize::from(session.conflict(&path).is_some());
        SettingsFileEntry {
            present: listing.is_some_and(|listing| listing.sha_of(&path).is_some()),
            dirty: session.draft(&path).is_some(),
            errors: count(errors),
            conflict: session.conflict(&path).is_some(),
            older: inputs.older.contains(&path),
            outcome: session.outcome(&path).map(|recorded| (&recorded.outcome).into()),
            path,
        }
    };
    let category = |id: SettingsCategoryId, paths: Vec<String>| {
        let files: Vec<SettingsFileEntry> = paths.into_iter().map(&entry).collect();
        SettingsCategory {
            id,
            dirty: count(files.iter().filter(|file| file.dirty).count()),
            errors: files.iter().map(|file| file.errors).sum(),
            older: files.iter().any(|file| file.older),
            files,
        }
    };
    let mut others: Vec<String> = listing
        .map(|listing| {
            listing
                .files
                .iter()
                .map(|file| file.path.clone())
                .filter(|path| files::category_of(path) == SettingsCategoryId::Other)
                .collect()
        })
        .unwrap_or_default();
    others.sort();
    others.dedup();
    let mut categories: Vec<SettingsCategory> = CATEGORIES
        .iter()
        .map(|(id, paths)| category(*id, paths.iter().map(|path| (*path).to_owned()).collect()))
        .collect();
    categories.push(category(SettingsCategoryId::Other, others));
    let mut readers: Vec<Reader> = session
        .drafts()
        .keys()
        .flat_map(|path| inputs.readers.of(path))
        .collect();
    readers.sort();
    readers.dedup();
    SettingsView {
        repo: inputs.repo.to_owned(),
        branch: inputs.branch.to_owned(),
        head: session.listing().map(|listing| listing.head.clone()),
        moved: match (session.listing(), inputs.listing.data()) {
            (Some(pinned), Some(store)) => pinned.head != store.head,
            (None, _) | (_, None) => false,
        },
        listing: match (session.listing(), &inputs.listing.meta.error) {
            (Some(_), _) => SettingsListing::Ready,
            (None, Some(error)) => SettingsListing::Failed { error: error.into() },
            (None, None) => SettingsListing::Loading,
        },
        categories,
        gate: (&session.gate(&invalid)).into(),
        readers: readers
            .into_iter()
            .map(|reader| SettingsReaderState {
                reader: reader.into(),
                verdict: verdict_of(session, reader),
            })
            .collect(),
        summary,
        sync: sync(session, inputs),
        drafts: count(session.drafts().len()),
    }
}

pub fn file(session: &Session, inputs: &Inputs<'_>, path: &str) -> SettingsFile {
    let mine = issues(session)
        .into_iter()
        .filter(|issue| issue.file == path)
        .collect();
    let text = session.text(path);
    let (form, issues) = form_of(path, text, mine);
    let (base, branch_text) = match session.base_text(path) {
        BaseText::Unknown | BaseText::Loading => (SettingsBase::Loading, String::new()),
        BaseText::Absent => (SettingsBase::Absent, String::new()),
        BaseText::Ready(text) => (SettingsBase::Ready, text.to_owned()),
        BaseText::Failed(failure) => (SettingsBase::Failed { error: failure.into() }, String::new()),
    };
    SettingsFile {
        path: path.to_owned(),
        category: files::category_of(path),
        language: files::language_of(path).to_owned(),
        structured: match files::format_of(path) {
            Format::Text => false,
            Format::Yaml | Format::Json => true,
        },
        present: known(session, inputs).is_some_and(|listing| listing.sha_of(path).is_some()),
        base,
        branch_text,
        text: text.unwrap_or_default().to_owned(),
        dirty: session.draft(path).is_some(),
        form,
        issues,
        conflict: session
            .conflict(path)
            .map(|conflict| SettingsConflict {
                dismissed: conflict.dismissed,
            }),
        outcome: session.outcome(path).map(|recorded| (&recorded.outcome).into()),
        template: files::template_of(path).map(str::to_owned),
        readers: readers_of(inputs.readers, path),
    }
}

pub fn edited(session: &Session, path: &str, edit: &SettingsEdit) -> Result<String, SettingsEditError> {
    let text = session.text(path).ok_or(SettingsEditError::Unloaded)?;
    let format = files::format_of(path);
    let doc = match format {
        Format::Text => return Err(SettingsEditError::NotStructured),
        Format::Yaml | Format::Json => change::parse_doc(format, text).map_err(|message| SettingsEditError::Parse { message })?,
    };
    let spec = files::spec_of(path);
    let change = form::change_of(spec.as_ref(), &doc, edit).map_err(|error| SettingsEditError::from(&error))?;
    let applied = change::apply(format, text, &change).map_err(|error| SettingsEditError::from(&error))?;
    match form::excluded_by(spec.as_ref(), &doc, edit) {
        Some(remove) => change::apply(format, &applied.text, &remove)
            .map(|applied| applied.text)
            .map_err(|error| SettingsEditError::from(&error)),
        None => Ok(applied.text),
    }
}

pub fn apply_edit(session: &mut Session, path: &str, edit: &SettingsEdit) -> Option<SettingsEditError> {
    match edited(session, path, edit) {
        Ok(text) => apply_text(session, path, text),
        Err(error) => Some(error),
    }
}

pub fn apply_text(session: &mut Session, path: &str, text: String) -> Option<SettingsEditError> {
    session.edit(path, text).err().map(Into::into)
}

#[cfg(test)]
mod tests {
    use base64::{Engine, engine::general_purpose::STANDARD};
    use serde::Deserialize;

    use super::*;
    use crate::{
        config::schema::Meerkat,
        configrepo::{FileSha, Violation},
        console::{Loaded, Meta},
        failure::Failure,
        settings::form::{SettingsControl, SettingsField, SettingsScalar},
    };

    const COUNCIL: &str = "council/council.yaml";
    const MEERKAT: &str = "meerkat/meerkat.yaml";
    const DELIVERY: &str = "dispatch/delivery.yaml";

    #[derive(Deserialize)]
    struct Tree {
        tree: Vec<Entry>,
    }

    #[derive(Deserialize)]
    struct Entry {
        path: String,
        #[serde(rename = "type")]
        kind: String,
        sha: String,
    }

    #[derive(Deserialize)]
    struct Blob {
        content: String,
    }

    #[derive(Deserialize)]
    struct Answer {
        errors: Vec<Violation>,
    }

    fn listing() -> Listing {
        let tree: Tree = serde_json::from_str(include_str!("../../tests/fixtures/settings/tree.json")).unwrap();
        Listing {
            head: "h1".to_owned(),
            files: tree
                .tree
                .into_iter()
                .filter(|entry| entry.kind == "blob")
                .map(|entry| FileSha {
                    path: entry.path,
                    sha: entry.sha,
                })
                .collect(),
        }
    }

    fn blobs() -> BTreeMap<String, String> {
        let blobs: BTreeMap<String, Blob> =
            serde_json::from_str(include_str!("../../tests/fixtures/settings/blobs.json")).unwrap();
        blobs
            .into_iter()
            .map(|(sha, blob)| {
                let packed: String = blob.content.split_whitespace().collect();
                (sha, String::from_utf8(STANDARD.decode(packed).unwrap()).unwrap())
            })
            .collect()
    }

    fn session() -> Session {
        let listing = listing();
        let blobs = blobs();
        let mut session = Session::new();
        session.adopt(listing.clone());
        for file in &listing.files {
            if let Some(ticket) = session.begin_open(&file.path) {
                assert!(session.finish_open(ticket, Ok(blobs[&file.sha].clone())));
            }
        }
        session
    }

    struct World {
        listing: Slot<Listing>,
        council: Slot<Running>,
        guardians: Slot<Running>,
        loaded: Vec<LoadedFile>,
        readers: Readers,
    }

    impl World {
        fn new() -> Self {
            let listing = listing();
            let meerkat: Meerkat = serde_yaml_ng::from_str(&blobs()[listing.sha_of(MEERKAT).unwrap()]).unwrap();
            Self {
                listing: Slot {
                    value: Some(Loaded { data: listing, at: 0.0 }),
                    meta: Meta::default(),
                },
                council: Slot::default(),
                guardians: Slot::default(),
                loaded: Vec::new(),
                readers: meerkat.config.readers,
            }
        }

        fn inputs(&self) -> Inputs<'_> {
            Inputs {
                repo: "mouriya-s-lab/meerkat-e2e-agenda",
                branch: "main",
                listing: &self.listing,
                council: &self.council,
                guardians: &self.guardians,
                loaded: &self.loaded,
                older: BTreeSet::new(),
                readers: &self.readers,
                checkout: false,
            }
        }
    }

    fn fields(form: &Option<SettingsForm>) -> Vec<&SettingsField> {
        fn walk<'a>(field: &'a SettingsField, out: &mut Vec<&'a SettingsField>) {
            out.push(field);
            match &field.control {
                SettingsControl::Group { fields } => fields.iter().for_each(|child| walk(child, out)),
                SettingsControl::Table { rows, .. } => rows.iter().flat_map(|row| &row.cells).for_each(|child| walk(child, out)),
                SettingsControl::Cards { items, .. } => items.iter().flat_map(|card| &card.fields).for_each(|child| walk(child, out)),
                SettingsControl::Swatches { rows } => rows.iter().for_each(|row| {
                    walk(&row.light, out);
                    walk(&row.dark, out);
                }),
                SettingsControl::Toggle { .. }
                | SettingsControl::Number { .. }
                | SettingsControl::Text { .. }
                | SettingsControl::Multiline { .. }
                | SettingsControl::Select { .. }
                | SettingsControl::Chips { .. }
                | SettingsControl::Flags { .. }
                | SettingsControl::Color { .. }
                | SettingsControl::Key { .. }
                | SettingsControl::Unsupported { .. } => {}
            }
        }
        let mut out = Vec::new();
        match form {
            Some(SettingsForm::Ready { sections }) => {
                for section in sections {
                    for field in &section.fields {
                        walk(field, &mut out);
                    }
                }
            }
            Some(SettingsForm::Invalid { .. }) | None => {}
        }
        out
    }

    fn field<'a>(form: &'a Option<SettingsForm>, path: &str) -> &'a SettingsField {
        fields(form)
            .into_iter()
            .find(|field| field.path == path)
            .unwrap_or_else(|| panic!("no field {path}"))
    }

    fn set_number(path: &str, value: f64) -> SettingsEdit {
        SettingsEdit::Set {
            path: path.to_owned(),
            value: SettingsScalar::Number { value },
        }
    }

    fn council_fail() -> Verdict {
        let answer: Answer =
            serde_json::from_str(include_str!("../../tests/fixtures/settings/check-council-fail.json")).unwrap();
        Verdict::Fail(answer.errors)
    }

    #[test]
    fn a_reader_error_lands_under_its_field_and_the_rest_in_the_file_issues() {
        let world = World::new();
        let mut session = session();
        assert_eq!(apply_edit(&mut session, COUNCIL, &set_number("maxConcurrentPanels", 0.0)), None);
        assert!(session.draft(COUNCIL).unwrap().text.contains("maxConcurrentPanels: 0\n"));
        let ticket = session.begin_check().unwrap();
        assert!(session.finish_check(ticket.seq, vec![(Reader::Council, council_fail())]));

        let shown = file(&session, &world.inputs(), COUNCIL);
        assert!(shown.dirty);
        let panels = field(&shown.form, "maxConcurrentPanels");
        assert_eq!(panels.issues.len(), 1);
        assert_eq!(panels.issues[0].reader, SettingsReader::Council);
        assert_eq!(
            panels.issues[0].message,
            ProblemView::Said {
                text: "must be a positive integer".to_owned()
            }
        );
        assert_eq!(shown.issues.len(), 1);
        assert_eq!(shown.issues[0].key, "");
        assert_eq!(shown.readers, vec![SettingsReader::Council]);

        let view = settings(&session, &world.inputs());
        assert_eq!(view.summary.len(), 1);
        assert_eq!(view.summary[0].key, "");
        assert_eq!(
            view.gate,
            SettingsGate::Blocked {
                reasons: vec![SettingsBlock::Rejected {
                    reader: SettingsReader::Council
                }]
            }
        );
        assert_eq!(
            view.readers,
            vec![SettingsReaderState {
                reader: SettingsReader::Council,
                verdict: SettingsVerdict::Rejected { count: 2 }
            }]
        );
        let council = view
            .categories
            .iter()
            .find(|category| category.id == SettingsCategoryId::Council)
            .unwrap();
        assert_eq!((council.dirty, council.errors), (1, 2));

        assert_eq!(apply_edit(&mut session, COUNCIL, &set_number("maxConcurrentPanels", 3.0)), None);
        let shown = file(&session, &world.inputs(), COUNCIL);
        assert!(field(&shown.form, "maxConcurrentPanels").issues.is_empty());
        assert!(shown.issues.is_empty());
        let view = settings(&session, &world.inputs());
        assert!(view.summary.is_empty());
        assert_eq!(view.gate, SettingsGate::Checking);
        assert_eq!(view.readers[0].verdict, SettingsVerdict::Pending);
    }

    #[test]
    fn a_broken_yaml_draft_shows_an_invalid_form_and_blocks_the_gate() {
        let world = World::new();
        let mut session = session();
        assert_eq!(apply_text(&mut session, COUNCIL, "agenda: [\n".to_owned()), None);
        let shown = file(&session, &world.inputs(), COUNCIL);
        assert!(matches!(shown.form, Some(SettingsForm::Invalid { .. })));
        assert!(matches!(
            apply_edit(&mut session, COUNCIL, &set_number("maxConcurrentPanels", 1.0)),
            Some(SettingsEditError::Parse { .. })
        ));
        let view = settings(&session, &world.inputs());
        assert_eq!(
            view.gate,
            SettingsGate::Blocked {
                reasons: vec![SettingsBlock::Invalid {
                    path: COUNCIL.to_owned()
                }]
            }
        );
        let entry = view
            .categories
            .iter()
            .flat_map(|category| &category.files)
            .find(|entry| entry.path == COUNCIL)
            .unwrap();
        assert_eq!(entry.errors, 1);
    }

    #[test]
    fn raw_text_flows_back_to_the_form() {
        let world = World::new();
        let mut session = session();
        let original = session.text(MEERKAT).unwrap().to_owned();
        assert!(original.contains("refreshSeconds: 1\n"));
        let raw = original.replace("refreshSeconds: 1\n", "refreshSeconds: 45\n");
        assert_eq!(apply_text(&mut session, MEERKAT, raw.clone()), None);
        let shown = file(&session, &world.inputs(), MEERKAT);
        assert_eq!(shown.text, raw);
        assert_eq!(shown.branch_text, original);
        assert!(matches!(
            field(&shown.form, "refreshSeconds").control,
            SettingsControl::Number { value: Some(value), .. } if value == 45.0
        ));
        assert_eq!(apply_edit(&mut session, MEERKAT, &set_number("refreshSeconds", 1.0)), None);
        assert!(session.draft(MEERKAT).is_none());
    }

    #[test]
    fn categories_list_other_files_and_an_absent_delivery_file() {
        let world = World::new();
        let session = session();
        let view = settings(&session, &world.inputs());
        let ids: Vec<SettingsCategoryId> = view.categories.iter().map(|category| category.id).collect();
        assert_eq!(
            ids,
            vec![
                SettingsCategoryId::Console,
                SettingsCategoryId::Repos,
                SettingsCategoryId::Council,
                SettingsCategoryId::Guardians,
                SettingsCategoryId::Delivery,
                SettingsCategoryId::Appearance,
                SettingsCategoryId::Other
            ]
        );
        let delivery = &view.categories[4].files;
        assert_eq!(delivery.len(), 1);
        assert_eq!(delivery[0].path, DELIVERY);
        assert!(!delivery[0].present);
        let others: Vec<&str> = view.categories[6].files.iter().map(|entry| entry.path.as_str()).collect();
        assert_eq!(
            others,
            vec![
                "README.md",
                "council/omp/config.yml",
                "council/omp/prompts/Argon.md",
                "council/omp/prompts/ClaudeHigh.md",
                "council/omp/prompts/Coordination.md",
                "council/omp/prompts/LeadMentor.md",
                "guardians/omp/config.yml",
                "guardians/omp/prompts/product-opus.md"
            ]
        );
        assert!(view.categories[0].files[0].present);
        assert_eq!(view.gate, SettingsGate::Clean);
        assert_eq!(view.listing, SettingsListing::Ready);
        assert_eq!(view.head.as_deref(), Some("h1"));
        let absent = file(&session, &world.inputs(), DELIVERY);
        assert_eq!(absent.base, SettingsBase::Absent);
        assert!(!absent.present);
        assert_eq!(absent.template, None);
        let readme = file(&session, &world.inputs(), "README.md");
        assert!(!readme.structured);
        assert_eq!(readme.form, None);
        assert_eq!(readme.language, "markdown");
        assert_eq!(
            apply_edit(&mut session.clone(), "README.md", &set_number("x", 1.0)),
            Some(SettingsEditError::NotStructured)
        );
    }

    #[test]
    fn sync_compares_what_each_program_runs_with_the_branch() {
        let mut world = World::new();
        let listing = listing();
        world.council = Slot {
            value: Some(Loaded {
                data: Running {
                    loaded_at: "2026-11-07T10:00:00Z".to_owned(),
                    files: vec![FileSha {
                        path: COUNCIL.to_owned(),
                        sha: listing.sha_of(COUNCIL).unwrap().to_owned(),
                    }],
                },
                at: 0.0,
            }),
            meta: Meta::default(),
        };
        world.guardians.meta.error = Some(Failure::Said("connection refused".to_owned()));
        world.loaded = vec![LoadedFile {
            file: MEERKAT.to_owned(),
            sha: "0000".to_owned(),
        }];
        let mut session = session();
        session.adopt(Listing {
            head: "h2".to_owned(),
            files: listing.files.clone(),
        });
        let view = settings(&session, &world.inputs());
        assert!(view.moved);
        assert_eq!(view.sync.programs[0].state, SettingsSyncState::Same);
        assert_eq!(
            view.sync.programs[1].state,
            SettingsSyncState::Unreachable {
                error: FailureView::Said {
                    text: "connection refused".to_owned()
                }
            }
        );
        assert_eq!(
            view.sync.programs[2].state,
            SettingsSyncState::Older {
                files: vec![MEERKAT.to_owned()]
            }
        );
        assert_eq!(view.sync.checkout, SettingsCheckout::Unavailable);
    }
}
