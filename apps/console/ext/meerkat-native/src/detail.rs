
use std::collections::{BTreeMap, HashMap};

use jiff::{SignedDuration, Timestamp};

use crate::gh::{
    IssueRef,
    comments::Comment,
    markers::{
        self, Choice, Decision, Draft, DraftRow, Escalated, Impl, Marker, Question,
        Replaced, Replaces, Reply, Review, ReviewEvent, Ruling, Superseded, VoteRow,
    },
};
use crate::{
    programs::{Session, SessionState},
    time,
};

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Invalid<'a> {
    pub comment_url: &'a str,
    pub reason: String,
}

impl<'a> Invalid<'a> {
    fn new(comment: &'a Comment, reason: String) -> Self {
        Self {
            comment_url: &comment.html_url,
            reason,
        }
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub struct IssueText<'a> {
    pub url: &'a str,
    pub body: &'a str,
    pub created_at: &'a str,
}

#[derive(Debug, Clone, PartialEq)]
pub struct Posted<'a, T> {
    pub comment: &'a Comment,
    pub marker: T,
}

impl<'a, T> Posted<'a, T> {
    pub fn text(&self) -> &'a str {
        prose(&self.comment.body)
    }
}

pub fn prose(body: &str) -> &str {
    let body = body.trim_end();
    let (rest, last) = match body.rfind('\n') {
        Some(end) => (&body[..end], &body[end + 1..]),
        None => ("", body),
    };
    if last.trim_start().starts_with("<!-- meerkat:") {
        rest.trim()
    } else {
        body.trim()
    }
}

fn read_all(comments: &[Comment]) -> impl Iterator<Item = (&Comment, Result<Marker, String>)> {
    comments
        .iter()
        .filter_map(|comment| markers::read(&comment.body).map(|read| (comment, read)))
}

#[derive(Debug, Clone, PartialEq)]
pub struct Round<'a> {
    pub number: u32,
    pub events: Vec<RoundEvent<'a>>,
    pub versions: BTreeMap<u32, Version<'a>>,
    pub invalid: Vec<Invalid<'a>>,
}

#[derive(Debug, Clone, PartialEq)]
pub enum RoundEvent<'a> {
    Review(Posted<'a, Review>),
    Superseded(Posted<'a, Superseded>),
}

#[derive(Debug, Clone, PartialEq)]
pub struct Version<'a> {
    pub draft: Posted<'a, Draft>,
    pub ballots: Vec<Ballot<'a>>,
    pub rulings: Vec<Posted<'a, Ruling>>,
}

impl Version<'_> {
    pub fn ruled(&self, row: &str) -> Option<&str> {
        self.rulings
            .iter()
            .rev()
            .find_map(|ruling| ruling.marker.rows.iter().find(|ruled| ruled.row == row))
            .map(|ruled| ruled.category.as_str())
    }
}

#[derive(Debug, Clone, PartialEq)]
pub struct Ballot<'a> {
    pub seat: String,
    pub comment: &'a Comment,
    pub cells: Vec<Option<VoteRow>>,
}

impl<'a> Ballot<'a> {
    pub fn reason(&self) -> &'a str {
        prose(&self.comment.body)
    }
}

pub fn review_history(comments: &[Comment]) -> Vec<Round<'_>> {
    let mut rounds: Vec<Round> = Vec::new();
    let mut current = 1;
    let mut owner: HashMap<u32, usize> = HashMap::new();
    for (comment, read) in read_all(comments) {
        let marker = match read {
            Ok(marker) => marker,
            Err(reason) => {
                let here = round_index(&mut rounds, current);
                rounds[here].invalid.push(Invalid::new(comment, reason));
                continue;
            }
        };
        match marker {
            Marker::Review(review) => {
                current = review.round;
                let at = round_index(&mut rounds, current);
                rounds[at].events.push(RoundEvent::Review(Posted {
                    comment,
                    marker: review,
                }));
            }
            Marker::Superseded(superseded) => {
                let here = round_index(&mut rounds, current);
                rounds[here].events.push(RoundEvent::Superseded(Posted {
                    comment,
                    marker: superseded,
                }));
            }
            Marker::Draft(draft) => {
                let here = round_index(&mut rounds, current);
                let version = draft.version;
                if let Some(&first) = owner.get(&version) {
                    let reason = format!(
                        "second meerkat:draft of version {version} (first: {})",
                        rounds[first].versions[&version].draft.comment.html_url
                    );
                    rounds[here].invalid.push(Invalid::new(comment, reason));
                } else {
                    owner.insert(version, here);
                    rounds[here].versions.insert(
                        version,
                        Version {
                            draft: Posted {
                                comment,
                                marker: draft,
                            },
                            ballots: Vec::new(),
                            rulings: Vec::new(),
                        },
                    );
                }
            }
            Marker::Vote(vote) => {
                let Some(&at) = owner.get(&vote.version) else {
                    let reason = format!(
                        "meerkat:vote of seat {} on version {}, which has no draft",
                        vote.seat, vote.version
                    );
                    let here = round_index(&mut rounds, current);
                    rounds[here].invalid.push(Invalid::new(comment, reason));
                    continue;
                };
                let round = &mut rounds[at];
                let version = round
                    .versions
                    .get_mut(&vote.version)
                    .expect("owner names the round holding the version");
                if let Some(first) = version.ballots.iter().find(|b| b.seat == vote.seat) {
                    let reason = format!(
                        "second meerkat:vote of seat {} on version {} (first: {})",
                        vote.seat, vote.version, first.comment.html_url
                    );
                    round.invalid.push(Invalid::new(comment, reason));
                    continue;
                }
                let rows = &version.draft.marker.rows;
                let mut cells = vec![None; rows.len()];
                for cast in vote.rows {
                    match rows.iter().position(|row| row.id == cast.row) {
                        Some(i) if cells[i].is_none() => cells[i] = Some(cast),
                        Some(_) => round.invalid.push(Invalid::new(
                            comment,
                            format!(
                                "meerkat:vote of seat {} votes twice on row {}",
                                vote.seat, cast.row
                            ),
                        )),
                        None => round.invalid.push(Invalid::new(
                            comment,
                            format!(
                                "meerkat:vote of seat {} names row {}, not in draft version {}",
                                vote.seat, cast.row, vote.version
                            ),
                        )),
                    }
                }
                version.ballots.push(Ballot {
                    seat: vote.seat,
                    comment,
                    cells,
                });
            }
            Marker::Ruling(ruling) => {
                let Some(&at) = owner.get(&ruling.version) else {
                    let reason = format!(
                        "meerkat:ruling on version {}, which has no draft",
                        ruling.version
                    );
                    let here = round_index(&mut rounds, current);
                    rounds[here].invalid.push(Invalid::new(comment, reason));
                    continue;
                };
                let round = &mut rounds[at];
                let version = round
                    .versions
                    .get_mut(&ruling.version)
                    .expect("owner names the round holding the version");
                version.rulings.push(Posted {
                    comment,
                    marker: ruling,
                });
            }
            Marker::Decision(_)
            | Marker::Escalation(_)
            | Marker::Impl(_)
            | Marker::Question(_)
            | Marker::Reply(_)
            | Marker::Replaced(_)
            | Marker::Replaces(_)
            | Marker::Escalated(_) => {}
        }
    }
    rounds.sort_by_key(|round| round.number);
    rounds
}

fn round_index(rounds: &mut Vec<Round<'_>>, number: u32) -> usize {
    if let Some(at) = rounds.iter().position(|round| round.number == number) {
        return at;
    }
    rounds.push(Round {
        number,
        events: Vec::new(),
        versions: BTreeMap::new(),
        invalid: Vec::new(),
    });
    rounds.len() - 1
}

#[derive(Debug, Clone, PartialEq)]
pub struct DecisionView<'a> {
    pub decision: Posted<'a, Decision>,
    pub invalid: Vec<Invalid<'a>>,
}

pub fn decision_view(comments: &[Comment]) -> Option<DecisionView<'_>> {
    let mut view: Option<DecisionView> = None;
    for (comment, read) in read_all(comments) {
        let Ok(Marker::Decision(decision)) = read else {
            continue;
        };
        match &mut view {
            None => {
                view = Some(DecisionView {
                    decision: Posted {
                        comment,
                        marker: decision,
                    },
                    invalid: Vec::new(),
                });
            }
            Some(view) => {
                let reason = format!(
                    "second meerkat:decision (first: {})",
                    view.decision.comment.html_url
                );
                view.invalid.push(Invalid::new(comment, reason));
            }
        }
    }
    view
}

