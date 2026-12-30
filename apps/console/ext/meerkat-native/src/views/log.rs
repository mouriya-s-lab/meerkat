use nsh_core::prelude::*;
use serde::Serialize;
use ts_rs::TS;

use super::{SourceState, shell::ProgramId};
use crate::{
    config::Digest,
    console::{Console, Ready, Slot},
    digest,
    programs::{Program, UsageView},
    time::parse_ms,
};

pub const LOG_SLOTS: usize = 8;

#[derive(Debug, Clone, Default, PartialEq)]
pub struct LogStore {
    slots: Vec<((Program, String), Slot<SessionRecord>)>,
    seq: u64,
}

impl LogStore {
    fn position(&self, program: Program, id: &str) -> Option<usize> {
        self.slots
            .iter()
            .position(|((p, key), _)| *p == program && key == id)
    }

    pub(crate) fn begin(&mut self, program: Program, id: &str) -> u64 {
        let entry = if let Some(index) = self.position(program, id) {
            self.slots.remove(index)
        } else {
            if self.slots.len() == LOG_SLOTS {
                self.slots.remove(0);
            }
            ((program, id.to_owned()), Slot::default())
        };
        let (key, mut slot) = entry;
        self.seq += 1;
        slot.meta.seq = self.seq;
        slot.meta.loading = true;
        self.slots.push((key, slot));
        self.seq
    }

    pub(crate) fn pending(&mut self, seq: u64) -> Option<&mut Slot<SessionRecord>> {
        self.slots
            .iter_mut()
            .map(|(_, slot)| slot)
            .find(|slot| slot.meta.seq == seq)
    }
}

pub fn session_log<'a>(
    ready: &'a Ready,
    program: Program,
    id: &str,
) -> Option<&'a Slot<SessionRecord>> {
    let store = &ready.store.logs;
    store.position(program, id).map(|i| &store.slots[i].1)
}

impl From<ProgramId> for Program {
    fn from(id: ProgramId) -> Self {
        match id {
            ProgramId::Council => Self::Council,
            ProgramId::Qa => Self::Qa,
        }
    }
}

