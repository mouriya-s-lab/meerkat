
use std::collections::HashMap;

use jiff::Timestamp;
use serde::Deserialize;

use crate::{config::Digest as Rules, programs::Usage};

#[derive(Debug, Clone, PartialEq)]
pub struct SessionDigest {
    pub entries: Vec<Entry>,
    pub truncated: Option<Truncation>,
    pub unreadable: usize,
    pub usage: Option<Usage>,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub struct Truncation {
    pub total: usize,
    pub skipped: usize,
}

#[derive(Debug, Clone, PartialEq)]
pub struct Entry {
    pub at: String,
    pub item: DigestItem,
}

#[derive(Debug, Clone, PartialEq)]
pub enum DigestItem {
    Opening(Body),
    RunnerPrompt(Body),
    AssistantText(String),
    ToolCall {
        name: String,
        args: serde_json::Value,
        result: Option<ToolOutput>,
    },
    Folded { name: String, count: usize },
    LlmError(String),
    Retry {
        attempt: u32,
        status: RetryStatus,
        error: String,
    },
    Continuation(Body),
    Meta(MeerkatMeta),
}

#[derive(Debug, Clone, PartialEq)]
pub struct ToolOutput {
    pub body: Body,
    pub is_error: bool,
    pub at: String,
}

#[derive(Debug, Clone, PartialEq)]
pub enum Body {
    Text(String),
    Json(serde_json::Value),
}

impl Body {
    pub fn of(text: String) -> Self {
        let trimmed = text.trim_start();
        if trimmed.starts_with(['{', '['])
            && let Ok(value) = serde_json::from_str::<serde_json::Value>(&text)
        {
            return Body::Json(value);
        }
        Body::Text(text)
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum RetryStatus {
    Recovered,
    Superseded,
}

#[derive(Debug, Clone, PartialEq, Eq, Deserialize)]
pub struct MeerkatMeta {
    pub kind: String,
    #[serde(rename = "ref")]
    pub reference: Option<String>,
    pub seat: Option<String>,
    pub prewarm: Option<String>,
    pub model: Option<String>,
    pub round: Option<u32>,
    pub version: Option<u32>,
}

pub fn tail_start(record: &[u8], max: usize) -> usize {
    if record.len() <= max {
        return 0;
    }
    let from = record.len() - max;
    if record[from - 1] == b'\n' {
        return from;
    }
    let body_end = record.len() - usize::from(record.last() == Some(&b'\n'));
    match record[from..body_end].iter().position(|&b| b == b'\n') {
        Some(at) => from + at + 1,
        None => record[..from].iter().rposition(|&b| b == b'\n').map_or(0, |at| at + 1),
    }
}

pub fn parse(record: &[u8], rules: &Rules) -> SessionDigest {
    let start = tail_start(record, rules.max_bytes.get() as usize);
    let truncated = (start > 0).then_some(Truncation {
        total: record.len(),
        skipped: start,
    });
    let tail = &record[start..];
    let mut log = Reducer {
        rules,
        forked_at: header_time(record),
        entries: Vec::new(),
        calls: HashMap::new(),
        opened: truncated.is_some(),
        unreadable: 0,
        tokens: (0, 0, 0),
    };
    for line in tail.split(|&b| b == b'\n') {
        log.line(line);
    }
    let (input, read, write) = log.tokens;
    SessionDigest {
        entries: log.entries,
        usage: truncated.is_none().then(|| Usage::of(input, read, write)).flatten(),
        truncated,
        unreadable: log.unreadable,
    }
}

fn tokens(usage: &serde_json::Value) -> Option<(u64, u64, u64)> {
    let field = |key: &str| match usage.get(key) {
        None | Some(serde_json::Value::Null) => Some(0),
        Some(value) => value.as_i64().map(|n| n.max(0).unsigned_abs()),
    };
    Some((field("input")?, field("cacheRead")?, field("cacheWrite")?))
}

fn header_time(record: &[u8]) -> Option<Timestamp> {
    record
        .split(|&b| b == b'\n')
        .filter(|line| !line.iter().all(u8::is_ascii_whitespace))
        .map(serde_json::from_slice::<Line>)
        .find(|line| !matches!(line, Ok(Line::Title)))
        .and_then(|line| match line {
            Ok(Line::Session { timestamp }) => timestamp.parse().ok(),
            _ => None,
        })
}

struct Reducer<'a> {
    rules: &'a Rules,
    forked_at: Option<Timestamp>,
    entries: Vec<Entry>,
    calls: HashMap<String, usize>,
    opened: bool,
    unreadable: usize,
    tokens: (u64, u64, u64),
}

impl Reducer<'_> {
    fn line(&mut self, line: &[u8]) {
        if line.iter().all(u8::is_ascii_whitespace) {
            return;
        }
        let Ok(line) = serde_json::from_slice::<Line>(line) else {
            self.unreadable += 1;
            return;
        };
        match line {
            Line::Title | Line::Session { .. } | Line::Other => {}
            Line::Custom {
                timestamp,
                custom_type,
                data,
            } => {
                if custom_type == "meerkat-meta"
                    && let Some(meta) = data.and_then(|d| serde_json::from_value(d).ok())
                {
                    self.push(timestamp, DigestItem::Meta(meta));
                }
            }
            Line::CustomMessage {
                timestamp,
                custom_type,
                content,
            } => {
                if custom_type == "session-stop-continuation" && self.own(&timestamp) {
                    self.push(timestamp, DigestItem::Continuation(Body::of(content.text())));
                }
            }
            Line::Message { timestamp, message } => {
                if self.own(&timestamp) {
                    self.message(timestamp, message);
                }
            }
        }
    }

