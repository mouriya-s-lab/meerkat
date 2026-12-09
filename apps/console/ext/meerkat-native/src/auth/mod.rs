pub mod loopback;
pub mod view;

use nsh_core::prelude::HttpResponse;
use serde::{Deserialize, Serialize};
use ts_rs::TS;

use crate::{
    failure::Failure,
    http,
    programs::{ProgramClient, error_body},
    views::FailureView,
};

#[derive(Debug, Clone, Copy, PartialEq, Eq, Hash, PartialOrd, Ord, Serialize, Deserialize, TS)]
#[serde(rename_all = "camelCase")]
pub enum AuthRuntime {
    Omp,
    Agy,
}

crate::js_serde!(AuthRuntime);

#[derive(Debug, Clone, PartialEq, Eq, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct AuthStatus {
    pub store_id: String,
    pub omp: Option<OmpStatus>,
    pub agy: Option<AgyStatus>,
    pub flows: Vec<Flow>,
}

#[derive(Debug, Clone, PartialEq, Eq, Deserialize)]
pub struct OmpStatus {
    pub providers: Vec<OmpProvider>,
    pub accounts: Vec<OmpAccount>,
}

#[derive(Debug, Clone, PartialEq, Eq, Deserialize)]
pub struct OmpProvider {
    pub id: String,
    pub name: String,
    pub available: bool,
    pub authenticated: bool,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Default, Serialize, TS)]
#[serde(rename_all = "snake_case")]
pub enum AccountKind {
    Oauth,
    ApiKey,
    #[default]
    Other,
}

fn account_kind<'de, D: serde::Deserializer<'de>>(d: D) -> Result<AccountKind, D::Error> {
    Ok(match Option::<String>::deserialize(d)?.as_deref() {
        Some("oauth") => AccountKind::Oauth,
        Some("api_key") => AccountKind::ApiKey,
        _ => AccountKind::Other,
    })
}

#[derive(Debug, Clone, PartialEq, Eq, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct OmpAccount {
    pub credential_id: i64,
    pub provider: String,
    #[serde(default)]
    pub label: String,
    #[serde(default)]
    pub detail: String,
    #[serde(default, rename = "type", deserialize_with = "account_kind")]
    pub kind: AccountKind,
    pub active: bool,
}

#[derive(Debug, Clone, PartialEq, Eq, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct AgyStatus {
    pub logged_in: bool,
    #[serde(default)]
    pub email: String,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, Deserialize, TS)]
#[serde(rename_all = "camelCase")]
pub enum FlowState {
    Pending,
    Succeeded,
    Failed,
    Cancelled,
    Expired,
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, TS)]
#[serde(tag = "kind", rename_all = "camelCase")]
pub enum FlowStep {
    Starting,
    #[serde(rename_all = "camelCase")]
    OauthLoopback { auth_url: String },
    #[serde(rename_all = "camelCase")]
    DeviceCode { verification_uri: String, user_code: String, prompt: String },
    #[serde(rename_all = "camelCase")]
    ManualCode { auth_url: String, prompt: String },
    RiskAck { prompt: String },
}

