
use nsh_core::prelude::{HttpRequest, HttpResponse, fetch};
use serde::{Deserialize, de::DeserializeOwned};

use crate::failure::Failure;

pub(crate) async fn json<T: DeserializeOwned>(request: HttpRequest) -> Result<T, Failure> {
    let url = request.url.clone();
    let body = bytes(request).await?;
    parse(&url, &body)
}

pub(crate) fn parse<T: DeserializeOwned>(url: &str, body: &[u8]) -> Result<T, Failure> {
    serde_json::from_slice(body).map_err(|error| Failure::Unparsable {
        url: url.to_owned(),
        error: error.to_string(),
    })
}

pub(crate) async fn bytes(request: HttpRequest) -> Result<Vec<u8>, Failure> {
    let url = request.url.clone();
    let response = send(request).await?;
    if !response.ok() {
        return Err(failure(&url, &response));
    }
    Ok(response.body)
}

pub(crate) async fn send(request: HttpRequest) -> Result<HttpResponse, Failure> {
    let url = request.url.clone();
    fetch(request).await.map_err(|error| Failure::Said(format!("{url}: {error}")))
}

pub(crate) fn failure(url: &str, response: &HttpResponse) -> Failure {
    Failure::Said(format!(
        "{url}: HTTP {}{}",
        response.status(),
        error_message(&response.body)
            .map(|message| format!(" {message}"))
            .unwrap_or_default()
    ))
}

fn error_message(body: &[u8]) -> Option<String> {
    #[derive(Deserialize)]
    struct ErrorBody {
        error: Option<String>,
        message: Option<String>,
    }
    if let Ok(ErrorBody { error, message }) = serde_json::from_slice::<ErrorBody>(body) {
        let joined = [error, message]
            .into_iter()
            .flatten()
            .collect::<Vec<_>>()
            .join(": ");
        if !joined.is_empty() {
            return Some(joined);
        }
    }
    let text = String::from_utf8_lossy(body);
    let line = text.lines().map(str::trim).find(|line| !line.is_empty())?;
    Some(line.chars().take(200).collect())
}