    fn own(&self, timestamp: &str) -> bool {
        match (self.forked_at, timestamp.parse::<Timestamp>()) {
            (Some(forked_at), Ok(at)) => at >= forked_at,
            _ => true,
        }
    }

    fn message(&mut self, at: String, message: Message) {
        match message {
            Message::User { content } => {
                let text = Body::of(content.text());
                let item = if self.opened {
                    DigestItem::RunnerPrompt(text)
                } else {
                    self.opened = true;
                    DigestItem::Opening(text)
                };
                self.push(at, item);
            }
            Message::Assistant {
                content,
                stop_reason,
                error_message,
                retry_recovery,
                usage,
            } => {
                if let Some((input, read, write)) = usage.as_ref().and_then(tokens) {
                    let (i, r, w) = &mut self.tokens;
                    *i += input;
                    *r += read;
                    *w += write;
                }
                for part in content {
                    match part {
                        Part::Text { text } if self.rules.show_assistant_text => {
                            if !text.trim().is_empty() {
                                self.push(at.clone(), DigestItem::AssistantText(text));
                            }
                        }
                        Part::ToolCall {
                            id,
                            name,
                            arguments,
                        } => self.call(&at, id, name, arguments),
                        Part::Text { .. } | Part::Other => {}
                    }
                }
                if stop_reason.as_deref() == Some("error") {
                    let error = error_message.unwrap_or_default();
                    let item = match retry_recovery {
                        Some(retry) => DigestItem::Retry {
                            attempt: retry.attempt,
                            status: retry.status,
                            error,
                        },
                        None => DigestItem::LlmError(error),
                    };
                    self.push(at, item);
                }
            }
            Message::ToolResult {
                tool_call_id,
                content,
                is_error,
            } => {
                if let Some(index) = self.calls.remove(&tool_call_id)
                    && let DigestItem::ToolCall { result, .. } = &mut self.entries[index].item
                {
                    *result = Some(ToolOutput {
                        body: Body::of(content.text()),
                        is_error,
                        at,
                    });
                }
            }
            Message::Other => {}
        }
    }

    fn call(&mut self, at: &str, id: String, name: String, arguments: serde_json::Value) {
        let listed = |tools: &[crate::config::schema::Name]| tools.iter().any(|t| t.as_str() == name);
        if listed(&self.rules.keep_tools) {
            self.calls.insert(id, self.entries.len());
            self.push(
                at.to_owned(),
                DigestItem::ToolCall {
                    name,
                    args: arguments,
                    result: None,
                },
            );
        } else if listed(&self.rules.fold_tools) {
            if let Some(Entry {
                item: DigestItem::Folded { name: last, count },
                ..
            }) = self.entries.last_mut()
                && *last == name
            {
                *count += 1;
                return;
            }
            self.push(at.to_owned(), DigestItem::Folded { name, count: 1 });
        }
    }