#[derive(Deserialize)]
#[serde(rename_all = "snake_case")]
enum FlowKindWire {
    OauthLoopback,
    DeviceCode,
    ManualCode,
    RiskAck,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct FlowWire {
    id: String,
    runtime: AuthRuntime,
    provider: String,
    state: FlowState,
    #[serde(default)]
    kind: Option<FlowKindWire>,
    #[serde(default)]
    auth_url: String,
    #[serde(default)]
    verification_uri: String,
    #[serde(default)]
    user_code: String,
    #[serde(default)]
    prompt: String,
    #[serde(default)]
    error: String,
    created_at: String,
    expires_at: String,
}

#[derive(Debug, Clone, PartialEq, Eq, Deserialize)]
#[serde(from = "FlowWire")]
pub struct Flow {
    pub id: String,
    pub runtime: AuthRuntime,
    pub provider: String,
    pub state: FlowState,
    pub step: FlowStep,
    pub error: Option<String>,
    pub created_at: String,
    pub expires_at: String,
}

impl From<FlowWire> for Flow {
    fn from(w: FlowWire) -> Self {
        let step = match w.kind {
            None => FlowStep::Starting,
            Some(FlowKindWire::OauthLoopback) => FlowStep::OauthLoopback { auth_url: w.auth_url },
            Some(FlowKindWire::DeviceCode) => FlowStep::DeviceCode {
                verification_uri: w.verification_uri,
                user_code: w.user_code,
                prompt: w.prompt,
            },
            Some(FlowKindWire::ManualCode) => FlowStep::ManualCode { auth_url: w.auth_url, prompt: w.prompt },
            Some(FlowKindWire::RiskAck) => FlowStep::RiskAck { prompt: w.prompt },
        };
        Flow {
            id: w.id,
            runtime: w.runtime,
            provider: w.provider,
            state: w.state,
            step,
            error: Some(w.error).filter(|e| !e.is_empty()),
            created_at: w.created_at,
            expires_at: w.expires_at,
        }
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub enum Delivery {
    Callback,
    Input,
    Confirm,
    Watch,
    Wait,
}

impl Flow {
    pub fn delivery(&self) -> Delivery {
        match &self.step {
            FlowStep::OauthLoopback { .. } => Delivery::Callback,
            FlowStep::ManualCode { .. } => Delivery::Input,
            FlowStep::RiskAck { .. } => Delivery::Confirm,
            FlowStep::DeviceCode { .. } => Delivery::Watch,
            FlowStep::Starting => Delivery::Wait,
        }
    }

    pub fn catchable_url(&self) -> Option<&str> {
        match (&self.step, self.runtime) {
            (FlowStep::OauthLoopback { auth_url }, AuthRuntime::Omp)
            | (FlowStep::ManualCode { auth_url, .. }, AuthRuntime::Agy) => Some(auth_url),
            (FlowStep::OauthLoopback { .. }, AuthRuntime::Agy)
            | (FlowStep::ManualCode { .. }, AuthRuntime::Omp)
            | (FlowStep::DeviceCode { .. } | FlowStep::RiskAck { .. } | FlowStep::Starting, _) => None,
        }
    }
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub enum Availability {
    Off,
    On(AuthStatus),
    Broken { message: String },
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, TS)]
#[serde(tag = "kind", rename_all = "camelCase")]
pub enum AuthFailure {
    Unauthorized,
    StateMismatch,
    Invalid { message: String },
    NotMounted,
    Disabled { message: String },
    UnknownFlow,
    FlowActive { message: String },
    AuthBusy,
    NotPending { message: String },
    Conflict { message: String },
    ProviderNotStored { message: String },
    Upstream { message: String },
    Timeout { message: String },
    Unavailable { status: u16, message: String },
    Transport { error: FailureView },
    BadInput { message: String },
    NotReady,
}

crate::js_out!(AuthFailure, FlowStep, FlowState, Delivery, AccountKind);

pub fn failure_of(status: u16, body: &[u8]) -> AuthFailure {
    let (code, message) = error_body(body);
    match (status, code.as_str()) {
        (401, _) => AuthFailure::Unauthorized,
        (400, "state_mismatch") => AuthFailure::StateMismatch,
        (400, _) => AuthFailure::Invalid { message },
        (404, "runtime_disabled") => AuthFailure::Disabled { message },
        (404, "unknown_flow") => AuthFailure::UnknownFlow,
        (404, _) => AuthFailure::NotMounted,
        (409, "flow_active") => AuthFailure::FlowActive { message },
        (409, "auth_busy") => AuthFailure::AuthBusy,
        (409, "flow_not_pending" | "no_pending_input" | "wrong_flow_kind") => AuthFailure::NotPending { message },
        (409, _) => AuthFailure::Conflict { message },
        (422, _) => AuthFailure::ProviderNotStored { message },
        (502, _) => AuthFailure::Upstream { message },
        (504, _) => AuthFailure::Timeout { message },
        _ => AuthFailure::Unavailable { status, message },
    }
}

fn transport(failure: Failure) -> AuthFailure {
    AuthFailure::Transport { error: FailureView::from(&failure) }
}

pub fn availability_of(url: &str, response: &HttpResponse) -> Result<Availability, Failure> {
    match response.status() {
        200 => http::parse(url, &response.body).map(Availability::On),
        404 => Ok(Availability::Off),
        502 => {
            let (code, message) = error_body(&response.body);
            if code == "runtime_error" {
                Ok(Availability::Broken { message })
            } else {
                Err(http::failure(url, response))
            }
        }
        _ => Err(http::failure(url, response)),
    }
}

pub fn flow_of(expected: u16, url: &str, response: &HttpResponse) -> Result<Flow, AuthFailure> {
    if response.status() == expected {
        http::parse(url, &response.body).map_err(transport)
    } else {
        Err(failure_of(response.status(), &response.body))
    }
}

pub fn done_of(response: &HttpResponse) -> Result<(), AuthFailure> {
    match response.status() {
        204 => Ok(()),
        status => Err(failure_of(status, &response.body)),
    }
}

#[derive(Serialize)]
#[serde(rename_all = "camelCase")]
struct StartBody<'a> {
    runtime: AuthRuntime,
    provider: &'a str,
}

#[derive(Serialize)]
#[serde(rename_all = "camelCase")]
struct CallbackBody<'a> {
    callback_url: &'a str,
}

#[derive(Serialize)]
struct InputBody<'a> {
    value: &'a str,
}

