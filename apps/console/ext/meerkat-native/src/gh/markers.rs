
use serde::{Deserialize, Deserializer, de::DeserializeOwned};

use super::IssueRef;

#[derive(Debug, Clone, PartialEq)]
pub enum Marker {
    Impl(Impl),
    Question(Question),
    Reply(Reply),
    Replaced(Replaced),
    Replaces(Replaces),
    Escalated(Escalated),
    Escalation(Escalation),
    Review(Review),
    Draft(Draft),
    Vote(Vote),
    Ruling(Ruling),
    Decision(Decision),
    Superseded(Superseded),
}

#[derive(Debug, Clone, PartialEq, Eq, Deserialize)]
pub struct Impl {
    pub host: String,
    pub pid: u64,
    pub agenda: String,
    pub session: String,
    pub file: String,
}

#[derive(Debug, Clone, PartialEq, Eq, Deserialize)]
pub struct Question {
    pub tier: Tier,
    pub session: String,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum Tier {
    Simple,
    Complex,
}

#[derive(Debug, Clone, PartialEq, Eq, Deserialize)]
pub struct Reply {
    pub question: u64,
    #[serde(deserialize_with = "lenient_ref")]
    pub decision: Option<IssueRef>,
}

#[derive(Debug, Clone, PartialEq, Eq, Deserialize)]
pub struct Replaced {
    #[serde(deserialize_with = "nullable")]
    pub question: Option<u64>,
    pub by: IssueRef,
}

#[derive(Debug, Clone, PartialEq, Eq, Deserialize)]
pub struct Replaces {
    pub old: IssueRef,
    #[serde(deserialize_with = "nullable")]
    pub question: Option<u64>,
}

#[derive(Debug, Clone, PartialEq, Eq, Deserialize)]
pub struct Escalated {
    pub question: u64,
    pub agenda: IssueRef,
}

#[derive(Debug, Clone, PartialEq, Eq, Deserialize)]
pub struct Escalation {
    pub issue: IssueRef,
    pub question: u64,
}

#[derive(Debug, Clone, PartialEq, Eq, Deserialize)]
pub struct Review {
    pub event: ReviewEvent,
    pub round: u32,
    pub sessions: Vec<ReviewSession>,
    #[serde(deserialize_with = "lenient_ref")]
    pub prereq: Option<IssueRef>,
    #[serde(deserialize_with = "nullable")]
    pub error: Option<String>,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum ReviewEvent {
    Started,
    Resumed,
    Interrupted,
    Blocked,
    Failed,
}

#[derive(Debug, Clone, PartialEq, Eq, Deserialize)]
pub struct ReviewSession {
    pub seat: String,
    pub kind: String,
    pub session: String,
    pub file: String,
}

#[derive(Debug, Clone, PartialEq, Eq, Deserialize)]
pub struct Draft {
    pub version: u32,
    pub rows: Vec<DraftRow>,
    #[serde(deserialize_with = "lenient_refs")]
    pub supersedes: Vec<IssueRef>,
    #[serde(deserialize_with = "nullable")]
    pub resolve: Option<Resolve>,
    #[serde(deserialize_with = "nullable")]
    pub withdrawn: Option<String>,
}

#[derive(Debug, Clone, PartialEq, Eq, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct DraftRow {
    pub id: String,
    pub what: String,
    #[serde(rename = "where")]
    pub where_: String,
    pub how: String,
    pub tradeoff: String,
    pub category: String,
    pub missing_design: bool,
    #[serde(deserialize_with = "nullable")]
    pub deliver: Option<Deliver>,
}

#[derive(Debug, Clone, PartialEq, Eq, Deserialize)]
pub struct Deliver {
    pub repo: String,
    pub title: String,
    pub body: String,
}

#[derive(Debug, Clone, PartialEq, Eq, Deserialize)]
pub struct Resolve {
    pub kind: ResolveKind,
    pub text: String,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum ResolveKind {
    Reply,
    Replace,
}

#[derive(Debug, Clone, PartialEq, Eq, Deserialize)]
pub struct Vote {
    pub seat: String,
    pub version: u32,
    pub rows: Vec<VoteRow>,
}

#[derive(Debug, Clone, PartialEq, Eq, Deserialize)]
pub struct VoteRow {
    pub row: String,
    pub choice: Choice,
    #[serde(deserialize_with = "nullable")]
    pub counterexample: Option<String>,
    #[serde(deserialize_with = "nullable")]
    pub citation: Option<String>,
    #[serde(deserialize_with = "nullable")]
    pub classification: Option<String>,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum Choice {
    Approve,
    Oppose,
    Veto,
}

#[derive(Debug, Clone, PartialEq, Eq, Deserialize)]
pub struct Ruling {
    pub seat: String,
    pub version: u32,
    pub rows: Vec<RulingRow>,
}

#[derive(Debug, Clone, PartialEq, Eq, Deserialize)]
pub struct RulingRow {
    pub row: String,
    pub category: String,
}

#[derive(Debug, Clone, PartialEq, Eq, Deserialize)]
pub struct Decision {
    pub version: u32,
    pub rows: Vec<DecisionRow>,
    #[serde(rename = "impl", deserialize_with = "lenient_refs")]
    pub implementations: Vec<IssueRef>,
    #[serde(deserialize_with = "lenient_refs")]
    pub superseded: Vec<IssueRef>,
}

#[derive(Debug, Clone, PartialEq, Eq, Deserialize)]
pub struct DecisionRow {
    pub row: String,
    pub outcome: Outcome,
    pub approve: u32,
    pub threshold: u32,
    pub reason: String,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum Outcome {
    Passed,
    Rejected,
    Withdrawn,
}

#[derive(Debug, Clone, PartialEq, Eq, Deserialize)]
pub struct Superseded {
    pub by: IssueRef,
}

fn nullable<'de, D: Deserializer<'de>, T: Deserialize<'de>>(
    deserializer: D,
) -> Result<Option<T>, D::Error> {
    Option::deserialize(deserializer)
}

fn tolerant(text: String) -> Option<IssueRef> {
    IssueRef::try_from(text)
        .map_err(|reason| log::warn!("ignoring issue reference in marker: {reason}"))
        .ok()
}

fn lenient_ref<'de, D: Deserializer<'de>>(deserializer: D) -> Result<Option<IssueRef>, D::Error> {
    Ok(Option::<String>::deserialize(deserializer)?.and_then(tolerant))
}

fn lenient_refs<'de, D: Deserializer<'de>>(deserializer: D) -> Result<Vec<IssueRef>, D::Error> {
    Ok(Vec::<String>::deserialize(deserializer)?
        .into_iter()
        .filter_map(tolerant)
        .collect())
}

pub fn parse(body: &str) -> Option<Marker> {
    match read(body)? {
        Ok(marker) => Some(marker),
        Err(reason) => {
            log::error!("ignoring marker: {reason}");
            None
        }
    }
}

pub fn read(body: &str) -> Option<Result<Marker, String>> {
    let line = body.lines().map(str::trim).rfind(|line| !line.is_empty())?;
    let rest = line.strip_prefix("<!-- meerkat:")?;
    let malformed = || Err("marker line is not <!-- meerkat:<kind> <JSON> -->".to_owned());
    let Some(inner) = rest.strip_suffix("-->") else {
        return Some(malformed());
    };
    let Some((kind, json)) = inner.trim().split_once(char::is_whitespace) else {
        return Some(malformed());
    };
    Some(decode(kind, json.trim()).map_err(|error| format!("meerkat:{kind}: {error}")))
}

fn decode(kind: &str, json: &str) -> Result<Marker, String> {
    #[derive(Deserialize)]
    struct Version {
        v: u64,
    }
    let version: Version = serde_json::from_str(json).map_err(|error| error.to_string())?;
    if version.v != 1 {
        return Err(format!("unsupported version {}", version.v));
    }
    fn body<T: DeserializeOwned>(json: &str) -> Result<T, String> {
        serde_json::from_str(json).map_err(|error| error.to_string())
    }
    Ok(match kind {
        "impl" => Marker::Impl(body(json)?),
        "question" => Marker::Question(body(json)?),
        "reply" => Marker::Reply(body(json)?),
        "replaced" => Marker::Replaced(body(json)?),
        "replaces" => Marker::Replaces(body(json)?),
        "escalated" => Marker::Escalated(body(json)?),
        "escalation" => Marker::Escalation(body(json)?),
        "review" => Marker::Review(body(json)?),
        "draft" => Marker::Draft(body(json)?),
        "vote" => Marker::Vote(body(json)?),
        "ruling" => Marker::Ruling(body(json)?),
        "decision" => Marker::Decision(body(json)?),
        "superseded" => Marker::Superseded(body(json)?),
        other => return Err(format!("unknown kind {other:?}")),
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn reads_the_last_line() {
        let body = "Why it needs the council.\n\n<!-- meerkat:escalated {\"v\":1,\"question\":42,\"agenda\":\"o/agenda#7\"} -->\n";
        assert_eq!(
            parse(body),
            Some(Marker::Escalated(Escalated {
                question: 42,
                agenda: IssueRef::try_from("o/agenda#7".to_owned()).unwrap(),
            }))
        );
    }

    #[test]
    fn a_marker_not_last_is_none() {
        assert_eq!(
            parse("<!-- meerkat:reply {\"v\":1,\"question\":1,\"decision\":null} -->\nmore"),
            None
        );
    }

    #[test]
    fn missing_nullable_field_is_none() {
        assert_eq!(parse("<!-- meerkat:reply {\"v\":1,\"question\":1} -->"), None);
        assert!(parse("<!-- meerkat:reply {\"v\":1,\"question\":1,\"decision\":null} -->").is_some());
    }

    #[test]
    fn wrong_version_or_type_is_none() {
        assert_eq!(
            parse("<!-- meerkat:reply {\"v\":2,\"question\":1,\"decision\":null} -->"),
            None
        );
        assert_eq!(
            parse("<!-- meerkat:reply {\"v\":1,\"question\":\"1\",\"decision\":null} -->"),
            None
        );
    }

    #[test]
    fn a_draft_with_a_blank_deliver_repo_or_bad_refs_still_reads() {
        let body = r#"<!-- meerkat:draft {"v":1,"version":2,"rows":[{"id":"D1-01","what":"w","where":"x","how":"h","tradeoff":"t","category":"技术","missingDesign":false,"deliver":{"repo":"","title":"T","body":"B"}}],"supersedes":["o/a#3","","o/a#0"],"resolve":null,"withdrawn":null} -->"#;
        let Some(Marker::Draft(draft)) = parse(body) else {
            panic!("draft dropped");
        };
        assert_eq!(draft.rows[0].deliver.as_ref().unwrap().repo, "");
        assert_eq!(
            draft.supersedes,
            vec![IssueRef::try_from("o/a#3".to_owned()).unwrap()]
        );
        let decision = r#"<!-- meerkat:decision {"v":1,"version":1,"rows":[],"impl":["bad","o/c#2"],"superseded":[]} -->"#;
        let Some(Marker::Decision(decision)) = parse(decision) else {
            panic!("decision dropped");
        };
        assert_eq!(decision.implementations.len(), 1);
        assert!(parse(r#"<!-- meerkat:reply {"v":1,"question":1,"decision":"nope"} -->"#).is_some());
        assert_eq!(parse(r#"<!-- meerkat:reply {"v":1,"question":1} -->"#), None);
        assert_eq!(parse(r#"<!-- meerkat:superseded {"v":1,"by":"nope"} -->"#), None);
    }

    #[test]
    fn read_says_why_a_marker_line_is_invalid() {
        assert_eq!(read("plain text\n<!-- a plain html comment -->"), None);
        let reason = |body: &str| read(body).unwrap().unwrap_err();
        assert_eq!(
            reason("<!-- meerkat:question tier=simple"),
            "marker line is not <!-- meerkat:<kind> <JSON> -->"
        );
        assert!(reason("<!-- meerkat:nudge {\"v\":1} -->").starts_with("meerkat:nudge: unknown kind"));
        assert!(
            reason("<!-- meerkat:reply {\"v\":1,\"question\":\"1\",\"decision\":null} -->")
                .starts_with("meerkat:reply: ")
        );
    }
}