    fn push(&mut self, at: String, item: DigestItem) {
        self.entries.push(Entry { at, item });
    }
}

#[derive(Deserialize)]
#[serde(tag = "type")]
enum Line {
    #[serde(rename = "title")]
    Title,
    #[serde(rename = "session")]
    Session { timestamp: String },
    #[serde(rename = "message")]
    Message { timestamp: String, message: Message },
    #[serde(rename = "custom", rename_all = "camelCase")]
    Custom {
        timestamp: String,
        custom_type: String,
        data: Option<serde_json::Value>,
    },
    #[serde(rename = "custom_message", rename_all = "camelCase")]
    CustomMessage {
        timestamp: String,
        custom_type: String,
        content: Content,
    },
    #[serde(other)]
    Other,
}

#[derive(Deserialize)]
#[serde(tag = "role")]
enum Message {
    #[serde(rename = "user")]
    User { content: Content },
    #[serde(rename = "assistant", rename_all = "camelCase")]
    Assistant {
        #[serde(default)]
        content: Vec<Part>,
        stop_reason: Option<String>,
        error_message: Option<String>,
        retry_recovery: Option<RetryRecovery>,
        usage: Option<serde_json::Value>,
    },
    #[serde(rename = "toolResult", rename_all = "camelCase")]
    ToolResult {
        tool_call_id: String,
        content: Content,
        #[serde(default)]
        is_error: bool,
    },
    #[serde(other)]
    Other,
}

#[derive(Deserialize)]
#[serde(untagged)]
enum Content {
    Text(String),
    Parts(Vec<Part>),
}

impl Content {
    fn text(self) -> String {
        match self {
            Content::Text(text) => text,
            Content::Parts(parts) => parts
                .into_iter()
                .filter_map(|part| match part {
                    Part::Text { text } => Some(text),
                    _ => None,
                })
                .collect::<Vec<_>>()
                .join("\n\n"),
        }
    }
}

#[derive(Deserialize)]
#[serde(tag = "type")]
enum Part {
    #[serde(rename = "text")]
    Text { text: String },
    #[serde(rename = "toolCall")]
    ToolCall {
        id: String,
        name: String,
        #[serde(default)]
        arguments: serde_json::Value,
    },
    #[serde(other)]
    Other,
}

#[derive(Deserialize)]
struct RetryRecovery {
    attempt: u32,
    status: RetryStatus,
}

#[cfg(test)]
mod tests {
    use std::num::NonZeroU32;

    use super::*;
    use crate::config::schema::Name;

    fn rules(max_bytes: u32) -> Rules {
        let names = |names: &[&str]| {
            names
                .iter()
                .map(|n| Name::try_from((*n).to_owned()).unwrap())
                .collect()
        };
        Rules {
            keep_tools: names(&["meerkat_return_facts", "meerkat_prewarm_ready", "meerkat_vote"]),
            fold_tools: names(&["read", "grep", "glob"]),
            show_assistant_text: true,
            max_bytes: NonZeroU32::new(max_bytes).unwrap(),
        }
    }

    fn items(log: &SessionDigest) -> Vec<&DigestItem> {
        log.entries.iter().map(|e| &e.item).collect()
    }

    const LOOKUP_FORK: &[u8] = include_bytes!("../tests/fixtures/qa-lookup-fork.jsonl");
    const CONTINUATION: &[u8] =
        include_bytes!("../tests/fixtures/qa-lookup-continuation.jsonl");
    const PREWARM: &[u8] = include_bytes!("../tests/fixtures/qa-prewarm.jsonl");
    const RETRIES: &[u8] = include_bytes!("../tests/fixtures/omp-retries-exhausted.jsonl");
    const RECOVERED: &[u8] = include_bytes!("../tests/fixtures/omp-retry-recovered.jsonl");

