
pub mod schema;
pub mod theme;

use std::time::Duration;

pub use schema::{
    Appearance, Attention, BaseUrl, Config, ConfigError, ConfigRepo, ConfigText, Digest,
    Endpoints, Fields, Filters, HexColor, Problem, ProjectRef, Reader, Readers, RepoName, Repos,
};
pub use theme::{ColorToken, FontToken, LengthToken, Theme, ThemeColor};

#[derive(Debug, Clone, PartialEq)]
pub struct AppConfig {
    pub endpoints: Endpoints,
    pub config_repo: ConfigRepo,
    pub refresh: Duration,
    pub attention: Attention,
    pub digest: Digest,
    pub filters: Filters,
    pub appearance: Appearance,
    pub repos: Repos,
    pub fields: Fields,
    pub theme: Theme,
    pub loaded: Vec<LoadedFile>,
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct LoadedFile {
    pub file: String,
    pub sha: String,
}

impl LoadedFile {
    fn of(file: &'static str, bytes: &[u8]) -> Self {
        Self {
            file: file.to_owned(),
            sha: blob_sha(bytes),
        }
    }
}

pub fn blob_sha(bytes: &[u8]) -> String {
    use sha1::{Digest, Sha1};
    use std::fmt::Write;

    let mut hasher = Sha1::new();
    hasher.update(format!("blob {}\0", bytes.len()).as_bytes());
    hasher.update(bytes);
    hasher.finalize().iter().fold(String::with_capacity(40), |mut hex, byte| {
        write!(hex, "{byte:02x}").expect("writing to a String does not fail");
        hex
    })
}

impl AppConfig {
    fn of(config: Config, theme: Theme, loaded: Vec<LoadedFile>) -> Self {
        let Config {
            meerkat,
            repos,
            project,
        } = config;
        #[cfg(target_arch = "wasm32")]
        let endpoints = meerkat.targets.web;
        #[cfg(not(target_arch = "wasm32"))]
        let endpoints = meerkat.targets.macos;
        Self {
            endpoints,
            config_repo: meerkat.config,
            refresh: Duration::from_secs(u64::from(meerkat.refresh_seconds.get())),
            attention: meerkat.attention,
            digest: meerkat.digest,
            filters: meerkat.filters,
            appearance: meerkat.appearance,
            repos,
            fields: project.fields,
            theme,
            loaded,
        }
    }
}

fn text_of<'a>(file: &'static str, bytes: &'a [u8]) -> Result<&'a str, ConfigError> {
    std::str::from_utf8(bytes).map_err(|error| ConfigError {
        file: file.to_owned(),
        path: String::new(),
        message: Problem::NotUtf8(error.to_string()),
    })
}

fn assemble(
    meerkat: &[u8],
    theme: &[u8],
    repos: &[u8],
    project: &[u8],
) -> Result<AppConfig, ConfigError> {
    let loaded = [
        LoadedFile::of(schema::MEERKAT_FILE, meerkat),
        LoadedFile::of(theme::THEME_FILE, theme),
        LoadedFile::of(schema::REPOS_FILE, repos),
        LoadedFile::of(schema::PROJECT_FILE, project),
    ]
    .into_iter()
    .collect();
    let config = schema::parse(ConfigText {
        meerkat: text_of(schema::MEERKAT_FILE, meerkat)?,
        repos: text_of(schema::REPOS_FILE, repos)?,
        project: text_of(schema::PROJECT_FILE, project)?,
    })?;
    Ok(AppConfig::of(
        config,
        theme::parse(text_of(theme::THEME_FILE, theme)?)?,
        loaded,
    ))
}

pub const FILES: [&str; 4] = [
    schema::MEERKAT_FILE,
    theme::THEME_FILE,
    schema::REPOS_FILE,
    schema::PROJECT_FILE,
];

pub fn check(files: [&[u8]; 4]) -> Result<(), ConfigError> {
    let [meerkat, theme, repos, project] = files;
    assemble(meerkat, theme, repos, project).map(drop)
}

pub const CONFIG_DIR_VAR: &str = "MEERKAT_CONFIG_DIR";

#[cfg(target_arch = "wasm32")]
pub async fn load() -> Result<AppConfig, ConfigError> {
    let meerkat = fetch(schema::MEERKAT_FILE).await?;
    let theme = fetch(theme::THEME_FILE).await?;
    let repos = fetch(schema::REPOS_FILE).await?;
    let project = fetch(schema::PROJECT_FILE).await?;
    assemble(&meerkat, &theme, &repos, &project)
}

#[cfg(target_arch = "wasm32")]
async fn fetch(file: &'static str) -> Result<Vec<u8>, ConfigError> {
    use nsh_core::prelude::HttpRequest;

    let url = format!("{}/config/{file}", origin());
    crate::http::bytes(HttpRequest::get(url))
        .await
        .map_err(|failure| ConfigError {
            file: file.to_owned(),
            path: String::new(),
            message: Problem::Unreachable(Box::new(failure)),
        })
}

#[cfg(target_arch = "wasm32")]
fn origin() -> String {
    web_sys::window()
        .and_then(|window| window.location().origin().ok())
        .unwrap_or_default()
}

#[cfg(not(target_arch = "wasm32"))]
pub fn dir() -> Result<std::path::PathBuf, ConfigError> {
    std::env::var_os(CONFIG_DIR_VAR)
        .filter(|dir| !dir.is_empty())
        .map(std::path::PathBuf::from)
        .ok_or_else(|| ConfigError {
            file: CONFIG_DIR_VAR.to_owned(),
            path: String::new(),
            message: Problem::DirUnset,
        })
}

#[cfg(not(target_arch = "wasm32"))]
pub fn load() -> Result<AppConfig, ConfigError> {
    let dir = dir()?;
    let read = |file: &'static str| {
        let path = dir.join(file);
        std::fs::read(&path).map_err(|error| ConfigError {
            file: file.to_owned(),
            path: String::new(),
            message: Problem::Said(format!("{}: {error}", path.display())),
        })
    };
    let meerkat = read(schema::MEERKAT_FILE)?;
    let theme = read(theme::THEME_FILE)?;
    let repos = read(schema::REPOS_FILE)?;
    let project = read(schema::PROJECT_FILE)?;
    assemble(&meerkat, &theme, &repos, &project)
}

