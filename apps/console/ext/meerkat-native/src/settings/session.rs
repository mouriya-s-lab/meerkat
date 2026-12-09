use std::collections::{BTreeMap, BTreeSet};

use crate::{
    config::Reader,
    configrepo::{Drafts, FileSha, Listing, Outcome, Verdict},
    failure::Failure,
};

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Draft {
    pub text: String,
    pub revision: u64,
    pub base: Option<String>,
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub enum OpenState {
    Loading,
    Failed(Failure),
}

#[derive(Debug, Clone, PartialEq, Eq)]
struct Open {
    generation: u64,
    sha: String,
    state: OpenState,
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct OpenTicket {
    pub path: String,
    pub sha: String,
    pub generation: u64,
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct CheckTicket {
    pub seq: u64,
    pub listing: Listing,
    pub drafts: Drafts,
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct SaveTicket {
    pub attempt: u64,
    pub listing: Listing,
    pub drafts: Drafts,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Refused {
    Busy,
    NotReady,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Adopted {
    Adopted,
    Busy,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum EditRefused {
    Unloaded,
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Recorded {
    pub attempt: u64,
    pub revision: u64,
    pub outcome: Outcome,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub struct Conflict {
    pub dismissed: bool,
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub enum Gate {
    Clean,
    Saving,
    Checking,
    Pass,
    Blocked(Vec<Block>),
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub enum Block {
    Invalid(String),
    Conflict(String),
    Rejected(Reader),
    Unreachable(Reader),
    NoInput(Reader),
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum CheckoutOp {
    Idle,
    Checking(u64),
    Pulling(u64),
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum BaseText<'a> {
    Unknown,
    Absent,
    Loading,
    Ready(&'a str),
    Failed(&'a Failure),
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub struct CheckoutState<'a> {
    pub op: CheckoutOp,
    pub behind: Option<u32>,
    pub error: Option<&'a Failure>,
    pub pull_error: Option<&'a Failure>,
}

#[derive(Debug, Clone, PartialEq, Eq)]
struct Begun {
    seq: u64,
    head: String,
    revisions: BTreeMap<String, u64>,
}

#[derive(Debug, Clone, PartialEq, Eq)]
struct Checked {
    head: String,
    revisions: BTreeMap<String, u64>,
    verdicts: Vec<(Reader, Verdict)>,
}

#[derive(Debug, Clone, PartialEq, Eq)]
struct Submitted {
    revision: u64,
    text: String,
}

#[derive(Debug, Clone, PartialEq, Eq)]
enum Save {
    Idle,
    Saving {
        attempt: u64,
        submitted: BTreeMap<String, Submitted>,
    },
}

#[derive(Debug, Clone, PartialEq, Eq)]
struct Checkout {
    seq: u64,
    op: CheckoutOp,
    behind: Option<u32>,
    error: Option<Failure>,
    pull_error: Option<Failure>,
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Session {
    listing: Option<Listing>,
    blobs: BTreeMap<String, String>,
    opens: BTreeMap<String, Open>,
    generation: u64,
    drafts: BTreeMap<String, Draft>,
    revision: u64,
    check_seq: u64,
    running: Option<Begun>,
    last: Option<Checked>,
    attempt: u64,
    save: Save,
    outcomes: BTreeMap<String, Recorded>,
    conflicts: BTreeMap<String, Conflict>,
    checkout: Checkout,
}

impl Default for Session {
    fn default() -> Self {
        Self::new()
    }
}

impl Session {
    pub fn new() -> Self {
        Self {
            listing: None,
            blobs: BTreeMap::new(),
            opens: BTreeMap::new(),
            generation: 0,
            drafts: BTreeMap::new(),
            revision: 0,
            check_seq: 0,
            running: None,
            last: None,
            attempt: 0,
            save: Save::Idle,
            outcomes: BTreeMap::new(),
            conflicts: BTreeMap::new(),
            checkout: Checkout {
                seq: 0,
                op: CheckoutOp::Idle,
                behind: None,
                error: None,
                pull_error: None,
            },
        }
    }

    pub fn listing(&self) -> Option<&Listing> {
        self.listing.as_ref()
    }

    pub fn adopt(&mut self, listing: Listing) -> Adopted {
        if self.saving() {
            return Adopted::Busy;
        }
        for (path, draft) in &self.drafts {
            if draft.base.as_deref() != listing.sha_of(path) {
                self.conflicts
                    .entry(path.clone())
                    .or_insert(Conflict { dismissed: false });
            }
        }
        self.listing = Some(listing);
        Adopted::Adopted
    }

    fn base_ref(&self, path: &str) -> Option<Option<&str>> {
        match self.drafts.get(path) {
            Some(draft) => Some(draft.base.as_deref()),
            None => self.listing.as_ref().map(|listing| listing.sha_of(path)),
        }
    }

    pub fn base_sha(&self, path: &str) -> Option<String> {
        self.base_ref(path).flatten().map(str::to_owned)
    }

    pub fn base_text(&self, path: &str) -> BaseText<'_> {
        let sha = match self.base_ref(path) {
            None => return BaseText::Unknown,
            Some(None) => return BaseText::Absent,
            Some(Some(sha)) => sha,
        };
        if let Some(text) = self.blobs.get(sha) {
            return BaseText::Ready(text);
        }
        match self.opens.get(path) {
            Some(open) if open.sha == sha => match &open.state {
                OpenState::Loading => BaseText::Loading,
                OpenState::Failed(failure) => BaseText::Failed(failure),
            },
            Some(_) | None => BaseText::Unknown,
        }
    }

    pub fn text(&self, path: &str) -> Option<&str> {
        if let Some(draft) = self.drafts.get(path) {
            return Some(&draft.text);
        }
        match self.base_text(path) {
            BaseText::Ready(text) => Some(text),
            BaseText::Absent => Some(""),
            BaseText::Unknown | BaseText::Loading | BaseText::Failed(_) => None,
        }
    }

    pub fn begin_open(&mut self, path: &str) -> Option<OpenTicket> {
        let sha = self.base_ref(path)??.to_owned();
        if self.blobs.contains_key(&sha) {
            return None;
        }
        let loading = self
            .opens
            .get(path)
            .is_some_and(|open| open.sha == sha && open.state == OpenState::Loading);
        if loading {
            return None;
        }
        self.generation += 1;
        self.opens.insert(
            path.to_owned(),
            Open {
                generation: self.generation,
                sha: sha.clone(),
                state: OpenState::Loading,
            },
        );
        Some(OpenTicket {
            path: path.to_owned(),
            sha,
            generation: self.generation,
        })
    }

    pub fn finish_open(&mut self, ticket: OpenTicket, result: Result<String, Failure>) -> bool {
        let latest = self
            .opens
            .get(&ticket.path)
            .is_some_and(|open| open.generation == ticket.generation);
        if !latest {
            return false;
        }
        match result {
            Ok(text) => {
                self.opens.remove(&ticket.path);
                self.blobs.insert(ticket.sha.clone(), text);
                let settled: Vec<String> = self
                    .drafts
                    .iter()
                    .filter(|(_, draft)| draft.base.as_deref() == Some(ticket.sha.as_str()))
                    .map(|(path, _)| path.clone())
                    .collect();
                for path in settled {
                    self.settle(&path);
                }
            }
            Err(failure) => {
                if let Some(open) = self.opens.get_mut(&ticket.path) {
                    open.state = OpenState::Failed(failure);
                }
            }
        }
        true
    }

    fn settle(&mut self, path: &str) {
        let clean = self.drafts.get(path).is_some_and(|draft| match &draft.base {
            Some(sha) => self.blobs.get(sha).is_some_and(|text| *text == draft.text),
            None => draft.text.is_empty(),
        });
        if clean {
            self.drafts.remove(path);
            self.conflicts.remove(path);
        }
    }

    pub fn edit(&mut self, path: &str, text: String) -> Result<(), EditRefused> {
        let same = match self.base_text(path) {
            BaseText::Ready(base) => base == text,
            BaseText::Absent => text.is_empty(),
            BaseText::Unknown | BaseText::Loading | BaseText::Failed(_) => return Err(EditRefused::Unloaded),
        };
        if same {
            self.drafts.remove(path);
            self.conflicts.remove(path);
            return Ok(());
        }
        self.revision += 1;
        let base = self.base_sha(path);
        self.drafts.insert(
            path.to_owned(),
            Draft {
                text,
                revision: self.revision,
                base,
            },
        );
        Ok(())
    }

    pub fn discard(&mut self, path: &str) {
        self.drafts.remove(path);
        self.conflicts.remove(path);
        self.outcomes.remove(path);
    }

    pub fn drafts(&self) -> Drafts {
        self.drafts
            .iter()
            .map(|(path, draft)| (path.clone(), draft.text.clone()))
            .collect()
    }

    pub fn draft(&self, path: &str) -> Option<&Draft> {
        self.drafts.get(path)
    }

    fn revisions(&self) -> BTreeMap<String, u64> {
        self.drafts
            .iter()
            .map(|(path, draft)| (path.clone(), draft.revision))
            .collect()
    }

    pub fn begin_check(&mut self) -> Option<CheckTicket> {
        let listing = self.listing.clone()?;
        if self.drafts.is_empty() {
            return None;
        }
        self.check_seq += 1;
        self.running = Some(Begun {
            seq: self.check_seq,
            head: listing.head.clone(),
            revisions: self.revisions(),
        });
        Some(CheckTicket {
            seq: self.check_seq,
            listing,
            drafts: self.drafts(),
        })
    }

    pub fn finish_check(&mut self, seq: u64, verdicts: Vec<(Reader, Verdict)>) -> bool {
        match self.running.take() {
            Some(begun) if begun.seq == seq => {
                self.last = Some(Checked {
                    head: begun.head,
                    revisions: begun.revisions,
                    verdicts,
                });
                true
            }
            other => {
                self.running = other;
                false
            }
        }
    }

    pub fn verdicts(&self) -> Option<&[(Reader, Verdict)]> {
        self.last.as_ref().map(|last| last.verdicts.as_slice())
    }

    pub fn checking(&self) -> bool {
        self.running.is_some()
    }

    pub fn current(&self) -> bool {
        match (&self.last, &self.listing) {
            (Some(last), Some(listing)) => last.head == listing.head && last.revisions == self.revisions(),
            (None, _) | (_, None) => false,
        }
    }

    pub fn current_for(&self, path: &str) -> bool {
        match (&self.last, &self.listing) {
            (Some(last), Some(listing)) => {
                last.head == listing.head
                    && last.revisions.get(path) == self.drafts.get(path).map(|draft| &draft.revision)
            }
            (None, _) | (_, None) => false,
        }
    }

    pub fn gate(&self, invalid: &BTreeSet<String>) -> Gate {
        if self.saving() {
            return Gate::Saving;
        }
        if self.drafts.is_empty() {
            return Gate::Clean;
        }
        let local: Vec<Block> = invalid
            .iter()
            .filter(|path| self.drafts.contains_key(path.as_str()))
            .map(|path| Block::Invalid(path.clone()))
            .chain(self.conflicts.keys().map(|path| Block::Conflict(path.clone())))
            .collect();
        if !local.is_empty() {
            return Gate::Blocked(local);
        }
        if self.checking() || !self.current() {
            return Gate::Checking;
        }
        let blocks: Vec<Block> = self
            .verdicts()
            .unwrap_or_default()
            .iter()
            .filter_map(|(reader, verdict)| match verdict {
                Verdict::Pass => None,
                Verdict::Fail(_) => Some(Block::Rejected(*reader)),
                Verdict::Unreachable(_) => Some(Block::Unreachable(*reader)),
                Verdict::NoInput(_) => Some(Block::NoInput(*reader)),
            })
            .collect();
        if blocks.is_empty() {
            Gate::Pass
        } else {
            Gate::Blocked(blocks)
        }
    }

    pub fn begin_save(&mut self, invalid: &BTreeSet<String>) -> Result<SaveTicket, Refused> {
        if self.saving() {
            return Err(Refused::Busy);
        }
        if self.gate(invalid) != Gate::Pass {
            return Err(Refused::NotReady);
        }
        let listing = self.listing.clone().ok_or(Refused::NotReady)?;
        self.attempt += 1;
        let submitted = self
            .drafts
            .iter()
            .map(|(path, draft)| {
                (
                    path.clone(),
                    Submitted {
                        revision: draft.revision,
                        text: draft.text.clone(),
                    },
                )
            })
            .collect();
        self.save = Save::Saving {
            attempt: self.attempt,
            submitted,
        };
        Ok(SaveTicket {
            attempt: self.attempt,
            listing,
            drafts: self.drafts(),
        })
    }

    pub fn finish_save(&mut self, attempt: u64, outcomes: BTreeMap<String, Outcome>) -> bool {
        let submitted = match &self.save {
            Save::Saving { attempt: running, .. } if *running == attempt => {
                match std::mem::replace(&mut self.save, Save::Idle) {
                    Save::Saving { submitted, .. } => submitted,
                    Save::Idle => return false,
                }
            }
            Save::Saving { .. } | Save::Idle => return false,
        };
        let mut head = None;
        for (path, outcome) in outcomes {
            let Some(sent) = submitted.get(&path) else {
                continue;
            };
            match &outcome {
                Outcome::Committed { commit, blob, .. } => {
                    self.blobs.insert(blob.clone(), sent.text.clone());
                    self.pin(&path, blob);
                    head = Some(commit.clone());
                    self.conflicts.remove(&path);
                    let newer = self
                        .drafts
                        .get(&path)
                        .map(|draft| draft.revision != sent.revision && draft.text != sent.text);
                    match newer {
                        Some(true) => {
                            if let Some(draft) = self.drafts.get_mut(&path) {
                                draft.base = Some(blob.clone());
                            }
                        }
                        Some(false) => {
                            self.drafts.remove(&path);
                        }
                        None => {}
                    }
                }
                Outcome::Conflict => {
                    if self.drafts.contains_key(&path) {
                        self.conflicts.insert(path.clone(), Conflict { dismissed: false });
                    }
                }
                Outcome::Failed(_) | Outcome::Skipped => {}
            }
            self.outcomes.insert(
                path,
                Recorded {
                    attempt,
                    revision: sent.revision,
                    outcome,
                },
            );
        }
        if let (Some(head), Some(listing)) = (head, self.listing.as_mut()) {
            listing.head = head;
        }
        true
    }

    fn pin(&mut self, path: &str, sha: &str) {
        let Some(listing) = self.listing.as_mut() else {
            return;
        };
        match listing.files.iter_mut().find(|file| file.path == path) {
            Some(file) => file.sha = sha.to_owned(),
            None => listing.files.push(FileSha {
                path: path.to_owned(),
                sha: sha.to_owned(),
            }),
        }
    }

    pub fn saving(&self) -> bool {
        match self.save {
            Save::Saving { .. } => true,
            Save::Idle => false,
        }
    }

    pub fn outcome(&self, path: &str) -> Option<&Recorded> {
        let recorded = self.outcomes.get(path)?;
        let visible = match &recorded.outcome {
            Outcome::Committed { .. } => true,
            Outcome::Conflict | Outcome::Failed(_) | Outcome::Skipped => self
                .drafts
                .get(path)
                .is_some_and(|draft| draft.revision == recorded.revision),
        };
        visible.then_some(recorded)
    }

    pub fn conflict(&self, path: &str) -> Option<&Conflict> {
        self.conflicts.get(path)
    }

    pub fn reload(&mut self, path: &str) -> bool {
        if !self.conflicts.contains_key(path) {
            return false;
        }
        let sha = self
            .listing
            .as_ref()
            .and_then(|listing| listing.sha_of(path))
            .map(str::to_owned);
        self.conflicts.remove(path);
        let Some(draft) = self.drafts.get_mut(path) else {
            return false;
        };
        draft.base = sha;
        let stale = self.outcomes.get(path).is_some_and(|recorded| match recorded.outcome {
            Outcome::Committed { .. } => false,
            Outcome::Conflict | Outcome::Failed(_) | Outcome::Skipped => true,
        });
        if stale {
            self.outcomes.remove(path);
        }
        self.settle(path);
        true
    }

    pub fn keep_draft(&mut self, path: &str) {
        if let Some(conflict) = self.conflicts.get_mut(path) {
            conflict.dismissed = true;
        }
    }

    pub fn begin_behind(&mut self) -> Option<u64> {
        match self.checkout.op {
            CheckoutOp::Checking(_) | CheckoutOp::Pulling(_) => None,
            CheckoutOp::Idle => {
                self.checkout.seq += 1;
                self.checkout.op = CheckoutOp::Checking(self.checkout.seq);
                Some(self.checkout.seq)
            }
        }
    }

    pub fn finish_behind(&mut self, seq: u64, result: Result<u32, Failure>) -> bool {
        if self.checkout.op != CheckoutOp::Checking(seq) {
            return false;
        }
        self.checkout.op = CheckoutOp::Idle;
        match result {
            Ok(count) => {
                self.checkout.behind = Some(count);
                self.checkout.error = None;
            }
            Err(failure) => self.checkout.error = Some(failure),
        }
        true
    }

    pub fn begin_pull(&mut self) -> Option<u64> {
        match self.checkout.op {
            CheckoutOp::Pulling(_) => None,
            CheckoutOp::Idle | CheckoutOp::Checking(_) => {
                self.checkout.seq += 1;
                self.checkout.op = CheckoutOp::Pulling(self.checkout.seq);
                self.checkout.pull_error = None;
                Some(self.checkout.seq)
            }
        }
    }

    pub fn finish_pull(&mut self, seq: u64, result: Result<(), Failure>) -> bool {
        if self.checkout.op != CheckoutOp::Pulling(seq) {
            return false;
        }
        self.checkout.op = CheckoutOp::Idle;
        self.checkout.pull_error = result.err();
        true
    }

    pub fn checkout(&self) -> CheckoutState<'_> {
        CheckoutState {
            op: self.checkout.op,
            behind: self.checkout.behind,
            error: self.checkout.error.as_ref(),
            pull_error: self.checkout.pull_error.as_ref(),
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::{config::Problem, configrepo::Violation};

    const MEERKAT: &str = "meerkat/meerkat.yaml";
    const SEATS: &str = "council/seats.yaml";
    const REPOS: &str = "shared/repos.yaml";

    fn listing(head: &str, files: &[(&str, &str)]) -> Listing {
        Listing {
            head: head.to_owned(),
            files: files
                .iter()
                .map(|(path, sha)| FileSha {
                    path: (*path).to_owned(),
                    sha: (*sha).to_owned(),
                })
                .collect(),
        }
    }

    fn open(session: &mut Session, path: &str, text: &str) {
        let ticket = session.begin_open(path).expect("an open starts for an unloaded base");
        assert!(session.finish_open(ticket, Ok(text.to_owned())));
    }

    fn none() -> BTreeSet<String> {
        BTreeSet::new()
    }

    fn pass(session: &mut Session, readers: &[Reader]) {
        let ticket = session.begin_check().expect("drafts start a check");
        let verdicts = readers.iter().map(|reader| (*reader, Verdict::Pass)).collect();
        assert!(session.finish_check(ticket.seq, verdicts));
    }

    fn committed(commit: &str, blob: &str) -> Outcome {
        Outcome::Committed {
            commit: commit.to_owned(),
            url: format!("https://github.test/commit/{commit}"),
            blob: blob.to_owned(),
        }
    }

    fn ready(files: &[(&str, &str, &str)]) -> Session {
        let mut session = Session::new();
        let shas: Vec<(&str, &str)> = files.iter().map(|(path, sha, _)| (*path, *sha)).collect();
        assert_eq!(session.adopt(listing("h1", &shas)), Adopted::Adopted);
        for (path, _, text) in files {
            open(&mut session, path, text);
        }
        session
    }

    #[test]
    fn edits_typed_after_save_survive_the_commit() {
        let mut session = ready(&[(MEERKAT, "a", "refreshSeconds: 30\n")]);
        session.edit(MEERKAT, "refreshSeconds: 45\n".to_owned()).unwrap();
        pass(&mut session, &[Reader::Meerkat]);
        let ticket = session.begin_save(&none()).unwrap();
        assert_eq!(ticket.drafts[MEERKAT], "refreshSeconds: 45\n");
        assert_eq!(ticket.listing.sha_of(MEERKAT), Some("a"));
        session.edit(MEERKAT, "refreshSeconds: 60\n".to_owned()).unwrap();
        assert_eq!(ticket.drafts[MEERKAT], "refreshSeconds: 45\n");
        assert_eq!(session.gate(&none()), Gate::Saving);
        assert!(session.finish_save(ticket.attempt, BTreeMap::from([(MEERKAT.to_owned(), committed("c1", "b45"))])));
        let draft = session.draft(MEERKAT).expect("the edit typed after Save is kept");
        assert_eq!(draft.text, "refreshSeconds: 60\n");
        assert_eq!(draft.base.as_deref(), Some("b45"));
        assert_eq!(session.base_text(MEERKAT), BaseText::Ready("refreshSeconds: 45\n"));
        assert_eq!(session.listing().unwrap().sha_of(MEERKAT), Some("b45"));
        assert_eq!(session.listing().unwrap().head, "c1");
        assert!(matches!(session.outcome(MEERKAT).unwrap().outcome, Outcome::Committed { .. }));
        assert!(session.conflict(MEERKAT).is_none());
        assert_eq!(session.gate(&none()), Gate::Checking);

        let mut quiet = ready(&[(MEERKAT, "a", "refreshSeconds: 30\n")]);
        quiet.edit(MEERKAT, "refreshSeconds: 45\n".to_owned()).unwrap();
        pass(&mut quiet, &[Reader::Meerkat]);
        let ticket = quiet.begin_save(&none()).unwrap();
        quiet.finish_save(ticket.attempt, BTreeMap::from([(MEERKAT.to_owned(), committed("c1", "b45"))]));
        assert!(quiet.draft(MEERKAT).is_none());
        assert_eq!(quiet.text(MEERKAT), Some("refreshSeconds: 45\n"));
        assert_eq!(quiet.gate(&none()), Gate::Clean);
    }

    #[test]
    fn a_conflict_keeps_the_draft_and_offers_reload_or_keep() {
        let mut session = ready(&[(SEATS, "a", "seats: []\n")]);
        session.edit(SEATS, "seats: [x]\n".to_owned()).unwrap();
        pass(&mut session, &[Reader::Council]);
        let ticket = session.begin_save(&none()).unwrap();
        session.finish_save(ticket.attempt, BTreeMap::from([(SEATS.to_owned(), Outcome::Conflict)]));
        assert_eq!(session.draft(SEATS).unwrap().text, "seats: [x]\n");
        assert_eq!(session.conflict(SEATS), Some(&Conflict { dismissed: false }));
        assert_eq!(session.outcome(SEATS).unwrap().outcome, Outcome::Conflict);
        assert_eq!(session.gate(&none()), Gate::Blocked(vec![Block::Conflict(SEATS.to_owned())]));
        assert_eq!(session.begin_save(&none()).unwrap_err(), Refused::NotReady);

        session.keep_draft(SEATS);
        assert_eq!(session.conflict(SEATS), Some(&Conflict { dismissed: true }));
        assert_eq!(session.draft(SEATS).unwrap().text, "seats: [x]\n");
        assert_eq!(session.gate(&none()), Gate::Blocked(vec![Block::Conflict(SEATS.to_owned())]));

        assert_eq!(session.adopt(listing("h2", &[(SEATS, "a2")])), Adopted::Adopted);
        assert!(session.conflict(SEATS).is_some());
        assert_eq!(session.draft(SEATS).unwrap().base.as_deref(), Some("a"));

        assert!(session.reload(SEATS));
        assert!(session.conflict(SEATS).is_none());
        assert!(session.outcome(SEATS).is_none());
        assert_eq!(session.draft(SEATS).unwrap().base.as_deref(), Some("a2"));
        assert_eq!(session.base_text(SEATS), BaseText::Unknown);
        open(&mut session, SEATS, "seats: [y]\n");
        assert_eq!(session.base_text(SEATS), BaseText::Ready("seats: [y]\n"));
        assert_eq!(session.text(SEATS), Some("seats: [x]\n"));
        pass(&mut session, &[Reader::Council]);
        let retry = session.begin_save(&none()).unwrap();
        assert_eq!(retry.listing.sha_of(SEATS), Some("a2"));
        assert_eq!(retry.drafts[SEATS], "seats: [x]\n");
    }

    #[test]
    fn a_branch_that_moved_under_a_draft_marks_a_conflict() {
        let mut session = ready(&[(SEATS, "a", "seats: []\n"), (REPOS, "r", "code: []\n")]);
        session.edit(SEATS, "seats: [x]\n".to_owned()).unwrap();
        session.edit(REPOS, "code: [x]\n".to_owned()).unwrap();
        assert_eq!(session.adopt(listing("h2", &[(SEATS, "a"), (REPOS, "r2")])), Adopted::Adopted);
        assert!(session.conflict(SEATS).is_none());
        assert!(session.conflict(REPOS).is_some());
        assert_eq!(session.draft(REPOS).unwrap().text, "code: [x]\n");
        session.discard(REPOS);
        assert!(session.conflict(REPOS).is_none());
        assert!(session.draft(REPOS).is_none());
    }

    #[test]
    fn outcomes_are_recorded_per_file_and_a_second_save_is_refused() {
        let mut session = ready(&[
            (MEERKAT, "m", "a: 1\n"),
            (SEATS, "s", "b: 1\n"),
            (REPOS, "r", "c: 1\n"),
        ]);
        for path in [MEERKAT, SEATS, REPOS] {
            session.edit(path, "x: 2\n".to_owned()).unwrap();
        }
        pass(&mut session, &[Reader::Council, Reader::Guardians, Reader::Meerkat, Reader::Dispatch]);
        let ticket = session.begin_save(&none()).unwrap();
        assert_eq!(ticket.drafts.len(), 3);
        assert_eq!(session.begin_save(&none()).unwrap_err(), Refused::Busy);
        assert_eq!(session.adopt(listing("h9", &[])), Adopted::Busy);
        assert!(!session.finish_save(ticket.attempt + 1, BTreeMap::new()));
        assert!(session.saving());
        session.finish_save(
            ticket.attempt,
            BTreeMap::from([
                (MEERKAT.to_owned(), committed("c1", "m2")),
                (REPOS.to_owned(), Outcome::Conflict),
                (SEATS.to_owned(), Outcome::Skipped),
            ]),
        );
        assert!(matches!(session.outcome(MEERKAT).unwrap().outcome, Outcome::Committed { .. }));
        assert_eq!(session.outcome(REPOS).unwrap().outcome, Outcome::Conflict);
        assert_eq!(session.outcome(SEATS).unwrap().outcome, Outcome::Skipped);
        assert!(session.draft(MEERKAT).is_none());
        assert!(session.draft(REPOS).is_some());
        assert!(session.draft(SEATS).is_some());
        assert!(session.conflict(REPOS).is_some());
        assert!(session.conflict(SEATS).is_none());
        assert!(!session.saving());
    }

    #[test]
    fn a_transient_check_failure_is_retried_without_editing() {
        let mut session = ready(&[(REPOS, "r", "c: 1\n")]);
        session.edit(REPOS, "c: 2\n".to_owned()).unwrap();
        let first = session.begin_check().unwrap();
        assert!(session.finish_check(
            first.seq,
            vec![
                (Reader::Council, Verdict::Unreachable(Failure::Said("connection refused".to_owned()))),
                (Reader::Dispatch, Verdict::NoInput(Failure::Said("dispatch/delivery.yaml is missing".to_owned()))),
                (Reader::Guardians, Verdict::Pass),
            ],
        ));
        assert_eq!(
            session.gate(&none()),
            Gate::Blocked(vec![Block::Unreachable(Reader::Council), Block::NoInput(Reader::Dispatch)])
        );
        assert_eq!(session.begin_save(&none()).unwrap_err(), Refused::NotReady);
        let retry = session.begin_check().expect("the same text is checked again");
        assert!(retry.seq > first.seq);
        assert_eq!(retry.drafts, first.drafts);
        assert_eq!(session.gate(&none()), Gate::Checking);
        assert!(session.finish_check(
            retry.seq,
            vec![(Reader::Council, Verdict::Pass), (Reader::Dispatch, Verdict::Pass), (Reader::Guardians, Verdict::Pass)],
        ));
        assert_eq!(session.gate(&none()), Gate::Pass);
        assert!(session.begin_save(&none()).is_ok());
    }

    #[test]
    fn a_stale_check_or_open_result_never_replaces_a_newer_one() {
        let mut session = ready(&[(MEERKAT, "m", "refreshSeconds: 30\n")]);
        session.edit(MEERKAT, "refreshSeconds: 0\n".to_owned()).unwrap();
        let older = session.begin_check().unwrap();
        session.edit(MEERKAT, "refreshSeconds: -1\n".to_owned()).unwrap();
        let newer = session.begin_check().unwrap();
        let violation = Violation {
            file: MEERKAT.to_owned(),
            key: "refreshSeconds".to_owned(),
            message: Problem::Said("must be positive".to_owned()),
        };
        assert!(!session.finish_check(older.seq, vec![(Reader::Meerkat, Verdict::Pass)]));
        assert!(session.verdicts().is_none());
        assert_eq!(session.gate(&none()), Gate::Checking);
        assert!(session.finish_check(newer.seq, vec![(Reader::Meerkat, Verdict::Fail(vec![violation.clone()]))]));
        assert!(!session.finish_check(older.seq, vec![(Reader::Meerkat, Verdict::Pass)]));
        assert_eq!(session.verdicts().unwrap(), &[(Reader::Meerkat, Verdict::Fail(vec![violation]))]);
        assert_eq!(session.gate(&none()), Gate::Blocked(vec![Block::Rejected(Reader::Meerkat)]));
        assert!(session.current_for(MEERKAT));
        session.edit(MEERKAT, "refreshSeconds: 45\n".to_owned()).unwrap();
        assert!(!session.current_for(MEERKAT));
        assert_eq!(session.gate(&none()), Gate::Checking);

        let mut opens = Session::new();
        opens.adopt(listing("h1", &[(SEATS, "s1")]));
        let first = opens.begin_open(SEATS).unwrap();
        assert!(opens.begin_open(SEATS).is_none());
        opens.adopt(listing("h2", &[(SEATS, "s2")]));
        let second = opens.begin_open(SEATS).unwrap();
        assert!(!opens.finish_open(first.clone(), Err(Failure::Said("timed out".to_owned()))));
        assert_eq!(opens.base_text(SEATS), BaseText::Loading);
        assert!(!opens.finish_open(first, Ok("seats: [old]\n".to_owned())));
        assert_eq!(opens.base_text(SEATS), BaseText::Loading);
        assert!(opens.finish_open(second, Ok("seats: [new]\n".to_owned())));
        assert_eq!(opens.base_text(SEATS), BaseText::Ready("seats: [new]\n"));

        let mut retry = Session::new();
        retry.adopt(listing("h1", &[(SEATS, "s1")]));
        let failed = retry.begin_open(SEATS).unwrap();
        assert!(retry.finish_open(failed, Err(Failure::Said("502".to_owned()))));
        assert_eq!(retry.base_text(SEATS), BaseText::Failed(&Failure::Said("502".to_owned())));
        assert_eq!(retry.edit(SEATS, "x".to_owned()), Err(EditRefused::Unloaded));
        let again = retry.begin_open(SEATS).expect("a failed open can be retried");
        assert_eq!(retry.base_text(SEATS), BaseText::Loading);
        assert!(retry.finish_open(again, Ok("seats: []\n".to_owned())));
        assert_eq!(retry.text(SEATS), Some("seats: []\n"));
    }

    #[test]
    fn an_old_save_failure_is_hidden_after_a_new_edit() {
        let mut session = ready(&[(MEERKAT, "m", "a: 1\n")]);
        session.edit(MEERKAT, "a: 2\n".to_owned()).unwrap();
        pass(&mut session, &[Reader::Meerkat]);
        let ticket = session.begin_save(&none()).unwrap();
        session.finish_save(
            ticket.attempt,
            BTreeMap::from([(MEERKAT.to_owned(), Outcome::Failed(Failure::Said("500".to_owned())))]),
        );
        assert_eq!(session.draft(MEERKAT).unwrap().text, "a: 2\n");
        assert_eq!(
            session.outcome(MEERKAT).unwrap().outcome,
            Outcome::Failed(Failure::Said("500".to_owned()))
        );
        session.edit(MEERKAT, "a: 3\n".to_owned()).unwrap();
        assert!(session.outcome(MEERKAT).is_none());
        session.edit(MEERKAT, "a: 1\n".to_owned()).unwrap();
        assert!(session.draft(MEERKAT).is_none());
        assert!(session.outcome(MEERKAT).is_none());
    }

    #[test]
    fn checkout_distance_checks_wait_for_the_pull_and_stale_counts_are_dropped() {
        let mut session = Session::new();
        let early = session.begin_behind().unwrap();
        assert!(session.begin_behind().is_none());
        let pull = session.begin_pull().unwrap();
        assert!(session.begin_pull().is_none());
        assert!(!session.finish_behind(early, Ok(3)));
        assert_eq!(session.checkout().behind, None);
        assert!(session.begin_behind().is_none());
        assert_eq!(session.checkout().op, CheckoutOp::Pulling(pull));
        assert!(session.finish_pull(pull, Ok(())));
        assert_eq!(session.checkout().op, CheckoutOp::Idle);
        let after = session.begin_behind().unwrap();
        assert!(session.finish_behind(after, Ok(0)));
        assert_eq!(session.checkout().behind, Some(0));

        let failing = session.begin_pull().unwrap();
        assert!(session.finish_pull(failing, Err(Failure::Said("not a fast-forward".to_owned()))));
        assert_eq!(session.checkout().pull_error, Some(&Failure::Said("not a fast-forward".to_owned())));
        let check = session.begin_behind().unwrap();
        assert!(session.finish_behind(check, Err(Failure::Said("fetch failed".to_owned()))));
        let state = session.checkout();
        assert_eq!(state.behind, Some(0));
        assert_eq!(state.error, Some(&Failure::Said("fetch failed".to_owned())));
        let retry = session.begin_pull().unwrap();
        assert_eq!(session.checkout().pull_error, None);
        assert!(session.finish_pull(retry, Ok(())));
    }

    #[test]
    fn the_gate_puts_saving_then_clean_then_local_blocks_then_checking_first() {
        let mut session = ready(&[(MEERKAT, "m", "a: 1\n"), (SEATS, "s", "b: 1\n")]);
        assert_eq!(session.gate(&none()), Gate::Clean);
        assert!(session.begin_check().is_none());
        session.edit(MEERKAT, "a: [\n".to_owned()).unwrap();
        let invalid = BTreeSet::from([MEERKAT.to_owned(), SEATS.to_owned()]);
        assert_eq!(session.gate(&invalid), Gate::Blocked(vec![Block::Invalid(MEERKAT.to_owned())]));
        assert_eq!(session.gate(&none()), Gate::Checking);
        pass(&mut session, &[]);
        assert_eq!(session.gate(&none()), Gate::Pass);
        assert_eq!(session.begin_save(&invalid).unwrap_err(), Refused::NotReady);
        session.begin_save(&none()).unwrap();
        assert_eq!(session.gate(&invalid), Gate::Saving);
    }

    #[test]
    fn absent_files_start_empty_and_drafts_equal_to_the_base_are_clean() {
        let mut session = ready(&[(MEERKAT, "m", "a: 1\n")]);
        assert_eq!(session.base_text("dispatch/delivery.yaml"), BaseText::Absent);
        assert_eq!(session.text("dispatch/delivery.yaml"), Some(""));
        assert!(session.begin_open("dispatch/delivery.yaml").is_none());
        session.edit("dispatch/delivery.yaml", "delivery: {}\n".to_owned()).unwrap();
        assert_eq!(session.draft("dispatch/delivery.yaml").unwrap().base, None);
        session.edit(MEERKAT, "a: 1\n".to_owned()).unwrap();
        assert!(session.draft(MEERKAT).is_none());
        assert_eq!(Session::new().base_text(MEERKAT), BaseText::Unknown);
        assert_eq!(Session::new().edit(MEERKAT, "x".to_owned()), Err(EditRefused::Unloaded));
    }
}