#[derive(Serialize)]
#[serde(rename_all = "camelCase")]
struct ApiKeyBody<'a> {
    provider: &'a str,
    api_key: &'a str,
}

#[derive(Serialize)]
#[serde(rename_all = "camelCase")]
struct OmpLogoutBody<'a> {
    provider: &'a str,
    credential_id: i64,
}

pub mod requests {
    use nsh_core::prelude::HttpRequest;

    use super::*;
    use crate::programs::Method;

    pub fn status(client: &ProgramClient) -> HttpRequest {
        client.request(Method::Get, "/v1/auth/status")
    }

    pub fn start(client: &ProgramClient, runtime: AuthRuntime, provider: &str) -> HttpRequest {
        client.json_request(Method::Post, "/v1/auth/flows", &StartBody { runtime, provider })
    }

    pub fn flow(client: &ProgramClient, id: &str) -> HttpRequest {
        client.request(Method::Get, &format!("/v1/auth/flows/{id}"))
    }

    pub fn callback(client: &ProgramClient, id: &str, callback_url: &str) -> HttpRequest {
        client.json_request(Method::Post, &format!("/v1/auth/flows/{id}/callback"), &CallbackBody { callback_url })
    }

    pub fn input(client: &ProgramClient, id: &str, value: &str) -> HttpRequest {
        client.json_request(Method::Post, &format!("/v1/auth/flows/{id}/input"), &InputBody { value })
    }

    pub fn cancel(client: &ProgramClient, id: &str) -> HttpRequest {
        client.request(Method::Delete, &format!("/v1/auth/flows/{id}"))
    }

    pub fn api_key(client: &ProgramClient, provider: &str, api_key: &str) -> HttpRequest {
        client.json_request(Method::Post, "/v1/auth/omp/api-key", &ApiKeyBody { provider, api_key })
    }

    pub fn omp_logout(client: &ProgramClient, provider: &str, credential_id: i64) -> HttpRequest {
        client.json_request(Method::Post, "/v1/auth/omp/logout", &OmpLogoutBody { provider, credential_id })
    }

    pub fn agy_logout(client: &ProgramClient) -> HttpRequest {
        client.request(Method::Post, "/v1/auth/agy/logout")
    }
}

pub async fn status(client: &ProgramClient) -> Result<Availability, Failure> {
    let request = requests::status(client);
    let url = request.url.clone();
    let response = http::send(request).await?;
    availability_of(&url, &response)
}

async fn exchange(request: nsh_core::prelude::HttpRequest) -> Result<(String, HttpResponse), AuthFailure> {
    let url = request.url.clone();
    http::send(request).await.map(|response| (url, response)).map_err(transport)
}

