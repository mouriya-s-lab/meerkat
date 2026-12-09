
use nsh_core::prelude::{HttpRequest, HttpResponse};
use serde::{Deserialize, Serialize, de::DeserializeOwned};

use crate::{
    config::BaseUrl,
    failure::{Failure, NoCredential},
    http,
    target::Credential,
};

#[cfg(not(target_arch = "wasm32"))]
const GH_TIMEOUT: std::time::Duration = std::time::Duration::from_secs(10);

#[cfg(not(target_arch = "wasm32"))]
async fn gh_token() -> Result<String, NoCredential> {
    nsh_core::prelude::blocking(|| run_bounded(gh_command(), GH_TIMEOUT))
        .await
        .unwrap_or_else(|error| Err(NoCredential::GhFailed(error.to_string())))
}

#[cfg(not(target_arch = "wasm32"))]
fn gh_command() -> std::process::Command {
    let mut command = std::process::Command::new("gh");
    command
        .args(["auth", "token"])
        .env("GH_PROMPT_DISABLED", "1")
        .stdin(std::process::Stdio::null())
        .stdout(std::process::Stdio::piped())
        .stderr(std::process::Stdio::piped());
    command
}

#[cfg(not(target_arch = "wasm32"))]
fn run_bounded(
    mut command: std::process::Command,
    timeout: std::time::Duration,
) -> Result<String, NoCredential> {
    use std::io::Read;

    let mut child = match command.spawn() {
        Ok(child) => child,
        Err(error) => return Err(NoCredential::GhCannotRun(error.to_string())),
    };
    let (mut stdout, mut stderr) = (child.stdout.take(), child.stderr.take());
    let readers = std::thread::spawn(move || {
        let mut out = Vec::new();
        let mut err = Vec::new();
        if let Some(stdout) = stdout.as_mut() {
            let _ = stdout.read_to_end(&mut out);
        }
        if let Some(stderr) = stderr.as_mut() {
            let _ = stderr.read_to_end(&mut err);
        }
        (out, err)
    });
    let deadline = std::time::Instant::now() + timeout;
    let status = loop {
        match child.try_wait() {
            Ok(Some(status)) => break status,
            Ok(None) if std::time::Instant::now() < deadline => {
                std::thread::sleep(std::time::Duration::from_millis(20));
            }
            Ok(None) => {
                let _ = child.kill();
                let _ = child.wait();
                return Err(NoCredential::GhTimedOut(timeout.as_secs()));
            }
            Err(error) => return Err(NoCredential::GhCannotRun(error.to_string())),
        }
    };
    let (stdout, stderr) = readers.join().unwrap_or_default();
    token_from_gh(Ok(std::process::Output { status, stdout, stderr }))
}

#[cfg(not(target_arch = "wasm32"))]
fn token_from_gh(ran: std::io::Result<std::process::Output>) -> Result<String, NoCredential> {
    match ran {
        Ok(output) if output.status.success() => {
            let token = String::from_utf8_lossy(&output.stdout).trim().to_owned();
            if token.is_empty() { Err(NoCredential::GhSilent) } else { Ok(token) }
        }
        Ok(output) => Err(NoCredential::GhFailed(
            String::from_utf8_lossy(&output.stderr).trim().to_owned(),
        )),
        Err(error) => Err(NoCredential::GhCannotRun(error.to_string())),
    }
}

