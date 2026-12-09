#[cfg(not(target_arch = "wasm32"))]
pub mod checkout;
pub mod lines;

use std::{
    cell::RefCell,
    collections::{BTreeMap, BTreeSet, HashMap},
    rc::Rc,
};

use base64::{Engine, engine::general_purpose::STANDARD};
use futures_util::future::{join_all, try_join_all};
use nsh_core::prelude::HttpRequest;
use serde::{Deserialize, Serialize};

use crate::{
    config::{self, BaseUrl, ConfigRepo, Endpoints, Problem, Reader},
    failure::Failure,
    gh::{GitHub, encode_path, encode_segment},
    http,
};

#[derive(Debug, Clone, PartialEq, Eq, Deserialize, Serialize)]
pub struct FileSha {
    pub path: String,
    pub sha: String,
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Listing {
    pub head: String,
    pub files: Vec<FileSha>,
}

impl Listing {
    pub fn sha_of(&self, path: &str) -> Option<&str> {
        self.files
            .iter()
            .find(|file| file.path == path)
            .map(|file| file.sha.as_str())
    }
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Opened {
    pub path: String,
    pub sha: Option<String>,
    pub head: String,
    pub text: String,
}

#[derive(Debug, Clone, PartialEq, Eq, Deserialize)]
pub struct Violation {
    pub file: String,
    pub key: String,
    pub message: Problem,
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub enum Verdict {
    Pass,
    Fail(Vec<Violation>),
    Unreachable(Failure),
    NoInput(Failure),
}

#[derive(Debug, Clone, PartialEq, Eq, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct Running {
    pub loaded_at: String,
    pub files: Vec<FileSha>,
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub enum Version {
    Same,
    Older(Vec<String>),
}

pub fn compare<'a>(loaded: impl IntoIterator<Item = (&'a str, &'a str)>, listing: &Listing) -> Version {
    let older: Vec<String> = loaded
        .into_iter()
        .filter(|(path, sha)| listing.sha_of(path) != Some(sha))
        .map(|(path, _)| path.to_owned())
        .collect();
    if older.is_empty() {
        Version::Same
    } else {
        Version::Older(older)
    }
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub enum Outcome {
    Committed { commit: String, url: String, blob: String },
    Conflict,
    Failed(Failure),
    Skipped,
}

pub type Drafts = BTreeMap<String, String>;

type Files = BTreeMap<String, String>;

pub const DISPATCH_FILES: [&str; 3] = ["shared/repos.yaml", "shared/project.yaml", "dispatch/delivery.yaml"];

#[derive(Debug, Clone)]
pub struct ConfigRepoClient {
    github: Rc<GitHub>,
    config: ConfigRepo,
    endpoints: Endpoints,
    blobs: Rc<RefCell<HashMap<String, String>>>,
}

impl ConfigRepoClient {
    pub fn new(github: Rc<GitHub>, config: ConfigRepo, endpoints: Endpoints) -> Self {
        Self {
            github,
            config,
            endpoints,
            blobs: Rc::default(),
        }
    }

    pub fn repo(&self) -> &str {
        self.config.repo.as_str()
    }

    pub fn branch(&self) -> &str {
        self.config.branch.as_str()
    }

    pub fn readers(&self, path: &str) -> Vec<Reader> {
        self.config.readers.of(path)
    }

    pub async fn listing(&self) -> Result<Listing, Failure> {
        #[derive(Deserialize)]
        struct Branch {
            commit: Commit,
        }
        #[derive(Deserialize)]
        struct Commit {
            sha: String,
        }
        #[derive(Deserialize)]
        struct Tree {
            tree: Vec<Entry>,
            truncated: bool,
        }
        #[derive(Deserialize)]
        struct Entry {
            path: String,
            #[serde(rename = "type")]
            kind: String,
            sha: String,
        }
        let repo = self.repo();
        let branch: Branch = self
            .github
            .get(&format!("/repos/{repo}/branches/{}", encode_segment(self.branch())))
            .await?;
        let head = branch.commit.sha;
        let tree: Tree = self
            .github
            .get(&format!("/repos/{repo}/git/trees/{}?recursive=1", encode_segment(&head)))
            .await?;
        if tree.truncated {
            return Err(Failure::TreeTruncated { repo: repo.to_owned(), head });
        }
        let files = tree
            .tree
            .into_iter()
            .filter(|entry| entry.kind == "blob")
            .map(|entry| FileSha {
                path: entry.path,
                sha: entry.sha,
            })
            .collect();
        Ok(Listing { head, files })
    }