pub async fn start(client: &ProgramClient, runtime: AuthRuntime, provider: &str) -> Result<Flow, AuthFailure> {
    let (url, response) = exchange(requests::start(client, runtime, provider)).await?;
    flow_of(201, &url, &response)
}

pub async fn flow(client: &ProgramClient, id: &str) -> Result<Flow, AuthFailure> {
    let (url, response) = exchange(requests::flow(client, id)).await?;
    flow_of(200, &url, &response)
}

pub async fn callback(client: &ProgramClient, id: &str, callback_url: &str) -> Result<Flow, AuthFailure> {
    let (url, response) = exchange(requests::callback(client, id, callback_url)).await?;
    flow_of(202, &url, &response)
}

pub async fn input(client: &ProgramClient, id: &str, value: &str) -> Result<Flow, AuthFailure> {
    let (url, response) = exchange(requests::input(client, id, value)).await?;
    flow_of(202, &url, &response)
}

pub async fn cancel(client: &ProgramClient, id: &str) -> Result<Flow, AuthFailure> {
    let (url, response) = exchange(requests::cancel(client, id)).await?;
    flow_of(200, &url, &response)
}

pub async fn api_key(client: &ProgramClient, provider: &str, api_key: &str) -> Result<(), AuthFailure> {
    let (_, response) = exchange(requests::api_key(client, provider, api_key)).await?;
    done_of(&response)
}

pub async fn omp_logout(client: &ProgramClient, provider: &str, credential_id: i64) -> Result<(), AuthFailure> {
    let (_, response) = exchange(requests::omp_logout(client, provider, credential_id)).await?;
    done_of(&response)
}

pub async fn agy_logout(client: &ProgramClient) -> Result<(), AuthFailure> {
    let (_, response) = exchange(requests::agy_logout(client)).await?;
    done_of(&response)
}

#[cfg(test)]
mod tests {
    use nsh_core::prelude::HttpResponse;

    use super::*;
    use crate::{config::BaseUrl, programs::Program};

    fn client(token: Option<&str>) -> ProgramClient {
        ProgramClient::new(
            Program::Council,
            BaseUrl::try_from("http://council.test/".to_owned()).unwrap(),
            token.map(str::to_owned),
        )
    }

    fn response(status: u16, body: &str) -> HttpResponse {
        let mut response = HttpResponse::default();
        response.head.status = status;
        response.body = body.as_bytes().to_vec();
        response
    }

    fn authorization(request: &nsh_core::prelude::HttpRequest) -> Option<&str> {
        request
            .headers
            .iter()
            .find(|(name, _)| name.eq_ignore_ascii_case("authorization"))
            .map(|(_, value)| value.as_str())
    }

    fn body(request: &nsh_core::prelude::HttpRequest) -> serde_json::Value {
        match &request.body {
            nsh_core::platform::HttpBody::Bytes(bytes) => serde_json::from_slice(bytes).unwrap(),
            other => panic!("expected a JSON body, got {other:?}"),
        }
    }