    #[test]
    fn a_fork_shows_its_own_steps_and_both_meta_entries() {
        let log = parse(LOOKUP_FORK, &rules(u32::MAX));
        assert_eq!(log.truncated, None);
        assert_eq!(log.unreadable, 0);
        let items = items(&log);
        assert_eq!(items.len(), 4, "{items:#?}");
        assert!(matches!(items[0], DigestItem::Meta(m) if m.kind == "prewarm" && m.reference.is_none()));
        let DigestItem::Meta(meta) = items[1] else {
            panic!("{:?}", items[1])
        };
        assert_eq!(meta.kind, "lookup");
        assert_eq!(meta.reference.as_deref(), Some("mouriya-s-lab/meerkat-e2e-agenda#1"));
        assert_eq!(meta.seat.as_deref(), Some("ClaudeHigh"));
        assert!(matches!(items[2], DigestItem::Opening(Body::Text(t)) if t.contains("仓库 mouriya-s-lab/meerkat-e2e-code") && t.contains("列出入口文件路径")));
        let DigestItem::ToolCall { name, args, result } = items[3] else {
            panic!("{:?}", items[3])
        };
        assert_eq!(name, "meerkat_return_facts");
        assert!(args.to_string().contains("main.go:15-29"), "{args}");
        let result = result.as_ref().unwrap();
        assert_eq!(result.body, Body::Text("recorded".to_owned()));
        assert!(!result.is_error);
        assert!(result.at >= log.entries[3].at, "{} < {}", result.at, log.entries[3].at);
        assert!(!items.iter().any(|i| matches!(i, DigestItem::Folded { .. })));
    }