    pub async fn blob(&self, path: &str, sha: &str) -> Result<String, Failure> {
        if let Some(text) = self.blobs.borrow().get(sha) {
            return Ok(text.clone());
        }
        #[derive(Deserialize)]
        struct Blob {
            content: String,
            encoding: String,
        }
        let blob: Blob = self
            .github
            .get(&format!("/repos/{}/git/blobs/{}", self.repo(), encode_segment(sha)))
            .await?;
        if blob.encoding != "base64" {
            return Err(Failure::Encoding { path: path.to_owned(), encoding: blob.encoding });
        }
        let text = decode(path, &blob.content)?;
        self.blobs.borrow_mut().insert(sha.to_owned(), text.clone());
        Ok(text)
    }

    pub async fn open(&self, listing: &Listing, path: &str) -> Result<Opened, Failure> {
        let sha = listing.sha_of(path).map(str::to_owned);
        let text = match &sha {
            Some(sha) => self.blob(path, sha).await?,
            None => String::new(),
        };
        Ok(Opened {
            path: path.to_owned(),
            sha,
            head: listing.head.clone(),
            text,
        })
    }

    pub fn reader_files(&self, reader: Reader, listing: &Listing, drafts: &Drafts) -> Vec<String> {
        let mut paths: BTreeSet<String> = match reader {
            Reader::Council | Reader::Guardians => listing
                .files
                .iter()
                .filter(|file| self.readers(&file.path).contains(&reader))
                .map(|file| file.path.clone())
                .collect(),
            Reader::Dispatch => DISPATCH_FILES.iter().map(|file| (*file).to_owned()).collect(),
            Reader::Meerkat => config::FILES.iter().map(|file| (*file).to_owned()).collect(),
        };
        if matches!(reader, Reader::Council | Reader::Guardians) {
            paths.extend(
                drafts
                    .keys()
                    .filter(|path| self.readers(path).contains(&reader))
                    .cloned(),
            );
        }
        paths.into_iter().collect()
    }

    async fn candidate(&self, reader: Reader, listing: &Listing, drafts: &Drafts) -> Result<Files, Failure> {
        let paths = self.reader_files(reader, listing, drafts);
        let texts = try_join_all(paths.iter().map(|path| async move {
            if let Some(text) = drafts.get(path) {
                return Ok(Some((path.clone(), text.clone())));
            }
            match listing.sha_of(path) {
                Some(sha) => self.blob(path, sha).await.map(|text| Some((path.clone(), text))),
                None if matches!(reader, Reader::Council | Reader::Guardians) => Ok(None),
                None => Err(Failure::Said(format!("{path} is not on {}@{}", self.repo(), listing.head))),
            }
        }))
        .await?;
        Ok(texts.into_iter().flatten().collect())
    }

    pub async fn check(&self, reader: Reader, listing: &Listing, drafts: &Drafts) -> Verdict {
        let files = match self.candidate(reader, listing, drafts).await {
            Ok(files) => files,
            Err(error) => return Verdict::NoInput(error),
        };
        match reader {
            Reader::Council => ask(self.endpoints.council.join("/v1/config/check"), &files).await,
            Reader::Guardians => ask(self.endpoints.guardians.join("/v1/config/check"), &files).await,
            Reader::Dispatch => ask(self.endpoints.dispatch.join("/meerkat-config/check"), &files).await,
            Reader::Meerkat => {
                let bytes = config::FILES.map(|file| files.get(file).map_or(&[][..], |text| text.as_bytes()));
                match config::check(bytes) {
                    Ok(()) => Verdict::Pass,
                    Err(error) => Verdict::Fail(vec![Violation {
                        file: error.file,
                        key: error.path,
                        message: error.message,
                    }]),
                }
            }
        }
    }