    #[test]
    fn every_route_matches_the_bridge_and_only_mutations_carry_the_token() {
        let with = client(Some("op-token"));
        let routes = [
            (requests::status(&with), "GET", "http://council.test/v1/auth/status"),
            (requests::start(&with, AuthRuntime::Omp, "anthropic"), "POST", "http://council.test/v1/auth/flows"),
            (requests::flow(&with, "f1"), "GET", "http://council.test/v1/auth/flows/f1"),
            (requests::callback(&with, "f1", "http://localhost:1/cb?code=c&state=s"), "POST", "http://council.test/v1/auth/flows/f1/callback"),
            (requests::input(&with, "f1", "yes"), "POST", "http://council.test/v1/auth/flows/f1/input"),
            (requests::cancel(&with, "f1"), "DELETE", "http://council.test/v1/auth/flows/f1"),
            (requests::api_key(&with, "openai", "sk-1"), "POST", "http://council.test/v1/auth/omp/api-key"),
            (requests::omp_logout(&with, "anthropic", 7), "POST", "http://council.test/v1/auth/omp/logout"),
            (requests::agy_logout(&with), "POST", "http://council.test/v1/auth/agy/logout"),
        ];
        for (request, method, url) in &routes {
            assert_eq!((request.method.as_str(), request.url.as_str()), (*method, *url));
            let expected = (*method != "GET").then_some("Bearer op-token");
            assert_eq!(authorization(request), expected, "{method} {url}");
        }
        assert_eq!(body(&routes[1].0), serde_json::json!({"runtime": "omp", "provider": "anthropic"}));
        assert_eq!(body(&routes[3].0), serde_json::json!({"callbackUrl": "http://localhost:1/cb?code=c&state=s"}));
        assert_eq!(body(&routes[4].0), serde_json::json!({"value": "yes"}));
        assert_eq!(body(&routes[6].0), serde_json::json!({"provider": "openai", "apiKey": "sk-1"}));
        assert_eq!(body(&routes[7].0), serde_json::json!({"provider": "anthropic", "credentialId": 7}));
        let without = client(None);
        assert_eq!(authorization(&requests::agy_logout(&without)), None);
        assert_eq!(authorization(&requests::cancel(&without, "f1")), None);
    }