#[cfg(test)]
mod tests {
    use super::*;

    fn example() -> [Vec<u8>; 4] {
        let dir = std::path::Path::new(env!("CARGO_MANIFEST_DIR")).join("../../../../config.example");
        let read = |file: &str| {
            std::fs::read(dir.join(file))
                .unwrap_or_else(|error| panic!("config.example/{file}: {error}"))
        };
        [
            read(schema::MEERKAT_FILE),
            read(theme::THEME_FILE),
            read(schema::REPOS_FILE),
            read(schema::PROJECT_FILE),
        ]
    }

    #[test]
    fn blob_sha_matches_git_hash_object() {
        assert_eq!(
            blob_sha(b""),
            "e69de29bb2d1d6434b8b29ae775ad8c2e48c5391"
        );
        assert_eq!(
            blob_sha(b"hello\n"),
            "ce013625030ba8dba906f756967f9e9ca394464a"
        );
    }

    #[test]
    fn loading_records_each_files_blob_sha() {
        let [meerkat, theme, repos, project] = example();
        let config = assemble(&meerkat, &theme, &repos, &project).unwrap();
        let expected = [
            (schema::MEERKAT_FILE, &meerkat),
            (theme::THEME_FILE, &theme),
            (schema::REPOS_FILE, &repos),
            (schema::PROJECT_FILE, &project),
        ];
        assert_eq!(config.loaded.len(), expected.len());
        for (loaded, (file, bytes)) in config.loaded.iter().zip(expected) {
            assert_eq!(loaded.file, file);
            assert_eq!(loaded.sha, blob_sha(bytes), "{file}");
            assert_eq!(loaded.sha.len(), 40, "{file}");
        }
    }

    #[test]
    fn a_bad_file_names_itself_and_its_key() {
        let [meerkat, theme, repos, project] = example();
        let unknown = String::from_utf8(meerkat).unwrap() + "unexpectedKey: 1\n";
        let error = assemble(unknown.as_bytes(), &theme, &repos, &project).unwrap_err();
        assert_eq!(error.file, schema::MEERKAT_FILE);
        assert_eq!(error.path, "unexpectedKey");
        assert!(matches!(&error.message, Problem::Said(said) if said.contains("unknown field")), "{:?}", error.message);
    }

    #[test]
    fn a_file_that_is_not_utf8_is_an_error() {
        let [_, theme, repos, project] = example();
        let error = assemble(&[0xff, 0xfe], &theme, &repos, &project).unwrap_err();
        assert_eq!(error.file, schema::MEERKAT_FILE);
        assert!(matches!(error.message, Problem::NotUtf8(_)), "{:?}", error.message);
    }
}