#[derive(Debug, Clone, PartialEq)]
pub enum TimelineItem<'a> {
    Replaces {
        issue: IssueText<'a>,
        marker: Replaces,
    },
    Impl(Posted<'a, Impl>),
    Question(QuestionThread<'a>),
    Replaced(Posted<'a, Replaced>),
    Invalid(Invalid<'a>),
}

#[derive(Debug, Clone, PartialEq)]
pub struct QuestionThread<'a> {
    pub question: Posted<'a, Question>,
    pub progress: QuestionProgress<'a>,
}

#[derive(Debug, Clone, PartialEq)]
pub enum QuestionProgress<'a> {
    Open {
        waiting_on: WaitingOn<'a>,
        age: SignedDuration,
    },
    Resolved {
        escalated: Option<Posted<'a, Escalated>>,
        resolution: Resolution<'a>,
    },
}

#[derive(Debug, Clone, PartialEq)]
pub enum WaitingOn<'a> {
    Qa,
    Council(Posted<'a, Escalated>),
}

#[derive(Debug, Clone, PartialEq)]
pub enum Resolution<'a> {
    Reply(Posted<'a, Reply>),
    Replaced(Posted<'a, Replaced>),
}

impl<'a> Resolution<'a> {
    pub fn comment(&self) -> &'a Comment {
        match self {
            Resolution::Reply(posted) => posted.comment,
            Resolution::Replaced(posted) => posted.comment,
        }
    }
}

enum Entry<'a> {
    Done(TimelineItem<'a>),
    Question {
        question: Posted<'a, Question>,
        escalated: Option<Posted<'a, Escalated>>,
        resolution: Option<Resolution<'a>>,
    },
}

pub fn question_timeline<'a>(
    issue: IssueText<'a>,
    comments: &'a [Comment],
    now: Timestamp,
) -> Vec<TimelineItem<'a>> {
    let mut entries: Vec<Entry> = Vec::new();
    match markers::read(issue.body) {
        Some(Ok(Marker::Replaces(marker))) => {
            entries.push(Entry::Done(TimelineItem::Replaces { issue, marker }));
        }
        Some(Err(reason)) => {
            entries.push(Entry::Done(TimelineItem::Invalid(Invalid {
                comment_url: issue.url,
                reason,
            })));
        }
        Some(Ok(_)) | None => {}
    }
    let mut questions: HashMap<u64, usize> = HashMap::new();
    for (comment, read) in read_all(comments) {
        let marker = match read {
            Ok(marker) => marker,
            Err(reason) => {
                entries.push(Entry::Done(TimelineItem::Invalid(Invalid::new(
                    comment, reason,
                ))));
                continue;
            }
        };
        match marker {
            Marker::Impl(marker) => {
                entries.push(Entry::Done(TimelineItem::Impl(Posted { comment, marker })));
            }
            Marker::Question(marker) => {
                questions.insert(comment.id, entries.len());
                entries.push(Entry::Question {
                    question: Posted { comment, marker },
                    escalated: None,
                    resolution: None,
                });
            }
            Marker::Reply(marker) => {
                let question = marker.question;
                let by = Resolution::Reply(Posted { comment, marker });
                resolve(&mut entries, &questions, question, by);
            }
            Marker::Replaced(marker) => match marker.question {
                Some(question) => {
                    let by = Resolution::Replaced(Posted { comment, marker });
                    resolve(&mut entries, &questions, question, by);
                }
                None => {
                    entries.push(Entry::Done(TimelineItem::Replaced(Posted {
                        comment,
                        marker,
                    })));
                }
            },
            Marker::Escalated(marker) => {
                escalate(&mut entries, &questions, Posted { comment, marker });
            }
            Marker::Replaces(_) => {
                let reason = "meerkat:replaces belongs in the issue body, not a comment".to_owned();
                entries.push(Entry::Done(TimelineItem::Invalid(Invalid::new(
                    comment, reason,
                ))));
            }
            Marker::Escalation(_)
            | Marker::Review(_)
            | Marker::Draft(_)
            | Marker::Vote(_)
            | Marker::Ruling(_)
            | Marker::Decision(_)
            | Marker::Superseded(_) => {}
        }
    }
    entries
        .into_iter()
        .map(|entry| match entry {
            Entry::Done(item) => item,
            Entry::Question {
                question,
                escalated,
                resolution: Some(resolution),
            } => TimelineItem::Question(QuestionThread {
                question,
                progress: QuestionProgress::Resolved {
                    escalated,
                    resolution,
                },
            }),
            Entry::Question {
                question,
                escalated,
                resolution: None,
            } => match time::parse(&question.comment.created_at) {
                Some(asked) => TimelineItem::Question(QuestionThread {
                    progress: QuestionProgress::Open {
                        waiting_on: escalated.map_or(WaitingOn::Qa, WaitingOn::Council),
                        age: now.duration_since(asked),
                    },
                    question,
                }),
                None => TimelineItem::Invalid(Invalid::new(
                    question.comment,
                    format!(
                        "open meerkat:question created at {:?}, not an RFC 3339 time",
                        question.comment.created_at
                    ),
                )),
            },
        })
        .collect()
}

fn resolve<'a>(
    entries: &mut Vec<Entry<'a>>,
    questions: &HashMap<u64, usize>,
    question: u64,
    by: Resolution<'a>,
) {
    let reason = match questions.get(&question).map(|&at| &mut entries[at]) {
        Some(Entry::Question {
            resolution: resolution @ None,
            ..
        }) => {
            *resolution = Some(by);
            return;
        }
        Some(Entry::Question {
            resolution: Some(first),
            ..
        }) => format!(
            "second resolution of question {question} (first: {})",
            first.comment().html_url
        ),
        Some(Entry::Done(_)) | None => no_question(question),
    };
    let comment = by.comment();
    entries.push(Entry::Done(TimelineItem::Invalid(Invalid::new(
        comment, reason,
    ))));
}

fn escalate<'a>(
    entries: &mut Vec<Entry<'a>>,
    questions: &HashMap<u64, usize>,
    escalated: Posted<'a, Escalated>,
) {
    let question = escalated.marker.question;
    let reason = match questions.get(&question).map(|&at| &mut entries[at]) {
        Some(Entry::Question {
            resolution: Some(first),
            ..
        }) => format!(
            "second resolution of question {question} (first: {})",
            first.comment().html_url
        ),
        Some(Entry::Question {
            escalated: Some(first),
            ..
        }) => format!(
            "second resolution of question {question} (first: {})",
            first.comment.html_url
        ),
        Some(Entry::Question {
            escalated: slot @ None,
            resolution: None,
            ..
        }) => {
            *slot = Some(escalated);
            return;
        }
        Some(Entry::Done(_)) | None => no_question(question),
    };
    let comment = escalated.comment;
    entries.push(Entry::Done(TimelineItem::Invalid(Invalid::new(
        comment, reason,
    ))));
}