#[derive(Debug, Clone, PartialEq)]
pub struct SessionRecord {
    pub log: digest::SessionDigest,
    pub raw: RawTail,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
#[ts(rename = "RawLogView")]
pub struct RawTail {
    pub text: String,
    pub skipped_bytes: usize,
    pub total_bytes: usize,
    pub total_lines: usize,
}

impl SessionRecord {
    pub(crate) fn parse(bytes: &[u8], rules: &Digest) -> Self {
        let log = digest::parse(bytes, rules);
        let max = rules.max_bytes.get() as usize;
        let line_start = log.truncated.map_or(0, |cut| cut.skipped);
        let start = line_start.max(bytes.len().saturating_sub(max));
        let tail = &bytes[start..];
        let decoded = String::from_utf8_lossy(tail);
        let (text, skipped_bytes) = if decoded.len() <= max {
            (decoded.into_owned(), start)
        } else {
            let cut = decoded.ceil_char_boundary(decoded.len() - max);
            let mut remaining = cut;
            let mut skipped = start;
            for chunk in tail.utf8_chunks() {
                let valid = chunk.valid().len().min(remaining);
                remaining -= valid;
                skipped += valid;
                if remaining == 0 {
                    break;
                }
                skipped += chunk.invalid().len();
                remaining -= char::REPLACEMENT_CHARACTER.len_utf8();
                if remaining == 0 {
                    break;
                }
            }
            (decoded[cut..].to_owned(), skipped)
        };
        Self {
            log,
            raw: RawTail {
                text,
                skipped_bytes,
                total_bytes: bytes.len(),
                total_lines: bytes.split_inclusive(|&b| b == b'\n').count(),
            },
        }
    }
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct SessionLogView {
    pub state: SourceState,
    pub log: Option<SessionDigestView>,
    pub raw: Option<RawTail>,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct SessionDigestView {
    pub entries: Vec<LogEntryView>,
    pub truncated: Option<TruncationView>,
    pub unreadable: usize,
    pub usage: Option<UsageView>,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct TruncationView {
    pub total: usize,
    pub skipped: usize,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct LogEntryView {
    pub at: Option<f64>,
    pub item: LogItemView,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(tag = "kind", rename_all = "camelCase")]
pub enum LogItemView {
    Opening {
        body: LogBodyView,
    },
    RunnerPrompt {
        body: LogBodyView,
    },
    AssistantText {
        text: String,
    },
    ToolCall {
        name: String,
        args: String,
        result: Option<ToolResultView>,
    },
    Folded {
        name: String,
        count: usize,
    },
    LlmError {
        error: String,
    },
    Retry {
        attempt: u32,
        status: RetryStatusView,
        error: String,
    },
    Continuation {
        body: LogBodyView,
    },
    Meta {
        meta: LogMetaView,
    },
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(tag = "kind", rename_all = "camelCase")]
pub enum LogBodyView {
    Text { text: String },
    Json { text: String },
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct ToolResultView {
    pub body: LogBodyView,
    pub is_error: bool,
    pub at: Option<f64>,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub enum RetryStatusView {
    Recovered,
    Superseded,
}

#[derive(Debug, Clone, PartialEq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct LogMetaView {
    pub kind: String,
    pub reference: Option<String>,
    pub seat: Option<String>,
    pub prewarm: Option<String>,
    pub model: Option<String>,
    pub round: Option<u32>,
    pub version: Option<u32>,
}

impl From<&digest::Body> for LogBodyView {
    fn from(body: &digest::Body) -> Self {
        match body {
            digest::Body::Text(text) => Self::Text { text: text.clone() },
            digest::Body::Json(value) => Self::Json {
                text: format!("{value:#}"),
            },
        }
    }
}

impl From<&digest::DigestItem> for LogItemView {
    fn from(item: &digest::DigestItem) -> Self {
        use digest::DigestItem as Item;
        match item {
            Item::Opening(body) => Self::Opening { body: body.into() },
            Item::RunnerPrompt(body) => Self::RunnerPrompt { body: body.into() },
            Item::AssistantText(text) => Self::AssistantText { text: text.clone() },
            Item::ToolCall { name, args, result } => Self::ToolCall {
                name: name.clone(),
                args: format!("{args:#}"),
                result: result.as_ref().map(|r| ToolResultView {
                    body: (&r.body).into(),
                    at: parse_ms(&r.at),
                    is_error: r.is_error,
                }),
            },
            Item::Folded { name, count } => Self::Folded {
                name: name.clone(),
                count: *count,
            },
            Item::LlmError(error) => Self::LlmError {
                error: error.clone(),
            },
            Item::Retry {
                attempt,
                status,
                error,
            } => Self::Retry {
                attempt: *attempt,
                status: match status {
                    digest::RetryStatus::Recovered => RetryStatusView::Recovered,
                    digest::RetryStatus::Superseded => RetryStatusView::Superseded,
                },
                error: error.clone(),
            },
            Item::Continuation(body) => Self::Continuation { body: body.into() },
            Item::Meta(m) => Self::Meta {
                meta: LogMetaView {
                    kind: m.kind.clone(),
                    reference: m.reference.clone(),
                    seat: m.seat.clone(),
                    prewarm: m.prewarm.clone(),
                    model: m.model.clone(),
                    round: m.round,
                    version: m.version,
                },
            },
        }
    }
}

impl From<&digest::SessionDigest> for SessionDigestView {
    fn from(log: &digest::SessionDigest) -> Self {
        Self {
            entries: log
                .entries
                .iter()
                .map(|e| LogEntryView {
                    at: parse_ms(&e.at),
                    item: (&e.item).into(),
                })
                .collect(),
            truncated: log.truncated.map(|t| TruncationView {
                total: t.total,
                skipped: t.skipped,
            }),
            unreadable: log.unreadable,
            usage: log.usage.map(UsageView::from),
        }
    }
}

fn build(slot: Option<&Slot<SessionRecord>>) -> SessionLogView {
    let record = slot.and_then(Slot::data);
    SessionLogView {
        state: slot.map_or_else(|| Slot::<SessionRecord>::default().state(), Slot::state),
        log: record.map(|r| (&r.log).into()),
        raw: record.map(|r| r.raw.clone()),
    }
}

crate::js_out!(SessionLogView);

#[module]
pub struct Log;

#[module]
impl Log {
    pub fn view(console: Instance<Console>, program: ProgramId, id: String) -> SessionLogView {
        console.with(|c| build(c.ready().and_then(|r| session_log(r, program.into(), &id))))
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn rules(max: u32) -> Digest {
        Digest {
            max_bytes: max.try_into().unwrap(),
            keep_tools: vec!["meerkat_prewarm_ready".to_owned().try_into().unwrap()],
            fold_tools: vec![],
            show_assistant_text: true,
        }
    }

    #[test]
    fn raw_tail_preserves_whole_lines_when_they_fit() {
        let record = SessionRecord::parse(b"header\nfirst\nlast\n", &rules(9));
        assert_eq!(record.raw.text, "last\n");
        assert_eq!((record.raw.skipped_bytes, record.raw.total_bytes), (13, 18));
        assert_eq!(record.raw.total_lines, 3);
    }

    #[test]
    fn oversized_last_line_is_digested_whole_but_raw_is_bounded() {
        let bytes =
            br#"{"type":"message","timestamp":"","message":{"role":"user","content":"opening"}}"#;
        let record = SessionRecord::parse(bytes, &rules(8));
        assert!(
            matches!(&record.log.entries[0].item, digest::DigestItem::Opening(digest::Body::Text(s)) if s == "opening")
        );
        assert_eq!(record.raw.text.as_bytes(), &bytes[bytes.len() - 8..]);
        assert_eq!(record.raw.skipped_bytes, bytes.len() - 8);
        assert_eq!(record.raw.total_bytes, bytes.len());
    }

    #[test]
    fn lossy_tail_counts_source_bytes_but_limits_display_bytes() {
        let record = SessionRecord::parse(b"head\n\xff\xff\xffok", &rules(6));
        assert_eq!(record.raw.text, "�ok");
        assert_eq!((record.raw.skipped_bytes, record.raw.total_bytes), (7, 10));
        assert_eq!(record.raw.total_lines, 2);
    }

    #[test]
    fn the_ninth_key_evicts_the_oldest_load_not_the_oldest_insertion() {
        let p = Program::Council;
        let mut store = LogStore::default();
        let first = store.begin(p, "0");
        let oldest = store.begin(p, "1");
        for i in 2..LOG_SLOTS {
            store.begin(p, &i.to_string());
        }
        store.begin(p, "0");
        store.begin(Program::Qa, "0");
        assert_eq!(store.slots.len(), 8);
        assert!(store.position(p, "0").is_some());
        assert!(store.position(p, "1").is_none());
        assert!(store.pending(first).is_none());
        let current = store.begin(p, "1");
        assert!(store.pending(oldest).is_none());
        assert!(store.pending(current).unwrap().state().loading);
    }

    #[test]
    fn recorded_tool_results_and_recovered_retries_reach_the_view() {
        let convert = |bytes: &[u8]| SessionDigestView::from(&digest::parse(bytes, &rules(u32::MAX)));
        let prewarm = convert(include_bytes!("../../tests/fixtures/qa-prewarm.jsonl"));
        assert!(prewarm.entries.iter().any(|e| matches!(&e.item, LogItemView::ToolCall { name, args, result: Some(r) }
            if name == "meerkat_prewarm_ready" && args.starts_with("{\n  ") && e.at.is_some() && r.at == Some(1794001638739.0)
                && !r.is_error && matches!(&r.body, LogBodyView::Text { text } if text == "recorded"))));
        let retry = convert(include_bytes!(
            "../../tests/fixtures/omp-retry-recovered.jsonl"
        ));
        assert!(retry.entries.iter().any(|e| matches!(&e.item, LogItemView::Retry { attempt: 1, status: RetryStatusView::Recovered, error } if !error.is_empty())));
    }
}