#[cfg(target_arch = "wasm32")]
async fn gh_token() -> Result<String, NoCredential> {
    Err(NoCredential::GhCannotRun("gh does not run on the web".to_owned()))
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct GitHub {
    api: BaseUrl,
    credential: Credential,
}

impl GitHub {
    pub fn new(api: BaseUrl, credential: Credential) -> Self {
        Self { api, credential }
    }

    async fn request(&self, method: &str, path: &str) -> Result<HttpRequest, Failure> {
        let request = self.bare(method, path);
        match self.credential {
            Credential::None => Ok(request),
            Credential::GhCli => {
                let token = gh_token().await.map_err(Failure::NoCredential)?;
                Ok(request.header("Authorization", format!("Bearer {token}")))
            }
        }
    }

    fn bare(&self, method: &str, path: &str) -> HttpRequest {
        HttpRequest::new(method, self.api.join(path))
            .header("Accept", "application/vnd.github+json")
            .header("X-GitHub-Api-Version", "2022-11-28")
    }

    pub async fn get<T: DeserializeOwned>(&self, path: &str) -> Result<T, Failure> {
        http::json(self.request("GET", path).await?.header("Cache-Control", "no-cache")).await
    }

    pub async fn put<B: Serialize>(&self, path: &str, body: &B) -> Result<HttpResponse, Failure> {
        let body = serde_json::to_vec(body).map_err(|error| Failure::Said(error.to_string()))?;
        let request = self
            .request("PUT", path)
            .await?
            .header("Content-Type", "application/json")
            .body(body);
        http::send(request).await
    }

    pub fn url(&self, path: &str) -> String {
        self.api.join(path)
    }

    pub async fn graphql<V: Serialize, T: DeserializeOwned>(
        &self,
        query: &str,
        variables: &V,
    ) -> Result<T, Failure> {
        #[derive(Serialize)]
        struct Body<'a, V> {
            query: &'a str,
            variables: &'a V,
        }
        #[derive(Deserialize)]
        struct Answer<T> {
            data: Option<T>,
            #[serde(default)]
            errors: Vec<GraphQlError>,
        }
        #[derive(Deserialize)]
        struct GraphQlError {
            message: String,
        }
        let body = serde_json::to_vec(&Body { query, variables })
            .map_err(|error| Failure::Said(error.to_string()))?;
        let request = self
            .request("POST", "/graphql")
            .await?
            .header("Content-Type", "application/json")
            .body(body);
        let answer: Answer<T> = http::json(request).await?;
        match (answer.data, answer.errors.is_empty()) {
            (Some(data), true) => Ok(data),
            (_, false) => Err(Failure::Said(
                answer
                    .errors
                    .into_iter()
                    .map(|error| error.message)
                    .collect::<Vec<_>>()
                    .join("; "),
            )),
            (None, true) => Err(Failure::GraphQlNoData),
        }
    }
}

#[cfg(all(test, unix))]
mod tests {
    use std::{
        io,
        os::unix::process::ExitStatusExt,
        process::{ExitStatus, Output},
    };

    use super::{run_bounded, token_from_gh};
    use crate::failure::NoCredential;

    fn ran(code: i32, stdout: &str, stderr: &str) -> io::Result<Output> {
        Ok(Output {
            status: ExitStatus::from_raw(code << 8),
            stdout: stdout.as_bytes().to_vec(),
            stderr: stderr.as_bytes().to_vec(),
        })
    }

    #[test]
    fn gh_answers_become_the_token_or_why_there_is_none() {
        assert_eq!(token_from_gh(ran(0, "gho_abc\n", "")), Ok("gho_abc".to_owned()));
        assert_eq!(token_from_gh(ran(0, " \n", "")), Err(NoCredential::GhSilent));
        assert_eq!(
            token_from_gh(ran(1, "", "no oauth token\n")),
            Err(NoCredential::GhFailed("no oauth token".to_owned()))
        );
        assert!(matches!(
            token_from_gh(Err(io::Error::from(io::ErrorKind::NotFound))),
            Err(NoCredential::GhCannotRun(_))
        ));
    }

    #[test]
    fn a_hanging_gh_is_cut_off() {
        let mut hang = std::process::Command::new("/bin/sh");
        hang.args(["-c", "sleep 30"])
            .stdin(std::process::Stdio::null())
            .stdout(std::process::Stdio::piped())
            .stderr(std::process::Stdio::piped());
        let started = std::time::Instant::now();
        assert_eq!(
            run_bounded(hang, std::time::Duration::from_millis(200)),
            Err(NoCredential::GhTimedOut(0))
        );
        assert!(started.elapsed() < std::time::Duration::from_secs(5));
        let mut echo = std::process::Command::new("/bin/sh");
        echo.args(["-c", "echo gho_x"])
            .stdin(std::process::Stdio::null())
            .stdout(std::process::Stdio::piped())
            .stderr(std::process::Stdio::piped());
        assert_eq!(run_bounded(echo, std::time::Duration::from_secs(5)), Ok("gho_x".to_owned()));
    }
}