    #[test]
    fn status_answers_map_to_availability() {
        let body = r#"{"storeId":"s1","omp":{"providers":[{"id":"anthropic","name":"Anthropic","available":true,"authenticated":true}],"accounts":[{"credentialId":3,"provider":"anthropic","label":"me@example.com","detail":"max plan","type":"oauth","active":true},{"credentialId":4,"provider":"openai","label":"API key #4","type":"api_key","active":true}]},"agy":{"loggedIn":true,"email":"op@example.com"},"flows":[]}"#;
        let Ok(Availability::On(status)) = availability_of("u", &response(200, body)) else { panic!() };
        assert_eq!(status.store_id, "s1");
        let omp = status.omp.unwrap();
        assert_eq!(omp.accounts[0].kind, AccountKind::Oauth);
        assert_eq!(omp.accounts[1].kind, AccountKind::ApiKey);
        assert_eq!(omp.accounts[1].detail, "");
        assert_eq!(status.agy.unwrap().email, "op@example.com");
        let disabled = r#"{"storeId":"s2","omp":null,"agy":null,"flows":[]}"#;
        let Ok(Availability::On(status)) = availability_of("u", &response(200, disabled)) else { panic!() };
        assert_eq!((status.omp, status.agy), (None, None));
        assert_eq!(availability_of("u", &response(404, "404 page not found")), Ok(Availability::Off));
        assert_eq!(
            availability_of("u", &response(502, r#"{"error":"runtime_error","message":"agy: agyauth: oauth_creds.json is not a valid token file"}"#)),
            Ok(Availability::Broken { message: "agy: agyauth: oauth_creds.json is not a valid token file".into() })
        );
        assert!(availability_of("u", &response(503, r#"{"error":"shutting_down","message":"x"}"#)).is_err());
    }

    #[test]
    fn flows_parse_into_their_step() {
        let flow = |extra: &str| -> Flow {
            serde_json::from_str(&format!(
                r#"{{"id":"f","runtime":"omp","provider":"anthropic","state":"pending"{extra},"createdAt":"2026-12-10T00:00:00Z","expiresAt":"2026-12-10T00:10:00Z"}}"#
            ))
            .unwrap()
        };
        assert_eq!(flow("").step, FlowStep::Starting);
        let loopback = flow(r#","kind":"oauth_loopback","authUrl":"https://auth.example/a?redirect_uri=http%3A%2F%2Flocalhost%3A54545%2Fcallback&state=s""#);
        assert!(matches!(&loopback.step, FlowStep::OauthLoopback { auth_url } if auth_url.contains("54545")));
        assert_eq!(loopback.delivery(), Delivery::Callback);
        assert!(loopback.catchable_url().is_some());
        let device = flow(r#","kind":"device_code","verificationUri":"https://github.com/login/device","userCode":"ABCD-1234","prompt":"Enter code: ABCD-1234""#);
        assert_eq!(
            device.step,
            FlowStep::DeviceCode { verification_uri: "https://github.com/login/device".into(), user_code: "ABCD-1234".into(), prompt: "Enter code: ABCD-1234".into() }
        );
        assert_eq!((device.delivery(), device.catchable_url()), (Delivery::Watch, None));
        let manual = flow(r#","kind":"manual_code","authUrl":"https://auth.example/a","prompt":"Paste the code""#);
        assert_eq!((manual.delivery(), manual.catchable_url()), (Delivery::Input, None));
        let risk = flow(r#","kind":"risk_ack","prompt":"Use at your own risk?""#);
        assert_eq!(risk.delivery(), Delivery::Confirm);
        let failed = flow(r#","error":"Authorization failed: access_denied""#);
        assert_eq!(failed.error.as_deref(), Some("Authorization failed: access_denied"));
        let agy: Flow = serde_json::from_str(r#"{"id":"g","runtime":"agy","provider":"google","state":"pending","kind":"manual_code","authUrl":"https://accounts.google.com/o?redirect_uri=http%3A%2F%2F127.0.0.1%3A9%2Fcb&state=z","prompt":"p","createdAt":"a","expiresAt":"b"}"#).unwrap();
        assert!(agy.catchable_url().is_some());
        assert_eq!(agy.delivery(), Delivery::Input);
    }

    #[test]
    fn error_codes_map_to_failures() {
        let e = |status, code: &str| failure_of(status, format!(r#"{{"error":"{code}","message":"m"}}"#).as_bytes());
        assert_eq!(e(401, "unauthorized"), AuthFailure::Unauthorized);
        assert_eq!(e(400, "state_mismatch"), AuthFailure::StateMismatch);
        assert_eq!(e(400, "invalid_request"), AuthFailure::Invalid { message: "m".into() });
        assert_eq!(e(404, "runtime_disabled"), AuthFailure::Disabled { message: "m".into() });
        assert_eq!(e(404, "unknown_flow"), AuthFailure::UnknownFlow);
        assert_eq!(failure_of(404, b"404 page not found\n"), AuthFailure::NotMounted);
        assert_eq!(e(409, "flow_active"), AuthFailure::FlowActive { message: "m".into() });
        assert_eq!(e(409, "auth_busy"), AuthFailure::AuthBusy);
        for code in ["flow_not_pending", "no_pending_input", "wrong_flow_kind"] {
            assert_eq!(e(409, code), AuthFailure::NotPending { message: "m".into() });
        }
        assert_eq!(e(409, "conflict"), AuthFailure::Conflict { message: "m".into() });
        assert_eq!(e(422, "provider_not_stored"), AuthFailure::ProviderNotStored { message: "m".into() });
        for code in ["runtime_error", "login_failed", "callback_failed", "import_failed", "logout_failed"] {
            assert_eq!(e(502, code), AuthFailure::Upstream { message: "m".into() });
        }
        assert_eq!(e(504, "timeout"), AuthFailure::Timeout { message: "m".into() });
        assert_eq!(e(503, "shutting_down"), AuthFailure::Unavailable { status: 503, message: "m".into() });
    }

    #[test]
    fn mutations_succeed_only_on_their_status() {
        assert_eq!(done_of(&response(204, "")), Ok(()));
        assert_eq!(done_of(&response(409, r#"{"error":"conflict","message":"live agy sessions are using the credentials"}"#)), Err(AuthFailure::Conflict { message: "live agy sessions are using the credentials".into() }));
        let flow = r#"{"id":"f","runtime":"agy","provider":"google","state":"succeeded","createdAt":"a","expiresAt":"b"}"#;
        assert_eq!(flow_of(202, "u", &response(202, flow)).unwrap().state, FlowState::Succeeded);
        assert_eq!(flow_of(201, "u", &response(409, r#"{"error":"flow_active","message":"m"}"#)), Err(AuthFailure::FlowActive { message: "m".into() }));
    }
}