fn no_question(question: u64) -> String {
    format!("resolves question {question}, which is no meerkat:question on this issue")
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct OpenEscalation {
    pub issue: IssueRef,
    pub question: u64,
    pub agenda: IssueRef,
    pub url: String,
    pub created_at: String,
}

pub fn open_escalations(issue: &IssueRef, timeline: &[TimelineItem<'_>]) -> Vec<OpenEscalation> {
    timeline
        .iter()
        .filter_map(|item| match item {
            TimelineItem::Question(QuestionThread {
                progress:
                    QuestionProgress::Open {
                        waiting_on: WaitingOn::Council(escalated),
                        ..
                    },
                ..
            }) => Some(OpenEscalation {
                issue: issue.clone(),
                question: escalated.marker.question,
                agenda: escalated.marker.agenda.clone(),
                url: escalated.comment.html_url.clone(),
                created_at: escalated.comment.created_at.clone(),
            }),
            _ => None,
        })
        .collect()
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Stance {
    Approve,
    Oppose,
    Veto,
    Counterexample,
    Pending,
}

impl Stance {
    pub fn of(cell: Option<&VoteRow>) -> Self {
        match cell {
            None => Stance::Pending,
            Some(VoteRow {
                choice: Choice::Veto,
                ..
            }) => Stance::Veto,
            Some(VoteRow {
                choice: Choice::Oppose,
                counterexample: Some(text),
                ..
            }) if !text.trim().is_empty() => Stance::Counterexample,
            Some(VoteRow {
                choice: Choice::Oppose,
                ..
            }) => Stance::Oppose,
            Some(VoteRow {
                choice: Choice::Approve,
                ..
            }) => Stance::Approve,
        }
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Default)]
pub struct RowTally {
    pub approve: usize,
    pub oppose: usize,
    pub veto: usize,
    pub counterexample: usize,
    pub voted: usize,
}

impl Version<'_> {
    pub fn tally(&self, at: usize) -> RowTally {
        let mut tally = RowTally::default();
        for ballot in &self.ballots {
            match Stance::of(ballot.cells.get(at).and_then(Option::as_ref)) {
                Stance::Approve => tally.approve += 1,
                Stance::Oppose => tally.oppose += 1,
                Stance::Veto => tally.veto += 1,
                Stance::Counterexample => tally.counterexample += 1,
                Stance::Pending => continue,
            }
            tally.voted += 1;
        }
        tally
    }

    pub fn objectors(&self, id: &str) -> Vec<&str> {
        let Some(at) = self.draft.marker.rows.iter().position(|row| row.id == id) else {
            return Vec::new();
        };
        self.ballots
            .iter()
            .filter(|ballot| {
                !matches!(
                    Stance::of(ballot.cells.get(at).and_then(Option::as_ref)),
                    Stance::Approve | Stance::Pending
                )
            })
            .map(|ballot| ballot.seat.as_str())
            .collect()
    }
}

pub fn versions<'r, 'a>(rounds: &'r [Round<'a>]) -> Vec<(u32, &'r Version<'a>)> {
    let mut all: Vec<(u32, &Version)> = rounds
        .iter()
        .flat_map(|round| {
            round
                .versions
                .values()
                .map(move |version| (round.number, version))
        })
        .collect();
    all.sort_by_key(|(_, version)| version.draft.marker.version);
    all
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Step {
    Draft { round: u32, version: u32 },
    Revision { from: u32, to: u32 },
}

impl Step {
    pub fn version(self) -> u32 {
        match self {
            Step::Draft { version, .. } => version,
            Step::Revision { from, .. } => from,
        }
    }

    pub fn changed(self) -> u32 {
        match self {
            Step::Draft { version, .. } => version,
            Step::Revision { to, .. } => to,
        }
    }
}

pub fn steps(rounds: &[Round<'_>]) -> Vec<Step> {
    let mut steps = Vec::new();
    let mut last: Option<u32> = None;
    for (round, version) in versions(rounds) {
        let version = version.draft.marker.version;
        if let Some(from) = last {
            steps.push(Step::Revision { from, to: version });
        }
        steps.push(Step::Draft { round, version });
        last = Some(version);
    }
    steps
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub enum RowChange<'a> {
    Same(&'a DraftRow),
    Added(&'a DraftRow),
    Removed(&'a DraftRow),
    Changed {
        old: &'a DraftRow,
        new: &'a DraftRow,
    },
}

pub fn draft_changes<'a>(old: &'a Draft, new: &'a Draft) -> Vec<RowChange<'a>> {
    let mut changes: Vec<RowChange> = new
        .rows
        .iter()
        .map(|row| match old.rows.iter().find(|o| o.id == row.id) {
            Some(o) if o == row => RowChange::Same(row),
            Some(o) => RowChange::Changed { old: o, new: row },
            None => RowChange::Added(row),
        })
        .collect();
    changes.extend(
        old.rows
            .iter()
            .filter(|o| new.rows.iter().all(|row| row.id != o.id))
            .map(RowChange::Removed),
    );
    changes
}

fn round_starts(rounds: &[Round<'_>]) -> Vec<(u32, f64)> {
    rounds
        .iter()
        .filter_map(|round| {
            let start = round.events.iter().find_map(|event| match event {
                RoundEvent::Review(review)
                    if matches!(
                        review.marker.event,
                        ReviewEvent::Started | ReviewEvent::Resumed
                    ) =>
                {
                    time::parse_ms(&review.comment.created_at)
                }
                RoundEvent::Review(_) | RoundEvent::Superseded(_) => None,
            })?;
            Some((round.number, start))
        })
        .collect()
}

pub fn round_of(rounds: &[Round<'_>], started_ms: f64) -> u32 {
    let starts = round_starts(rounds);
    starts
        .iter()
        .rev()
        .find(|(_, start)| *start <= started_ms)
        .or(starts.first())
        .map_or(1, |(round, _)| *round)
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Stop {
    Interrupted,
    Blocked,
    Failed,
}

pub fn stopped<'r, 'a>(round: &'r Round<'a>) -> Option<(Stop, &'r Posted<'a, Review>)> {
    let review = round.events.iter().rev().find_map(|event| match event {
        RoundEvent::Review(review) => Some(review),
        RoundEvent::Superseded(_) => None,
    })?;
    let stop = match review.marker.event {
        ReviewEvent::Started | ReviewEvent::Resumed => return None,
        ReviewEvent::Interrupted => Stop::Interrupted,
        ReviewEvent::Blocked => Stop::Blocked,
        ReviewEvent::Failed => Stop::Failed,
    };
    Some((stop, review))
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, PartialOrd, Ord, Hash)]
pub enum ImplGroup {
    Waiting,
    Running,
    Todo,
    Done,
}

impl ImplGroup {
    pub const ALL: [ImplGroup; 4] = [
        ImplGroup::Waiting,
        ImplGroup::Running,
        ImplGroup::Todo,
        ImplGroup::Done,
    ];
}

#[derive(Debug, Clone, PartialEq)]
pub struct ImplSummary {
    pub group: ImplGroup,
    pub last_impl: Option<(String, String)>,
    pub open_question: Option<OpenQuestion>,
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct OpenQuestion {
    pub council: Option<IssueRef>,
    pub since: String,
}

pub fn impl_summary(
    closed: bool,
    in_progress: bool,
    timeline: Option<&[TimelineItem<'_>]>,
) -> ImplSummary {
    let items = timeline.unwrap_or_default();
    let last_impl = items.iter().rev().find_map(|item| match item {
        TimelineItem::Impl(posted) => Some((
            posted.marker.session.clone(),
            posted.comment.created_at.clone(),
        )),
        _ => None,
    });
    let open_question = items.iter().find_map(|item| match item {
        TimelineItem::Question(QuestionThread {
            question,
            progress: QuestionProgress::Open { waiting_on, .. },
        }) => Some(OpenQuestion {
            council: match waiting_on {
                WaitingOn::Qa => None,
                WaitingOn::Council(escalated) => Some(escalated.marker.agenda.clone()),
            },
            since: question.comment.created_at.clone(),
        }),
        _ => None,
    });
    let group = if closed {
        ImplGroup::Done
    } else if open_question.is_some() {
        ImplGroup::Waiting
    } else if in_progress || last_impl.is_some() {
        ImplGroup::Running
    } else {
        ImplGroup::Todo
    };
    ImplSummary {
        group,
        last_impl,
        open_question,
    }
}

pub fn council_seat(session: &Session) -> Option<&str> {
    let mut words = session.label.split_whitespace();
    if words.next()? != session.kind {
        return None;
    }
    let seat = words.next()?;
    let is_ref = session
        .reference
        .as_ref()
        .is_some_and(|issue| issue.to_string() == seat);
    (!is_ref).then_some(seat)
}

pub fn round_sessions<'s>(
    rounds: &[Round<'_>],
    issue: &IssueRef,
    sessions: &'s [Session],
) -> BTreeMap<u32, Vec<&'s Session>> {
    let mut by_round: BTreeMap<u32, Vec<&Session>> = BTreeMap::new();
    for session in sessions
        .iter()
        .filter(|session| session.reference.as_ref() == Some(issue))
    {
        let start = time::parse_ms(&session.started_at).unwrap_or(f64::INFINITY);
        by_round
            .entry(round_of(rounds, start))
            .or_default()
            .push(session);
    }
    for round in by_round.values_mut() {
        round.sort_by(|a, b| {
            (workflow_rank(&a.kind), &a.kind)
                .cmp(&(workflow_rank(&b.kind), &b.kind))
                .then_with(|| started_ms(a).total_cmp(&started_ms(b)))
        });
    }
    by_round
}

pub fn workflow_rank(kind: &str) -> u8 {
    match kind {
        "draft" => 0,
        "revise" => 1,
        "vote" => 2,
        "arbitrate" => 3,
        _ => 4,
    }
}

pub fn started_ms(session: &Session) -> f64 {
    time::parse_ms(&session.started_at).unwrap_or(f64::INFINITY)
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum SeatState {
    Voted,
    Running,
    Failed,
    Pending,
}

#[derive(Debug, Clone, PartialEq)]
pub struct SeatColumn<'r, 'a> {
    pub seat: &'r str,
    pub ballot: Option<&'r Ballot<'a>>,
    pub session: Option<&'r Session>,
    pub state: SeatState,
}

pub fn seat_columns<'r, 'a>(
    version: &'r Version<'a>,
    sessions: &[&'r Session],
    pending: &'r [String],
) -> Vec<SeatColumn<'r, 'a>> {
    let mut seats: Vec<&'r str> = version
        .ballots
        .iter()
        .map(|ballot| ballot.seat.as_str())
        .collect();
    let votes = sessions
        .iter()
        .copied()
        .filter(|session| session.kind == "vote");
    for seat in votes
        .clone()
        .filter_map(council_seat)
        .chain(pending.iter().map(String::as_str))
    {
        if !seats.contains(&seat) {
            seats.push(seat);
        }
    }
    seats
        .into_iter()
        .map(|seat| {
            let ballot = version.ballots.iter().find(|ballot| ballot.seat == seat);
            let session = votes
                .clone()
                .filter(|session| council_seat(session) == Some(seat))
                .max_by(|a, b| started_ms(a).total_cmp(&started_ms(b)));
            let state = match (ballot, session.map(|session| session.state)) {
                (Some(_), _) => SeatState::Voted,
                (None, Some(SessionState::Running)) => SeatState::Running,
                (None, Some(SessionState::Failed)) => SeatState::Failed,
                (None, Some(SessionState::Done) | None) => SeatState::Pending,
            };
            SeatColumn {
                seat,
                ballot,
                session,
                state,
            }
        })
        .collect()
}

impl SeatColumn<'_, '_> {
    pub fn cell(&self, at: usize) -> Option<&VoteRow> {
        self.ballot?.cells.get(at)?.as_ref()
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::gh::markers::Outcome;

    fn fixture(json: &str) -> Vec<Comment> {
        serde_json::from_str(json).expect("fixture is comment JSON")
    }

    macro_rules! comments {
        ($name:literal) => {
            fixture(include_str!(concat!("../tests/fixtures/", $name)))
        };
    }

    fn issue_ref(text: &str) -> IssueRef {
        IssueRef::try_from(text.to_owned()).unwrap()
    }

    fn plain_issue(url: &str) -> IssueText<'_> {
        IssueText {
            url,
            body: "实现说明。",
            created_at: "2026-11-06T00:00:00Z",
        }
    }

    fn at(text: &str) -> Timestamp {
        text.parse().unwrap()
    }

    fn posted(id: u64, minute: u32, body: &str) -> Comment {
        Comment {
            id,
            body: body.to_owned(),
            html_url: format!("u{id}"),
            created_at: format!("2026-11-07T01:{minute:02}:00Z"),
        }
    }

    fn question(id: u64, minute: u32) -> Comment {
        posted(
            id,
            minute,
            "问题？\n\n<!-- meerkat:question {\"v\":1,\"tier\":\"simple\",\"session\":\"s\"} -->",
        )
    }

    fn open_questions(comments: &[Comment]) -> Vec<u64> {
        let issue = issue_ref("o/code#3");
        let timeline = question_timeline(
            plain_issue("https://github.com/o/code/issues/3"),
            comments,
            at("2026-11-07T02:00:00Z"),
        );
        open_escalations(&issue, &timeline)
            .iter()
            .map(|open| open.question)
            .collect()
    }

    #[test]
    fn a_later_council_reply_resolves_its_escalated_question_only() {
        let comments = [
            question(10, 0),
            question(11, 1),
            posted(12, 2, "<!-- meerkat:escalated {\"v\":1,\"question\":10,\"agenda\":\"o/agenda#4\"} -->"),
            posted(13, 3, "<!-- meerkat:escalated {\"v\":1,\"question\":11,\"agenda\":\"o/agenda#5\"} -->"),
            posted(14, 4, "<!-- meerkat:reply {\"v\":1,\"question\":10,\"decision\":\"o/agenda#4\"} -->"),
        ];
        assert_eq!(open_questions(&comments), vec![11]);
        let issue = issue_ref("o/code#3");
        let timeline = question_timeline(
            plain_issue("https://github.com/o/code/issues/3"),
            &comments,
            at("2026-11-07T02:00:00Z"),
        );
        let open = open_escalations(&issue, &timeline);
        assert_eq!(open[0].url, "u13");
        assert_eq!(open[0].agenda, issue_ref("o/agenda#5"));
    }

    #[test]
    fn a_later_replaced_resolves_its_escalated_question() {
        let comments = [
            question(10, 0),
            posted(12, 2, "<!-- meerkat:escalated {\"v\":1,\"question\":10,\"agenda\":\"o/agenda#4\"} -->"),
            posted(14, 4, "<!-- meerkat:replaced {\"v\":1,\"question\":10,\"by\":\"o/code#9\"} -->"),
        ];
        assert!(open_questions(&comments).is_empty());
    }

    #[test]
    fn an_escalated_without_its_question_is_invalid_not_open() {
        let comments = [posted(
            12,
            2,
            "<!-- meerkat:escalated {\"v\":1,\"question\":10,\"agenda\":\"o/agenda#4\"} -->",
        )];
        assert!(open_questions(&comments).is_empty());
        let timeline = question_timeline(
            plain_issue("https://github.com/o/code/issues/3"),
            &comments,
            at("2026-11-07T02:00:00Z"),
        );
        assert!(
            timeline
                .iter()
                .any(|item| matches!(item, TimelineItem::Invalid(_)))
        );
    }

    fn seats<'v>(version: &'v Version<'_>) -> Vec<&'v str> {
        version.ballots.iter().map(|b| b.seat.as_str()).collect()
    }

    fn cell<'v>(version: &'v Version, seat: &str, row: &str) -> Option<&'v VoteRow> {
        let at = version.draft.marker.rows.iter().position(|r| r.id == row)?;
        let ballot = version.ballots.iter().find(|b| b.seat == seat)?;
        ballot.cells[at].as_ref()
    }

    fn reasons<'r>(invalid: &'r [Invalid]) -> Vec<&'r str> {
        invalid.iter().map(|i| i.reason.as_str()).collect()
    }

    #[test]
    fn prose_drops_the_marker_line() {
        assert_eq!(prose("答复。\n\n<!-- meerkat:reply {} -->\n"), "答复。");
        assert_eq!(prose("<!-- meerkat:reply {} -->"), "");
        assert_eq!(prose(" plain\ntext \n"), "plain\ntext");
    }

    #[test]
    fn revision_round_splits_versions_by_round() {
        let comments = comments!("agenda-38-comments.json");
        let rounds = review_history(&comments);
        assert_eq!(rounds.iter().map(|r| r.number).collect::<Vec<_>>(), [1, 2]);
        for round in &rounds {
            assert!(round.invalid.is_empty(), "{:?}", round.invalid);
            assert!(matches!(
                round.events.as_slice(),
                [RoundEvent::Review(p)] if p.marker.round == round.number
            ));
        }

        let v1 = &rounds[0].versions[&1];
        assert_eq!(rounds[0].versions.len(), 1);
        assert_eq!(
            seats(v1),
            ["Coordination", "ClaudeHigh", "Argon", "LeadMentor"]
        );
        let opposed = cell(v1, "ClaudeHigh", "r1").unwrap();
        assert_eq!(opposed.choice, Choice::Oppose);
        assert!(
            opposed
                .counterexample
                .as_deref()
                .unwrap()
                .starts_with("notes list --limit 0")
        );
        assert_eq!(cell(v1, "Argon", "r1").unwrap().choice, Choice::Approve);
        assert!(v1.rulings.is_empty());

        let v2 = &rounds[1].versions[&2];
        assert_eq!(rounds[1].versions.len(), 1);
        assert_eq!(
            seats(v2),
            ["Argon", "ClaudeHigh", "Coordination", "LeadMentor"]
        );
        for ballot in &v2.ballots {
            let vote = ballot.cells[0].as_ref().unwrap();
            assert_eq!(vote.choice, Choice::Approve);
            assert!(vote.classification.as_deref().unwrap().starts_with("技术"));
            assert!(!ballot.reason().is_empty() && !ballot.reason().contains("<!-- meerkat:"));
        }
    }

    #[test]
    fn decision_of_a_revised_issue_is_the_last_version() {
        let comments = comments!("agenda-38-comments.json");
        let view = decision_view(&comments).unwrap();
        assert!(view.invalid.is_empty());
        let decision = &view.decision.marker;
        assert_eq!(decision.version, 2);
        assert_eq!(decision.rows.len(), 1);
        let row = &decision.rows[0];
        assert_eq!((row.row.as_str(), row.outcome), ("r1", Outcome::Passed));
        assert_eq!((row.approve, row.threshold), (4, 3));
        assert_eq!(
            decision.implementations,
            [issue_ref("mouriya-s-lab/meerkat-e2e-code#35")]
        );
        assert!(decision.superseded.is_empty());
        assert!(view.decision.text().starts_with("决策表第 2 版定案。"));
        assert!(
            view.decision
                .text()
                .ends_with("实现 issue：mouriya-s-lab/meerkat-e2e-code#35")
        );
    }

    #[test]
    fn ruling_marks_its_version_and_the_veto_keeps_its_citation() {
        let comments = comments!("agenda-44-comments.json");
        let rounds = review_history(&comments);
        assert_eq!(rounds.len(), 1);
        assert!(rounds[0].invalid.is_empty());
        let v1 = &rounds[0].versions[&1];
        let veto = cell(v1, "Argon", "r1").unwrap();
        assert_eq!(veto.choice, Choice::Veto);
        assert_eq!(veto.citation.as_deref(), Some("mouriya-s-lab/meerkat-e2e-agenda#18"));
        assert_eq!(veto.classification.as_deref(), Some("需求"));
        assert_eq!(v1.rulings[0].marker.seat, "LeadMentor");
        assert_eq!(v1.ruled("r1"), Some("需求"));
        assert_eq!(v1.ruled("r2"), None);

        let decision = decision_view(&comments).unwrap().decision.marker;
        let row = &decision.rows[0];
        assert_eq!(row.outcome, Outcome::Rejected);
        assert_eq!((row.approve, row.threshold), (3, 3));
        assert!(decision.implementations.is_empty());
    }

    #[test]
    fn ruling_in_a_revision_round_lands_on_that_round() {
        let comments = comments!("agenda-38-handbuilt-revision-ruling-comments.json");
        let rounds = review_history(&comments);
        assert_eq!(rounds.len(), 2);
        assert!(rounds[0].versions[&1].rulings.is_empty());
        assert_eq!(rounds[1].versions[&2].ruled("r1"), Some("技术"));
        assert!(rounds.iter().all(|r| r.invalid.is_empty()));
    }

    #[test]
    fn user_issue_lists_the_issue_it_supersedes() {
        let comments = comments!("agenda-40-comments.json");
        let old = issue_ref("mouriya-s-lab/meerkat-e2e-agenda#39");
        let rounds = review_history(&comments);
        assert_eq!(
            rounds[0].versions[&1].draft.marker.supersedes,
            std::slice::from_ref(&old)
        );
        let decision = decision_view(&comments).unwrap().decision.marker;
        assert_eq!(decision.superseded, [old]);
        assert!(decision.implementations.is_empty());
    }

    #[test]
    fn superseded_issue_shows_who_changed_it() {
        let comments = comments!("agenda-39-comments.json");
        let rounds = review_history(&comments);
        assert_eq!(rounds.len(), 1);
        match rounds[0].events.as_slice() {
            [RoundEvent::Superseded(superseded), RoundEvent::Review(_)] => {
                assert_eq!(
                    superseded.marker.by,
                    issue_ref("mouriya-s-lab/meerkat-e2e-agenda#40")
                );
            }
            other => panic!("{other:?}"),
        }
        assert!(rounds[0].versions.is_empty());
        assert_eq!(decision_view(&comments), None);
    }

    fn review(id: u64, minute: u32, event: &str, round: u32, error: &str) -> Comment {
        posted(
            id,
            minute,
            &format!(
                "<!-- meerkat:review {{\"v\":1,\"event\":\"{event}\",\"round\":{round},\"sessions\":[],\"prereq\":null,\"error\":{error}}} -->"
            ),
        )
    }

    #[test]
    fn a_round_whose_last_review_event_stops_it_is_stopped() {
        let comments = [
            review(1, 0, "started", 1, "null"),
            review(
                2,
                1,
                "failed",
                1,
                "\"vote sessions ended without a completion tool\"",
            ),
            review(3, 2, "resumed", 1, "null"),
            review(4, 3, "started", 2, "null"),
            review(
                5,
                4,
                "failed",
                2,
                "\"create issue in mouriya-s-lab/meerkat-e2e-code: GraphQL: Title can't be blank (createIssue)\"",
            ),
        ];
        let rounds = review_history(&comments);
        assert_eq!(rounds.len(), 2);
        assert!(stopped(&rounds[0]).is_none());
        let (stop, posted) = stopped(&rounds[1]).expect("round 2 stopped");
        assert_eq!(stop, Stop::Failed);
        assert_eq!(posted.comment.id, 5);
        assert!(
            posted
                .marker
                .error
                .as_deref()
                .unwrap()
                .contains("Title can't be blank")
        );
    }

    fn draft_v1(id: u64, minute: u32) -> Comment {
        posted(
            id,
            minute,
            r#"<!-- meerkat:draft {"v":1,"version":1,"rows":[{"id":"r1","what":"w","where":"x","how":"h","tradeoff":"t","category":"技术","missingDesign":false,"deliver":null},{"id":"r2","what":"w","where":"x","how":"h","tradeoff":"t","category":"技术","missingDesign":false,"deliver":null}],"supersedes":[],"resolve":null,"withdrawn":null} -->"#,
        )
    }

    #[test]
    fn rulings_on_one_version_merge_row_by_row() {
        let comments = [
            review(1, 0, "started", 1, "null"),
            draft_v1(2, 1),
            posted(3, 2, r#"<!-- meerkat:ruling {"v":1,"seat":"LeadMentor","version":1,"rows":[{"row":"r1","category":"需求"}]} -->"#),
            posted(4, 3, r#"<!-- meerkat:ruling {"v":1,"seat":"LeadMentor","version":1,"rows":[{"row":"r2","category":"技术"},{"row":"r1","category":"技术"}]} -->"#),
        ];
        let rounds = review_history(&comments);
        assert!(rounds[0].invalid.is_empty(), "{:?}", rounds[0].invalid);
        let v1 = &rounds[0].versions[&1];
        assert_eq!(v1.rulings.len(), 2);
        assert_eq!(v1.ruled("r1"), Some("技术"));
        assert_eq!(v1.ruled("r2"), Some("技术"));
    }

    #[test]
    fn a_blank_counterexample_is_a_plain_oppose() {
        let vote = |counterexample: &str| VoteRow {
            row: "r1".to_owned(),
            choice: Choice::Oppose,
            counterexample: Some(counterexample.to_owned()),
            citation: None,
            classification: None,
        };
        assert_eq!(Stance::of(Some(&vote("  \n\t"))), Stance::Oppose);
        assert_eq!(Stance::of(Some(&vote(""))), Stance::Oppose);
        assert_eq!(Stance::of(Some(&vote("notes list --limit 0"))), Stance::Counterexample);
    }

    #[test]
    fn no_phantom_first_round() {
        let decision_first = [
            posted(1, 0, r#"<!-- meerkat:decision {"v":1,"version":1,"rows":[],"impl":[],"superseded":[]} -->"#),
            review(2, 1, "started", 2, "null"),
        ];
        let rounds = review_history(&decision_first);
        assert_eq!(rounds.iter().map(|r| r.number).collect::<Vec<_>>(), vec![2]);
        let second_round_only = [review(1, 0, "started", 2, "null"), draft_v1(2, 1)];
        let rounds = review_history(&second_round_only);
        assert_eq!(rounds.len(), 1);
        assert_eq!(rounds[0].number, 2);
        assert!(rounds[0].versions.contains_key(&1));
    }

    #[test]
    fn interrupted_and_blocked_rounds_are_stopped_until_resumed() {
        let interrupted = [
            review(1, 0, "started", 1, "null"),
            review(2, 1, "interrupted", 1, "null"),
        ];
        let rounds = review_history(&interrupted);
        assert_eq!(
            stopped(&rounds[0]).map(|(stop, _)| stop),
            Some(Stop::Interrupted)
        );
        let blocked = [review(1, 0, "blocked", 1, "null")];
        let rounds = review_history(&blocked);
        assert_eq!(
            stopped(&rounds[0]).map(|(stop, _)| stop),
            Some(Stop::Blocked)
        );
        let running = [review(1, 0, "started", 1, "null")];
        assert!(stopped(&review_history(&running)[0]).is_none());
    }

    #[test]
    fn review_invalid_markers_are_kept_with_their_reason() {
        let comments = comments!("agenda-44-handbuilt-invalid-comments.json");
        let rounds = review_history(&comments);
        assert_eq!(rounds.len(), 1);
        let invalid = reasons(&rounds[0].invalid);
        assert_eq!(invalid.len(), 4, "{invalid:?}");
        assert!(invalid[0].starts_with("second meerkat:vote of seat Coordination on version 1 (first: https://github.com/mouriya-s-lab/meerkat-e2e-agenda/issues/44#issuecomment-6703721691)"));
        assert!(invalid[1].starts_with("meerkat:vote: unknown variant `abstain`"));
        assert_eq!(
            invalid[2],
            "meerkat:vote of seat Argon on version 7, which has no draft"
        );
        assert!(invalid[3].starts_with("meerkat:tally: unknown kind"));
        assert_eq!(
            rounds[0].invalid[0].comment_url,
            "https://github.com/mouriya-s-lab/meerkat-e2e-agenda/issues/44#issuecomment-6703721700"
        );
        let v1 = &rounds[0].versions[&1];
        assert_eq!(
            seats(v1),
            ["Coordination", "ClaudeHigh", "Argon", "LeadMentor"]
        );
        assert_eq!(
            cell(v1, "Coordination", "r1").unwrap().choice,
            Choice::Approve
        );

        let view = decision_view(&comments).unwrap();
        assert_eq!(
            view.decision.comment.html_url,
            "https://github.com/mouriya-s-lab/meerkat-e2e-agenda/issues/44#issuecomment-6703758516"
        );
        assert_eq!(
            reasons(&view.invalid),
            [
                "second meerkat:decision (first: https://github.com/mouriya-s-lab/meerkat-e2e-agenda/issues/44#issuecomment-6703758516)"
            ]
        );
    }

    fn resolved<'t>(
        item: &'t TimelineItem,
    ) -> (&'t QuestionThread<'t>, Option<&'t Escalated>, &'t Resolution<'t>) {
        match item {
            TimelineItem::Question(thread) => match &thread.progress {
                QuestionProgress::Resolved {
                    escalated,
                    resolution,
                } => (thread, escalated.as_ref().map(|e| &e.marker), resolution),
                open => panic!("{open:?}"),
            },
            other => panic!("{other:?}"),
        }
    }

    #[test]
    fn replies_pair_with_their_questions_between_impls() {
        let comments = comments!("code-20-comments.json");
        let issue = plain_issue("https://github.com/mouriya-s-lab/meerkat-e2e-code/issues/20");
        let items = question_timeline(issue, &comments, at("2026-11-07T01:00:00Z"));
        assert_eq!(items.len(), 5, "{items:?}");
        for (i, item) in items.iter().enumerate() {
            match (i % 2, item) {
                (0, TimelineItem::Impl(posted)) => {
                    assert_eq!(posted.comment.id, comments[i + i / 2].id)
                }
                (1, item) => {
                    let (thread, escalated, resolution) = resolved(item);
                    assert!(escalated.is_none());
                    let Resolution::Reply(reply) = resolution else {
                        panic!("{resolution:?}")
                    };
                    assert_eq!(reply.marker.question, thread.question.comment.id);
                    assert_eq!(reply.marker.decision, None);
                }
                (_, other) => panic!("{i}: {other:?}"),
            }
        }
        let TimelineItem::Impl(last) = &items[4] else {
            unreachable!()
        };
        assert_eq!(last.marker.session, "01a1b372-a9db-70fb-aae8-98da66ed931f");
        assert_eq!(last.marker.pid, 35853);
    }

    #[test]
    fn escalated_questions_carry_the_council_resolution() {
        let comments = comments!("code-3-comments.json");
        let issue = plain_issue("https://github.com/mouriya-s-lab/meerkat-e2e-code/issues/3");
        let items = question_timeline(issue, &comments, at("2026-11-07T08:00:00Z"));
        assert_eq!(items.len(), 5, "{items:?}");
        for item in &items[..2] {
            assert!(resolved(item).1.is_none());
        }
        for (item, agenda) in items[2..].iter().zip([31, 36, 43]) {
            let agenda = issue_ref(&format!("mouriya-s-lab/meerkat-e2e-agenda#{agenda}"));
            let (thread, escalated, resolution) = resolved(item);
            let escalated = escalated.unwrap();
            assert_eq!(
                (escalated.question, &escalated.agenda),
                (thread.question.comment.id, &agenda)
            );
            let Resolution::Reply(reply) = resolution else {
                panic!("{resolution:?}")
            };
            assert_eq!(reply.marker.question, thread.question.comment.id);
            assert_eq!(reply.marker.decision.as_ref(), Some(&agenda));
        }
    }

    #[test]
    fn escalated_open_question_waits_on_the_council() {
        let comments = comments!("code-16-comments.json");
        let issue = plain_issue("https://github.com/mouriya-s-lab/meerkat-e2e-code/issues/16");
        let items = question_timeline(issue, &comments, at("2026-11-07T01:17:25Z"));
        let [TimelineItem::Question(thread)] = items.as_slice() else {
            panic!("{items:?}")
        };
        let QuestionProgress::Open {
            waiting_on: WaitingOn::Council(escalated),
            age,
        } = &thread.progress
        else {
            panic!("{thread:?}")
        };
        assert_eq!(
            escalated.marker.agenda,
            issue_ref("mouriya-s-lab/meerkat-e2e-agenda#13")
        );
        assert_eq!(escalated.marker.question, thread.question.comment.id);
        assert_eq!(*age, SignedDuration::from_mins(90));
    }

    #[test]
    fn unresolved_question_waits_on_qa() {
        let comments = comments!("code-23-comments.json");
        let issue = plain_issue("https://github.com/mouriya-s-lab/meerkat-e2e-code/issues/23");
        let asked = at(&comments[0].created_at);
        let now = asked.checked_add(SignedDuration::from_secs(42)).unwrap();
        let items = question_timeline(issue, &comments, now);
        let [TimelineItem::Question(thread)] = items.as_slice() else {
            panic!("{items:?}")
        };
        assert_eq!(
            thread.progress,
            QuestionProgress::Open {
                waiting_on: WaitingOn::Qa,
                age: SignedDuration::from_secs(42)
            }
        );
    }

    #[test]
    fn replaced_and_replaces_point_at_each_other() {
        let old_comments = comments!("code-12-comments.json");
        let old_issue = plain_issue("https://github.com/mouriya-s-lab/meerkat-e2e-code/issues/12");
        let new_json: serde_json::Value =
            serde_json::from_str(include_str!("../tests/fixtures/code-13-issue.json")).unwrap();
        let new_issue = IssueText {
            url: new_json["html_url"].as_str().unwrap(),
            body: new_json["body"].as_str().unwrap(),
            created_at: new_json["created_at"].as_str().unwrap(),
        };
        let now = at("2026-11-07T08:00:00Z");

        let old = question_timeline(old_issue, &old_comments, now);
        let [item] = old.as_slice() else {
            panic!("{old:?}")
        };
        let (thread, escalated, resolution) = resolved(item);
        assert!(escalated.is_none());
        let Resolution::Replaced(replaced) = resolution else {
            panic!("{resolution:?}")
        };
        assert_eq!(replaced.marker.by, issue_ref("mouriya-s-lab/meerkat-e2e-code#13"));
        assert_eq!(replaced.marker.question, Some(thread.question.comment.id));

        let new = question_timeline(new_issue, &[], now);
        let [TimelineItem::Replaces { issue, marker }] = new.as_slice() else {
            panic!("{new:?}")
        };
        assert_eq!(marker.old, issue_ref("mouriya-s-lab/meerkat-e2e-code#12"));
        assert_eq!(marker.question, Some(thread.question.comment.id));
        assert_eq!(
            issue.url,
            "https://github.com/mouriya-s-lab/meerkat-e2e-code/issues/13"
        );
    }

    #[test]
    fn timeline_invalid_markers_are_kept_with_their_reason() {
        let comments = comments!("code-14-handbuilt-invalid-comments.json");
        let issue = plain_issue("https://github.com/mouriya-s-lab/meerkat-e2e-code/issues/14");
        let items = question_timeline(issue, &comments, at("2026-11-07T08:00:00Z"));
        assert_eq!(items.len(), 7, "{items:?}");
        let (_, _, resolution) = resolved(&items[0]);
        assert_eq!(resolution.comment().id, comments[1].id);
        let invalid: Vec<&Invalid> = items[1..]
            .iter()
            .map(|item| match item {
                TimelineItem::Invalid(invalid) => invalid,
                other => panic!("{other:?}"),
            })
            .collect();
        let first = "https://github.com/mouriya-s-lab/meerkat-e2e-code/issues/14#issuecomment-6698655483";
        let second = format!("second resolution of question 6698636994 (first: {first})");
        assert_eq!(invalid[0].reason, second);
        assert_eq!(invalid[1].reason, second);
        assert_eq!(
            invalid[2].reason,
            "resolves question 1234, which is no meerkat:question on this issue"
        );
        assert!(
            invalid[3]
                .reason
                .starts_with("meerkat:reply: invalid type: string"),
            "{}",
            invalid[3].reason
        );
        assert!(invalid[4].reason.starts_with("meerkat:nudge: unknown kind"));
        assert!(invalid[5].reason.starts_with("meerkat:question: "));
        for (invalid, comment) in invalid.iter().zip(&comments[2..]) {
            assert_eq!(invalid.comment_url, comment.html_url);
        }
    }

    #[test]
    fn replaces_in_a_comment_and_a_bad_body_marker_are_invalid() {
        let issue = IssueText {
            body: "正文\n\n<!-- meerkat:replaces {\"v\":1,\"old\":\"bad\",\"question\":null} -->",
            ..plain_issue("https://github.com/mouriya-s-lab/meerkat-e2e-code/issues/13")
        };
        let comments = [Comment {
            id: 2,
            body: "<!-- meerkat:replaces {\"v\":1,\"old\":\"o/c#1\",\"question\":null} -->".to_owned(),
            html_url: "https://github.com/mouriya-s-lab/meerkat-e2e-code/issues/13#issuecomment-2"
                .to_owned(),
            created_at: "2026-11-06T00:00:00Z".to_owned(),
        }];
        let items = question_timeline(issue, &comments, at("2026-11-07T08:00:00Z"));
        let [TimelineItem::Invalid(body), TimelineItem::Invalid(comment)] = items.as_slice() else {
            panic!("{items:?}")
        };
        assert!(body.reason.starts_with("meerkat:replaces: "));
        assert_eq!(
            comment.reason,
            "meerkat:replaces belongs in the issue body, not a comment"
        );
    }

    fn draft_row(id: &str, what: &str) -> DraftRow {
        DraftRow {
            id: id.to_owned(),
            what: what.to_owned(),
            where_: "cmd/notes list".to_owned(),
            how: "how".to_owned(),
            tradeoff: "tradeoff".to_owned(),
            category: "技术".to_owned(),
            missing_design: false,
            deliver: None,
        }
    }

    fn draft(version: u32, rows: Vec<DraftRow>) -> Draft {
        Draft {
            version,
            rows,
            supersedes: Vec::new(),
            resolve: None,
            withdrawn: None,
        }
    }

    fn test_session(
        kind: &str,
        label: &str,
        issue: Option<&str>,
        started_at: &str,
        state: SessionState,
    ) -> Session {
        Session {
            id: format!("{kind}-{started_at}"),
            kind: kind.to_owned(),
            label: label.to_owned(),
            model: "model".to_owned(),
            started_at: started_at.to_owned(),
            ended_at: None,
            state,
            error: None,
            reference: issue.map(issue_ref),
            parent: None,
            usage: None,
        }
    }

    #[test]
    fn every_cell_glyph_maps_to_its_stance() {
        let vote = |choice, counterexample: Option<&str>| {
            Some(VoteRow {
                row: "r1".to_owned(),
                choice,
                counterexample: counterexample.map(str::to_owned),
                citation: None,
                classification: None,
            })
        };
        assert_eq!(Stance::of(None), Stance::Pending);
        assert_eq!(
            Stance::of(vote(Choice::Approve, None).as_ref()),
            Stance::Approve
        );
        assert_eq!(
            Stance::of(vote(Choice::Oppose, None).as_ref()),
            Stance::Oppose
        );
        assert_eq!(
            Stance::of(vote(Choice::Oppose, Some("counter")).as_ref()),
            Stance::Counterexample
        );
        assert_eq!(Stance::of(vote(Choice::Veto, None).as_ref()), Stance::Veto);
        assert_eq!(
            Stance::of(vote(Choice::Veto, Some("counter")).as_ref()),
            Stance::Veto
        );
    }

    #[test]
    fn tally_counts_each_glyph_once_and_skips_missing_cells() {
        let comments = comments!("agenda-38-comments.json");
        let rounds = review_history(&comments);
        assert_eq!(
            rounds[0].versions[&1].tally(0),
            RowTally {
                approve: 3,
                oppose: 0,
                veto: 0,
                counterexample: 1,
                voted: 4
            }
        );
        assert_eq!(
            rounds[1].versions[&2].tally(0),
            RowTally {
                approve: 4,
                voted: 4,
                ..RowTally::default()
            }
        );
        assert_eq!(rounds[0].versions[&1].tally(7), RowTally::default());
    }

    #[test]
    fn objectors_lists_only_the_seats_that_pushed_back() {
        let comments = comments!("agenda-38-comments.json");
        let rounds = review_history(&comments);
        assert_eq!(rounds[0].versions[&1].objectors("r1"), ["ClaudeHigh"]);
        assert!(rounds[0].versions[&1].objectors("r9").is_empty());
        assert!(rounds[1].versions[&2].objectors("r1").is_empty());

        let vetoed = comments!("agenda-44-comments.json");
        let vetoed_rounds = review_history(&vetoed);
        assert_eq!(vetoed_rounds[0].versions[&1].objectors("r1"), ["Argon"]);
    }

    #[test]
    fn versions_lists_each_rounds_version_with_its_round() {
        let comments = comments!("agenda-38-comments.json");
        let rounds = review_history(&comments);
        let ordered: Vec<(u32, u32)> = versions(&rounds)
            .iter()
            .map(|(round, version)| (*round, version.draft.marker.version))
            .collect();
        assert_eq!(ordered, [(1, 1), (2, 2)]);
    }

    #[test]
    fn the_track_revises_each_version_after_the_first() {
        let comments = comments!("agenda-38-comments.json");
        let rounds = review_history(&comments);
        let track = steps(&rounds);
        assert_eq!(
            track,
            [
                Step::Draft {
                    round: 1,
                    version: 1
                },
                Step::Revision { from: 1, to: 2 },
                Step::Draft {
                    round: 2,
                    version: 2
                },
            ]
        );
        assert_eq!(track[1].version(), 1);
        assert_eq!(track[1].changed(), 2);
        assert_eq!(track[0].version(), track[0].changed());

        let single = comments!("agenda-44-comments.json");
        let single_rounds = review_history(&single);
        assert_eq!(
            steps(&single_rounds),
            [Step::Draft {
                round: 1,
                version: 1
            }]
        );
    }

    #[test]
    fn a_revision_marks_the_row_it_rewrote() {
        let comments = comments!("agenda-38-comments.json");
        let rounds = review_history(&comments);
        let old = &rounds[0].versions[&1].draft.marker;
        let new = &rounds[1].versions[&2].draft.marker;
        let changes = draft_changes(old, new);
        let [
            RowChange::Changed {
                old: before,
                new: after,
            },
        ] = changes.as_slice()
        else {
            panic!("{changes:?}")
        };
        assert_eq!(before.id, "r1");
        assert_ne!(before.what, after.what);
    }

    #[test]
    fn hand_built_drafts_show_same_changed_added_and_removed() {
        let old = draft(
            1,
            vec![
                draft_row("r1", "same"),
                draft_row("r2", "was"),
                draft_row("r3", "gone"),
            ],
        );
        let new = draft(
            2,
            vec![
                draft_row("r1", "same"),
                draft_row("r2", "is"),
                draft_row("r4", "new"),
            ],
        );
        let changes = draft_changes(&old, &new);
        assert_eq!(changes.len(), 4);
        assert!(matches!(&changes[0], RowChange::Same(row) if row.id == "r1"));
        assert!(matches!(&changes[1], RowChange::Changed { old, new }
                if old.id == "r2" && new.id == "r2" && old.what != new.what));
        assert!(matches!(&changes[2], RowChange::Added(row) if row.id == "r4"));
        assert!(matches!(&changes[3], RowChange::Removed(row) if row.id == "r3"));
    }

    #[test]
    fn a_session_starting_on_a_rounds_start_belongs_to_it() {
        let comments = comments!("agenda-38-comments.json");
        let rounds = review_history(&comments);
        let ms = |text: &str| time::parse_ms(text).unwrap();
        assert_eq!(round_of(&rounds, ms("2026-11-07T06:44:38Z")), 2);
        assert_eq!(round_of(&rounds, ms("2026-11-07T06:39:31Z")), 1);
        assert_eq!(round_of(&rounds, ms("2026-11-07T06:40:00Z")), 1);
        assert_eq!(round_of(&rounds, ms("2026-11-07T07:00:00Z")), 2);
        assert_eq!(round_of(&[], ms("2026-11-07T07:00:00Z")), 1);
    }

    #[test]
    fn an_open_question_outranks_a_running_agent() {
        let waiting = comments!("code-16-comments.json");
        let timeline = question_timeline(
            plain_issue("https://github.com/mouriya-s-lab/meerkat-e2e-code/issues/16"),
            &waiting,
            at("2026-11-07T08:00:00Z"),
        );
        let summary = impl_summary(false, true, Some(&timeline));
        assert_eq!(summary.group, ImplGroup::Waiting);
        assert_eq!(summary.last_impl, None);
        assert_eq!(
            summary.open_question,
            Some(OpenQuestion {
                council: Some(issue_ref("mouriya-s-lab/meerkat-e2e-agenda#13")),
                since: "2026-11-06T23:47:25Z".to_owned(),
            })
        );

        let qa = comments!("code-23-comments.json");
        let qtimeline = question_timeline(
            plain_issue("https://github.com/mouriya-s-lab/meerkat-e2e-code/issues/23"),
            &qa,
            at("2026-11-07T08:00:00Z"),
        );
        let qsummary = impl_summary(false, false, Some(&qtimeline));
        assert_eq!(qsummary.group, ImplGroup::Waiting);
        assert_eq!(
            qsummary.open_question,
            Some(OpenQuestion {
                council: None,
                since: "2026-11-07T03:58:55Z".to_owned()
            })
        );
    }

    #[test]
    fn resolved_questions_with_an_agent_session_are_running_until_closed() {
        let comments = comments!("code-20-comments.json");
        let timeline = question_timeline(
            plain_issue("https://github.com/mouriya-s-lab/meerkat-e2e-code/issues/20"),
            &comments,
            at("2026-11-07T01:00:00Z"),
        );
        let running = impl_summary(false, false, Some(&timeline));
        assert_eq!(running.group, ImplGroup::Running);
        assert_eq!(
            running.last_impl,
            Some((
                "01a1b372-a9db-70fb-aae8-98da66ed931f".to_owned(),
                "2026-11-07T00:39:59Z".to_owned()
            ))
        );
        assert_eq!(running.open_question, None);
        assert_eq!(
            impl_summary(true, false, Some(&timeline)).group,
            ImplGroup::Done
        );
    }

    #[test]
    fn no_timeline_and_no_agent_is_todo() {
        let todo = impl_summary(false, false, None);
        assert_eq!(
            todo,
            ImplSummary {
                group: ImplGroup::Todo,
                last_impl: None,
                open_question: None
            }
        );
        assert_eq!(impl_summary(false, true, None).group, ImplGroup::Running);
        let empty: Vec<TimelineItem<'_>> = Vec::new();
        assert_eq!(
            impl_summary(false, false, Some(&empty)).group,
            ImplGroup::Todo
        );
    }

    #[test]
    fn an_unresolved_escalation_waits_on_its_agenda_issue() {
        let comments = comments!("code-16-comments.json");
        let issue = issue_ref("mouriya-s-lab/meerkat-e2e-code#16");
        let timeline = question_timeline(
            plain_issue("https://github.com/mouriya-s-lab/meerkat-e2e-code/issues/16"),
            &comments,
            at("2026-11-07T01:17:25Z"),
        );
        let open = open_escalations(&issue, &timeline);
        assert_eq!(open.len(), 1);
        assert_eq!(open[0].issue, issue);
        assert_eq!(open[0].question, 6698892101);
        assert_eq!(open[0].agenda, issue_ref("mouriya-s-lab/meerkat-e2e-agenda#13"));
        assert_eq!(open[0].created_at, "2026-11-06T23:48:15Z");
        assert!(open[0].url.ends_with("#issuecomment-6698906382"));
    }

    #[test]
    fn resolved_and_never_escalated_questions_leave_nothing_open() {
        let resolved = comments!("code-3-comments.json");
        let issue = issue_ref("mouriya-s-lab/meerkat-e2e-code#3");
        let timeline = question_timeline(
            plain_issue("https://github.com/mouriya-s-lab/meerkat-e2e-code/issues/3"),
            &resolved,
            at("2026-11-07T08:00:00Z"),
        );
        assert!(open_escalations(&issue, &timeline).is_empty());

        let plain = comments!("code-23-comments.json");
        let pissue = issue_ref("mouriya-s-lab/meerkat-e2e-code#23");
        let ptimeline = question_timeline(
            plain_issue("https://github.com/mouriya-s-lab/meerkat-e2e-code/issues/23"),
            &plain,
            at("2026-11-07T08:00:00Z"),
        );
        assert!(open_escalations(&pissue, &ptimeline).is_empty());
    }

    #[test]
    fn the_seat_is_the_label_word_after_the_kind() {
        let issue = "mouriya-s-lab/meerkat-e2e-agenda#38";
        let vote = test_session(
            "vote",
            "vote Argon mouriya-s-lab/meerkat-e2e-agenda#38",
            Some(issue),
            "2026-11-07T06:49:00Z",
            SessionState::Done,
        );
        assert_eq!(council_seat(&vote), Some("Argon"));
        let kind_mismatch = test_session(
            "draft",
            "vote Argon mouriya-s-lab/meerkat-e2e-agenda#38",
            Some(issue),
            "2026-11-07T06:50:00Z",
            SessionState::Done,
        );
        assert_eq!(council_seat(&kind_mismatch), None);
        let seatless = test_session(
            "vote",
            "vote",
            Some(issue),
            "2026-11-07T06:50:00Z",
            SessionState::Done,
        );
        assert_eq!(council_seat(&seatless), None);
        let ref_as_seat = test_session(
            "vote",
            "vote mouriya-s-lab/meerkat-e2e-agenda#38 extra",
            Some(issue),
            "2026-11-07T06:50:00Z",
            SessionState::Done,
        );
        assert_eq!(council_seat(&ref_as_seat), None);
        let unlinked = test_session(
            "vote",
            "vote Argon mouriya-s-lab/meerkat-e2e-agenda#38",
            None,
            "2026-11-07T06:50:00Z",
            SessionState::Done,
        );
        assert_eq!(council_seat(&unlinked), Some("Argon"));
    }

    #[test]
    fn sessions_group_by_round_with_drafts_before_votes() {
        let comments = comments!("agenda-38-comments.json");
        let rounds = review_history(&comments);
        let issue = issue_ref("mouriya-s-lab/meerkat-e2e-agenda#38");
        let sessions = [
            test_session(
                "vote",
                "vote Argon mouriya-s-lab/meerkat-e2e-agenda#38",
                Some("mouriya-s-lab/meerkat-e2e-agenda#38"),
                "2026-11-07T06:49:00Z",
                SessionState::Done,
            ),
            test_session(
                "draft",
                "draft Argon mouriya-s-lab/meerkat-e2e-agenda#38",
                Some("mouriya-s-lab/meerkat-e2e-agenda#38"),
                "2026-11-07T06:50:00Z",
                SessionState::Done,
            ),
            test_session(
                "vote",
                "vote ClaudeHigh mouriya-s-lab/meerkat-e2e-agenda#38",
                Some("mouriya-s-lab/meerkat-e2e-agenda#38"),
                "2026-11-07T06:40:00Z",
                SessionState::Done,
            ),
            test_session(
                "vote",
                "vote Argon mouriya-s-lab/meerkat-e2e-agenda#44",
                Some("mouriya-s-lab/meerkat-e2e-agenda#44"),
                "2026-11-07T06:49:00Z",
                SessionState::Done,
            ),
            test_session(
                "vote",
                "vote LeadMentor mouriya-s-lab/meerkat-e2e-agenda#38",
                Some("mouriya-s-lab/meerkat-e2e-agenda#38"),
                "soon",
                SessionState::Running,
            ),
        ];
        let by_round = round_sessions(&rounds, &issue, &sessions);
        assert_eq!(by_round.keys().copied().collect::<Vec<_>>(), [1, 2]);
        assert_eq!(by_round[&1].len(), 1);
        assert_eq!(council_seat(by_round[&1][0]), Some("ClaudeHigh"));
        let round2: Vec<&str> = by_round[&2]
            .iter()
            .map(|s| council_seat(s).unwrap())
            .collect();
        assert_eq!(round2, ["Argon", "Argon", "LeadMentor"]);
        assert_eq!(by_round[&2][0].kind, "draft");
    }

    #[test]
    fn sessions_follow_the_workflow_then_their_real_start() {
        let issue = issue_ref("mouriya-s-lab/meerkat-e2e-agenda#38");
        let at = |kind: &str, seat: &str, started: &str| {
            test_session(
                kind,
                &format!("{kind} {seat} mouriya-s-lab/meerkat-e2e-agenda#38"),
                Some("mouriya-s-lab/meerkat-e2e-agenda#38"),
                started,
                SessionState::Done,
            )
        };
        let sessions = [
            at("arbitrate", "LeadMentor", "2026-11-07T06:59:00Z"),
            at("vote", "Argon", "2026-11-07T06:51:00.5Z"),
            at("vote", "ClaudeHigh", "2026-11-07T06:51:00Z"),
            at("revise", "Coordination", "2026-11-07T06:50:00Z"),
        ];
        let by_round = round_sessions(&[], &issue, &sessions);
        let order: Vec<(&str, &str)> = by_round
            .values()
            .flatten()
            .map(|s| (s.kind.as_str(), council_seat(s).unwrap()))
            .collect();
        assert_eq!(
            order,
            [
                ("revise", "Coordination"),
                ("vote", "ClaudeHigh"),
                ("vote", "Argon"),
                ("arbitrate", "LeadMentor")
            ]
        );
    }

    #[test]
    fn each_seat_shows_its_ballot_or_its_latest_vote_session() {
        let comments = comments!("agenda-38-comments.json");
        let rounds = review_history(&comments);
        let version = &rounds[0].versions[&1];
        let sessions = [
            test_session(
                "vote",
                "vote Argon mouriya-s-lab/meerkat-e2e-agenda#38",
                Some("mouriya-s-lab/meerkat-e2e-agenda#38"),
                "2026-11-07T06:40:00Z",
                SessionState::Done,
            ),
            test_session(
                "vote",
                "vote Argon mouriya-s-lab/meerkat-e2e-agenda#38",
                Some("mouriya-s-lab/meerkat-e2e-agenda#38"),
                "2026-11-07T06:41:00Z",
                SessionState::Done,
            ),
            test_session(
                "vote",
                "vote Scout mouriya-s-lab/meerkat-e2e-agenda#38",
                Some("mouriya-s-lab/meerkat-e2e-agenda#38"),
                "2026-11-07T06:41:00Z",
                SessionState::Running,
            ),
            test_session(
                "vote",
                "vote Rookie mouriya-s-lab/meerkat-e2e-agenda#38",
                Some("mouriya-s-lab/meerkat-e2e-agenda#38"),
                "2026-11-07T06:41:00Z",
                SessionState::Failed,
            ),
            test_session(
                "vote",
                "vote Observer mouriya-s-lab/meerkat-e2e-agenda#38",
                Some("mouriya-s-lab/meerkat-e2e-agenda#38"),
                "2026-11-07T06:41:00Z",
                SessionState::Done,
            ),
            test_session(
                "draft",
                "draft Drafty mouriya-s-lab/meerkat-e2e-agenda#38",
                Some("mouriya-s-lab/meerkat-e2e-agenda#38"),
                "2026-11-07T06:41:00Z",
                SessionState::Running,
            ),
        ];
        let refs: Vec<&Session> = sessions.iter().collect();
        let pending = ["Observer".to_owned(), "Queued".to_owned()];
        let columns = seat_columns(version, &refs, &pending);
        let states: Vec<(&str, SeatState)> = columns.iter().map(|c| (c.seat, c.state)).collect();
        assert_eq!(
            states,
            [
                ("Coordination", SeatState::Voted),
                ("ClaudeHigh", SeatState::Voted),
                ("Argon", SeatState::Voted),
                ("LeadMentor", SeatState::Voted),
                ("Scout", SeatState::Running),
                ("Rookie", SeatState::Failed),
                ("Observer", SeatState::Pending),
                ("Queued", SeatState::Pending),
            ]
        );
        let argon = columns.iter().find(|c| c.seat == "Argon").unwrap();
        assert_eq!(argon.session.unwrap().started_at, "2026-11-07T06:41:00Z");
        assert!(argon.ballot.is_some());
        let queued = columns.iter().find(|c| c.seat == "Queued").unwrap();
        assert!(queued.ballot.is_none() && queued.session.is_none());
        assert!(queued.cell(0).is_none());
        assert!(columns.iter().all(|c| c.seat != "Drafty"));
    }
}