    #[test]
    fn usage_counts_own_assistant_turns_like_the_daemon_and_not_a_cut_log() {
        let record = br#"{"type":"session","id":"s","timestamp":"2026-11-07T03:10:00.000Z"}
{"type":"message","timestamp":"2026-11-07T03:09:59.999Z","message":{"role":"assistant","usage":{"input":1000,"output":1,"cacheRead":1000,"cacheWrite":1000}}}
{"type":"message","timestamp":"2026-11-07T03:10:00.000Z","message":{"role":"assistant","usage":{"input":100,"output":9,"cacheRead":300,"cacheWrite":100,"totalTokens":509,"cost":{"input":0.1,"total":0.2}}}}
{"type":"message","timestamp":"2026-11-07T03:10:01.000Z","message":{"role":"assistant","usage":{"input":10,"cacheRead":20,"cacheWrite":30}}}
{"type":"message","timestamp":"2026-11-07T03:10:02.000Z","message":{"role":"user","content":"hi","usage":{"input":7}}}
{"type":"message","timestamp":"2026-11-07T03:10:03.000Z","message":{"role":"assistant","usage":{"input":-5,"cacheRead":4,"cacheWrite":-1}}}
{"type":"message","timestamp":"2026-11-07T03:10:04.000Z","message":{"role":"assistant","usage":{"input":"many","cacheRead":9999}}}
"#;
        let usage = parse(record, &rules(u32::MAX)).usage.unwrap();
        assert_eq!((usage.input_tokens, usage.cache_read_tokens, usage.cache_write_tokens), (110, 324, 130));
        assert_eq!(usage.cache_hit_ratio, 324.0 / 564.0);
        assert_eq!(parse(record, &rules(300)).usage, None);
        assert_eq!(parse(br#"{"type":"session","id":"s","timestamp":"2026-11-07T03:10:00.000Z"}"#, &rules(u32::MAX)).usage, None);
    }

    #[test]
    fn a_continuation_shows_where_the_plugin_sent_it() {
        let items_of = parse(CONTINUATION, &rules(u32::MAX));
        let items = items(&items_of);
        let kinds: Vec<_> = items
            .iter()
            .map(|i| match i {
                DigestItem::Meta(_) => "meta",
                DigestItem::Opening(_) => "opening",
                DigestItem::AssistantText(_) => "text",
                DigestItem::Continuation(_) => "continuation",
                DigestItem::ToolCall { .. } => "call",
                other => panic!("{other:?}"),
            })
            .collect();
        assert_eq!(
            kinds,
            ["meta", "meta", "opening", "text", "continuation", "call"]
        );
        assert!(matches!(items[3], DigestItem::AssistantText(t) if t == "入口文件是 `main.go`。"));
        assert!(matches!(items[4], DigestItem::Continuation(Body::Text(t)) if t.starts_with("你还没有调用 meerkat_return_facts")));
        assert!(!items.iter().any(|i| matches!(i, DigestItem::LlmError(_))));
    }

    #[test]
    fn assistant_text_hides_when_the_rules_say_so() {
        let mut quiet = rules(u32::MAX);
        quiet.show_assistant_text = false;
        let log = parse(CONTINUATION, &quiet);
        assert!(!log.entries.iter().any(|e| matches!(e.item, DigestItem::AssistantText(_))));
        assert!(log.entries.iter().any(|e| matches!(e.item, DigestItem::Continuation(_))));
    }

    #[test]
    fn folded_tools_count_their_consecutive_calls_and_thinking_goes() {
        let log = parse(PREWARM, &rules(u32::MAX));
        let items = items(&log);
        let folded: Vec<_> = items
            .iter()
            .filter_map(|i| match i {
                DigestItem::Folded { name, count } => Some((name.as_str(), *count)),
                _ => None,
            })
            .collect();
        assert_eq!(
            folded,
            [("glob", 1), ("grep", 1), ("read", 2), ("glob", 1)]
        );
        assert!(matches!(items[1], DigestItem::Opening(_)));
        let DigestItem::ToolCall { name, result, .. } = items.last().unwrap() else {
            panic!("{items:?}")
        };
        assert_eq!(name, "meerkat_prewarm_ready");
        assert!(result.as_ref().is_some_and(|r| !r.is_error));
        let thinking = "We need inspect repo thoroughly";
        assert!(PREWARM.windows(thinking.len()).any(|w| w == thinking.as_bytes()));
        assert!(!format!("{items:?}").contains(thinking));
    }

    #[test]
    fn retries_and_the_final_error_show_in_order() {
        let log = parse(RETRIES, &rules(u32::MAX));
        let retries: Vec<_> = log
            .entries
            .iter()
            .filter_map(|e| match &e.item {
                DigestItem::Retry {
                    attempt,
                    status,
                    error,
                } => Some((*attempt, *status, error.as_str())),
                _ => None,
            })
            .collect();
        assert_eq!(retries.len(), 10);
        assert_eq!(
            retries.iter().map(|r| r.0).collect::<Vec<_>>(),
            (1..=10).collect::<Vec<_>>()
        );
        assert!(retries.iter().all(|r| r.1 == RetryStatus::Superseded
            && r.2.contains("Codex is at capacity")));
        let errors: Vec<_> = log
            .entries
            .iter()
            .filter_map(|e| match &e.item {
                DigestItem::LlmError(error) => Some(error.as_str()),
                _ => None,
            })
            .collect();
        assert_eq!(errors.len(), 1);
        assert!(errors[0].starts_with("Retry budget exhausted after 10 retries"));
        assert!(matches!(log.entries.last().unwrap().item, DigestItem::LlmError(_)));
    }

    #[test]
    fn a_recovered_retry_is_marked_recovered() {
        let log = parse(RECOVERED, &rules(u32::MAX));
        let retry = log
            .entries
            .iter()
            .find_map(|e| match &e.item {
                DigestItem::Retry { attempt, status, .. } => Some((*attempt, *status)),
                _ => None,
            })
            .unwrap();
        assert_eq!(retry, (1, RetryStatus::Recovered));
        assert!(!log.entries.iter().any(|e| matches!(e.item, DigestItem::LlmError(_))));
    }

    #[test]
    fn a_long_record_is_parsed_from_its_tail_and_says_so() {
        let max = u32::try_from(LOOKUP_FORK.len() / 2).unwrap();
        let log = parse(LOOKUP_FORK, &rules(max));
        let truncation = log.truncated.unwrap();
        assert_eq!(truncation.total, LOOKUP_FORK.len());
        assert_eq!(LOOKUP_FORK[truncation.skipped - 1], b'\n');
        assert!(truncation.skipped >= LOOKUP_FORK.len() - max as usize);
        assert_eq!(log.unreadable, 0);
        let items = items(&log);
        assert!(matches!(items[0], DigestItem::Meta(m) if m.kind == "lookup"), "{items:#?}");
        assert!(matches!(items[1], DigestItem::RunnerPrompt(Body::Text(t)) if t.contains("列出入口文件路径")));
        assert!(!items.iter().any(|i| matches!(i, DigestItem::Opening(_))));
        assert!(!items.iter().any(|i| matches!(i, DigestItem::Folded { .. })));
        assert!(matches!(items.last().unwrap(), DigestItem::ToolCall { result: Some(_), .. }));
    }

    #[test]
    fn a_result_whose_call_was_cut_off_is_dropped() {
        let at = LOOKUP_FORK
            .windows(b"\"role\":\"toolResult\",\"toolCallId\":\"call-d1d2".len())
            .position(|w| w == b"\"role\":\"toolResult\",\"toolCallId\":\"call-d1d2")
            .unwrap();
        let line_start = LOOKUP_FORK[..at].iter().rposition(|&b| b == b'\n').unwrap();
        let max = u32::try_from(LOOKUP_FORK.len() - line_start).unwrap();
        let log = parse(LOOKUP_FORK, &rules(max));
        assert!(log.truncated.is_some());
        assert_eq!(log.unreadable, 0);
        assert!(!log.entries.iter().any(|e| matches!(e.item, DigestItem::ToolCall { .. })));
    }

    #[test]
    fn a_cut_on_a_line_boundary_keeps_that_line() {
        let record = b"aaaa\nbbbb\ncccc\n";
        assert_eq!(tail_start(record, 10), 5);
        assert_eq!(tail_start(record, 11), 5);
        assert_eq!(tail_start(record, 9), 10);
        assert_eq!(tail_start(record, 100), 0);
    }

    #[test]
    fn an_oversized_last_line_is_kept_whole() {
        let record = b"head\nxxxxxxxxxxxxxxxxxxxx\n";
        assert_eq!(tail_start(record, 8), 5);
        let unterminated = b"head\nxxxxxxxxxxxxxxxxxxxx";
        assert_eq!(tail_start(unterminated, 8), 5);
        let one_line = b"xxxxxxxxxxxxxxxxxxxx";
        assert_eq!(tail_start(one_line, 8), 0);
        let last_line = RECOVERED[..RECOVERED.len() - 1].iter().rposition(|&b| b == b'\n').unwrap() + 1;
        let max = u32::try_from(RECOVERED.len() - last_line - 10).unwrap();
        let log = parse(RECOVERED, &rules(max));
        assert_eq!(log.truncated.unwrap().skipped, last_line);
        assert_eq!(log.unreadable, 0);
    }

    #[test]
    fn an_assistant_message_without_content_or_a_call_without_arguments_reads() {
        let record = br#"{"type":"message","timestamp":"2026-11-07T10:00:00Z","message":{"role":"assistant","stopReason":"error","errorMessage":"boom"}}
{"type":"message","timestamp":"2026-11-07T10:00:01Z","message":{"role":"assistant","content":[{"type":"toolCall","id":"c1","name":"meerkat_vote"}]}}
"#;
        let log = parse(record, &rules(u32::MAX));
        assert_eq!(log.unreadable, 0);
        assert!(matches!(&log.entries[0].item, DigestItem::LlmError(e) if e == "boom"));
        assert!(matches!(&log.entries[1].item, DigestItem::ToolCall { name, args, .. } if name == "meerkat_vote" && args.is_null()));
    }

    #[test]
    fn lines_that_are_not_json_are_counted() {
        let mut record = PREWARM.to_vec();
        record.extend_from_slice(b"{\"type\":\"message\",\"timest");
        let log = parse(&record, &rules(u32::MAX));
        assert_eq!(log.unreadable, 1);
        assert_eq!(log.entries, parse(PREWARM, &rules(u32::MAX)).entries);
    }
}