    pub fn readers_of(&self, drafts: &Drafts) -> Vec<Reader> {
        let mut readers: Vec<Reader> = drafts.keys().flat_map(|path| self.readers(path)).collect();
        readers.sort();
        readers.dedup();
        readers
    }

    pub async fn checks(&self, listing: &Listing, drafts: &Drafts) -> Vec<(Reader, Verdict)> {
        let readers = self.readers_of(drafts);
        let verdicts = join_all(readers.iter().map(|&reader| self.check(reader, listing, drafts))).await;
        readers.into_iter().zip(verdicts).collect()
    }

    pub async fn save(&self, listing: &Listing, drafts: &Drafts) -> BTreeMap<String, Outcome> {
        let mut outcomes = BTreeMap::new();
        let mut stopped = false;
        for (path, text) in drafts {
            if stopped {
                outcomes.insert(path.clone(), Outcome::Skipped);
                continue;
            }
            let outcome = match self.put(path, listing.sha_of(path), text).await {
                Ok(outcome) => outcome,
                Err(failure) => Outcome::Failed(failure),
            };
            stopped = !matches!(outcome, Outcome::Committed { .. });
            outcomes.insert(path.clone(), outcome);
        }
        outcomes
    }

    async fn put(&self, path: &str, sha: Option<&str>, text: &str) -> Result<Outcome, Failure> {
        #[derive(Serialize)]
        struct Put<'a> {
            message: String,
            content: String,
            #[serde(skip_serializing_if = "Option::is_none")]
            sha: Option<&'a str>,
            branch: &'a str,
        }
        #[derive(Deserialize)]
        struct Answer {
            content: Content,
            commit: Commit,
        }
        #[derive(Deserialize)]
        struct Content {
            sha: String,
        }
        #[derive(Deserialize)]
        struct Commit {
            sha: String,
            html_url: String,
        }
        let url_path = format!("/repos/{}/contents/{}", self.repo(), encode_path(path));
        let response = self
            .github
            .put(
                &url_path,
                &Put {
                    message: format!("meerkat: edit {path}"),
                    content: STANDARD.encode(text),
                    sha,
                    branch: self.branch(),
                },
            )
            .await?;
        match response.status() {
            200 | 201 => {
                let answer: Answer = http::parse(&self.github.url(&url_path), &response.body)?;
                Ok(Outcome::Committed {
                    commit: answer.commit.sha,
                    url: answer.commit.html_url,
                    blob: answer.content.sha,
                })
            }
            409 => Ok(Outcome::Conflict),
            422 if sha.is_none() => Ok(Outcome::Conflict),
            _ => Err(http::failure(&self.github.url(&url_path), &response)),
        }
    }
}

fn decode(path: &str, content: &str) -> Result<String, Failure> {
    let packed: String = content.split_whitespace().collect();
    let bytes = STANDARD
        .decode(packed)
        .map_err(|error| Failure::Said(format!("{path}: {error}")))?;
    String::from_utf8(bytes).map_err(|_| Failure::NotUtf8 { path: path.to_owned() })
}

pub async fn running(base: &BaseUrl) -> Result<Running, Failure> {
    http::json(HttpRequest::get(base.join("/v1/config")).header("Cache-Control", "no-cache")).await
}

async fn ask(url: String, files: &Files) -> Verdict {
    #[derive(Serialize)]
    struct Body<'a> {
        files: &'a Files,
    }
    #[derive(Deserialize)]
    struct Answer {
        ok: bool,
        #[serde(default)]
        errors: Vec<Violation>,
    }
    let body = match serde_json::to_vec(&Body { files }) {
        Ok(body) => body,
        Err(error) => return Verdict::Unreachable(Failure::Said(error.to_string())),
    };
    let request = HttpRequest::post(url, body).header("Content-Type", "application/json");
    match http::json::<Answer>(request).await {
        Ok(Answer { ok: true, .. }) => Verdict::Pass,
        Ok(Answer { ok: false, errors }) => Verdict::Fail(errors),
        Err(error) => Verdict::Unreachable(error),
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn listing(files: &[(&str, &str)]) -> Listing {
        Listing {
            head: "c0ffee".to_owned(),
            files: files
                .iter()
                .map(|(path, sha)| FileSha {
                    path: (*path).to_owned(),
                    sha: (*sha).to_owned(),
                })
                .collect(),
        }
    }

    fn client() -> ConfigRepoClient {
        let meerkat: crate::config::schema::Meerkat = serde_yaml_ng::from_str(include_str!(
            "../../../../../../config.example/meerkat/meerkat.yaml"
        ))
        .unwrap();
        ConfigRepoClient::new(
            Rc::new(GitHub::new(
                meerkat.targets.macos.github_api.clone(),
                crate::target::Credential::None,
            )),
            meerkat.config,
            meerkat.targets.macos,
        )
    }

    #[test]
    fn a_program_runs_the_branch_when_every_loaded_sha_matches() {
        let branch = listing(&[("council/seats.yaml", "a"), ("shared/repos.yaml", "b")]);
        assert_eq!(compare([("council/seats.yaml", "a")], &branch), Version::Same);
        assert_eq!(
            compare([("council/seats.yaml", "old"), ("shared/repos.yaml", "b")], &branch),
            Version::Older(vec!["council/seats.yaml".to_owned()])
        );
        assert_eq!(
            compare([("council/gone.yaml", "x")], &branch),
            Version::Older(vec!["council/gone.yaml".to_owned()])
        );
    }

    #[test]
    fn the_check_answers_parse_into_verdicts() {
        let pass: Running = serde_json::from_str(
            r#"{"loadedAt":"2026-11-07T12:06:21Z","files":[{"path":"guardians/bases.yaml","sha":"24d7"}]}"#,
        )
        .unwrap();
        assert_eq!(pass.files[0].path, "guardians/bases.yaml");
        let violation: Violation = serde_json::from_str(
            r#"{"file":"shared/repos.yaml","key":"bogus","message":"unknown field \"bogus\""}"#,
        )
        .unwrap();
        assert_eq!(violation.key, "bogus");
        assert_eq!(violation.message, Problem::Said("unknown field \"bogus\"".to_owned()));
    }

    #[test]
    fn reader_files_come_from_the_branch_tree_and_the_drafts() {
        let client = client();
        let branch = listing(&[
            ("council/seats.yaml", "a"),
            ("council/omp/prompts/Argon.md", "b"),
            ("shared/repos.yaml", "c"),
            ("guardians/bases.yaml", "d"),
            ("README.md", "e"),
        ]);
        let mut drafts = Drafts::new();
        drafts.insert("council/goals-new.yaml".to_owned(), "x: 1\n".to_owned());
        assert_eq!(
            client.reader_files(Reader::Council, &branch, &drafts),
            vec![
                "council/goals-new.yaml",
                "council/omp/prompts/Argon.md",
                "council/seats.yaml",
                "shared/repos.yaml"
            ]
        );
        assert_eq!(
            client.reader_files(Reader::Guardians, &branch, &Drafts::new()),
            vec!["guardians/bases.yaml", "shared/repos.yaml"]
        );
        assert_eq!(client.reader_files(Reader::Meerkat, &branch, &Drafts::new()).len(), 4);
    }

    #[test]
    fn the_readers_of_several_drafts_are_each_named_once() {
        let client = client();
        let mut drafts = Drafts::new();
        drafts.insert("council/seats.yaml".to_owned(), String::new());
        drafts.insert("shared/repos.yaml".to_owned(), String::new());
        assert_eq!(
            client.readers_of(&drafts),
            vec![Reader::Council, Reader::Guardians, Reader::Meerkat, Reader::Dispatch]
        );
        drafts.remove("shared/repos.yaml");
        assert_eq!(client.readers_of(&drafts), vec![Reader::Council]);
    }
}
