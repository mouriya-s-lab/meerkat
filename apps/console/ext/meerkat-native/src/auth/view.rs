use serde::Serialize;
use ts_rs::TS;

use super::{
    AccountKind, AuthFailure, AuthRuntime, AuthStatus, Availability, Delivery, Flow, FlowState, FlowStep, OmpStatus,
    loopback::CatcherView,
};
use crate::{time, views::shell::ProgramId};

pub const AGY_PROVIDER: &str = "google";

const MIN_TTL_MS: f64 = 1_000.0;
const MAX_TTL_MS: f64 = 15.0 * 60_000.0;

pub fn ttl_ms(expires_at: &str, now_ms: f64) -> f64 {
    time::parse_ms(expires_at)
        .map_or(MAX_TTL_MS, |at| at - now_ms)
        .clamp(MIN_TTL_MS, MAX_TTL_MS)
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, TS)]
#[serde(tag = "kind", rename_all = "camelCase")]
pub enum FlowOutcome {
    Flow { flow: FlowView, catcher: CatcherView },
    Failed { failure: AuthFailure },
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, TS)]
#[serde(tag = "kind", rename_all = "camelCase")]
pub enum DoneOutcome {
    Done,
    Failed { failure: AuthFailure },
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, TS)]
#[serde(tag = "kind", rename_all = "camelCase")]
pub enum CatchOutcome {
    Forwarded { flow: FlowView },
    Rejected { failure: AuthFailure },
    Stopped,
    TimedOut,
    NotListening,
}

crate::js_out!(FlowOutcome, DoneOutcome, CatchOutcome);

impl AuthFailure {
    pub fn summary(&self) -> String {
        match self {
            AuthFailure::Unauthorized => "the daemon refused the operator token (HTTP 401)".to_owned(),
            AuthFailure::StateMismatch => "the callback does not carry the expected state".to_owned(),
            AuthFailure::NotMounted => "this daemon does not serve /v1/auth".to_owned(),
            AuthFailure::UnknownFlow => "the daemon no longer knows this login".to_owned(),
            AuthFailure::AuthBusy => "another authentication operation holds the auth store".to_owned(),
            AuthFailure::NotReady => "the console is not ready".to_owned(),
            AuthFailure::Transport { .. } => "the daemon could not be reached".to_owned(),
            AuthFailure::Invalid { message }
            | AuthFailure::Disabled { message }
            | AuthFailure::FlowActive { message }
            | AuthFailure::NotPending { message }
            | AuthFailure::Conflict { message }
            | AuthFailure::ProviderNotStored { message }
            | AuthFailure::Upstream { message }
            | AuthFailure::Timeout { message }
            | AuthFailure::Unavailable { message, .. }
            | AuthFailure::BadInput { message } => message.clone(),
        }
    }
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct FlowView {
    pub program: ProgramId,
    pub id: String,
    pub runtime: AuthRuntime,
    pub provider: String,
    pub state: FlowState,
    pub step: FlowStep,
    pub delivery: Delivery,
    pub error: Option<String>,
    pub created_at: String,
    pub expires_at: String,
}

impl FlowView {
    pub fn of(program: ProgramId, flow: &Flow) -> Self {
        FlowView {
            program,
            id: flow.id.clone(),
            runtime: flow.runtime,
            provider: flow.provider.clone(),
            state: flow.state,
            step: flow.step.clone(),
            delivery: flow.delivery(),
            error: flow.error.clone(),
            created_at: flow.created_at.clone(),
            expires_at: flow.expires_at.clone(),
        }
    }
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct AgyView {
    pub program: ProgramId,
    pub logged_in: bool,
    pub email: Option<String>,
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct AccountView {
    pub credential_id: i64,
    pub provider: String,
    pub label: String,
    pub detail: String,
    pub kind: AccountKind,
    pub active: bool,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub enum ProviderAuth {
    Authenticated,
    Unauthenticated,
    Unlisted,
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct ProviderView {
    pub id: String,
    pub name: String,
    pub auth: ProviderAuth,
    pub accounts: Vec<AccountView>,
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct ProviderChoice {
    pub id: String,
    pub name: String,
    pub available: bool,
    pub authenticated: bool,
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct OmpView {
    pub program: ProgramId,
    pub signed_in: Vec<ProviderView>,
    pub choices: Vec<ProviderChoice>,
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, TS)]
#[serde(tag = "kind", rename_all = "camelCase")]
pub enum StoreHealth {
    Ready,
    Broken { message: String },
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, TS)]
#[serde(rename_all = "camelCase")]
pub struct StoreView {
    pub key: String,
    pub store_id: Option<String>,
    pub programs: Vec<ProgramId>,
    pub health: StoreHealth,
    pub agy: Option<AgyView>,
    pub omp: Option<OmpView>,
    pub flows: Vec<FlowView>,
}

crate::js_out!(FlowView, StoreView);

fn account(a: &super::OmpAccount) -> AccountView {
    AccountView {
        credential_id: a.credential_id,
        provider: a.provider.clone(),
        label: a.label.clone(),
        detail: a.detail.clone(),
        kind: a.kind,
        active: a.active,
    }
}

fn omp_view(program: ProgramId, status: &OmpStatus) -> OmpView {
    let mut signed_in: Vec<ProviderView> = status
        .providers
        .iter()
        .map(|p| ProviderView {
            id: p.id.clone(),
            name: p.name.clone(),
            auth: if p.authenticated { ProviderAuth::Authenticated } else { ProviderAuth::Unauthenticated },
            accounts: Vec::new(),
        })
        .collect();
    for a in &status.accounts {
        match signed_in.iter_mut().find(|p| p.id == a.provider) {
            Some(provider) => provider.accounts.push(account(a)),
            None => signed_in.push(ProviderView {
                id: a.provider.clone(),
                name: a.provider.clone(),
                auth: ProviderAuth::Unlisted,
                accounts: vec![account(a)],
            }),
        }
    }
    signed_in.retain(|p| p.auth == ProviderAuth::Authenticated || !p.accounts.is_empty());
    OmpView {
        program,
        signed_in,
        choices: status
            .providers
            .iter()
            .map(|p| ProviderChoice { id: p.id.clone(), name: p.name.clone(), available: p.available, authenticated: p.authenticated })
            .collect(),
    }
}

fn merge(store: &mut StoreView, program: ProgramId, status: &AuthStatus) {
    store.programs.push(program);
    if store.agy.is_none() {
        store.agy = status.agy.as_ref().map(|agy| AgyView {
            program,
            logged_in: agy.logged_in,
            email: Some(agy.email.clone()).filter(|e| !e.is_empty()),
        });
    }
    if store.omp.is_none() {
        store.omp = status.omp.as_ref().map(|omp| omp_view(program, omp));
    }
    store.flows.extend(status.flows.iter().map(|flow| FlowView::of(program, flow)));
}

pub fn stores(sources: &[(ProgramId, Option<&Availability>)]) -> Vec<StoreView> {
    let mut out: Vec<StoreView> = Vec::new();
    for (program, availability) in sources {
        match availability {
            None | Some(Availability::Off) => {}
            Some(Availability::Broken { message }) => out.push(StoreView {
                key: format!(
                    "broken:{}",
                    match program {
                        ProgramId::Council => "council",
                        ProgramId::Guardians => "guardians",
                    }
                ),
                store_id: None,
                programs: vec![*program],
                health: StoreHealth::Broken { message: message.clone() },
                agy: None,
                omp: None,
                flows: Vec::new(),
            }),
            Some(Availability::On(status)) => {
                match out.iter_mut().find(|s| s.store_id.as_deref() == Some(status.store_id.as_str())) {
                    Some(store) => merge(store, *program, status),
                    None => {
                        let mut store = StoreView {
                            key: format!("store:{}", status.store_id),
                            store_id: Some(status.store_id.clone()),
                            programs: Vec::new(),
                            health: StoreHealth::Ready,
                            agy: None,
                            omp: None,
                            flows: Vec::new(),
                        };
                        merge(&mut store, *program, status);
                        out.push(store);
                    }
                }
            }
        }
    }
    out
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub enum AuthProblem {
    SignedOut { runtime: AuthRuntime, provider: String, name: String, programs: Vec<ProgramId> },
    Broken { programs: Vec<ProgramId>, message: String },
}

pub fn problems(stores: &[StoreView]) -> Vec<AuthProblem> {
    let mut out = Vec::new();
    for store in stores {
        if let StoreHealth::Broken { message } = &store.health {
            out.push(AuthProblem::Broken { programs: store.programs.clone(), message: message.clone() });
        }
        if store.agy.as_ref().is_some_and(|agy| !agy.logged_in) {
            out.push(AuthProblem::SignedOut {
                runtime: AuthRuntime::Agy,
                provider: AGY_PROVIDER.to_owned(),
                name: "Antigravity".to_owned(),
                programs: store.programs.clone(),
            });
        }
        for provider in store.omp.iter().flat_map(|omp| &omp.signed_in) {
            if provider.auth == ProviderAuth::Unauthenticated && !provider.accounts.is_empty() {
                out.push(AuthProblem::SignedOut {
                    runtime: AuthRuntime::Omp,
                    provider: provider.id.clone(),
                    name: provider.name.clone(),
                    programs: store.programs.clone(),
                });
            }
        }
    }
    out
}

#[cfg(test)]
mod tests {
    use super::*;

    fn status(json: serde_json::Value) -> Availability {
        Availability::On(serde_json::from_value(json).unwrap())
    }

    fn shared(store: &str, agy: serde_json::Value, flows: serde_json::Value) -> Availability {
        status(serde_json::json!({
            "storeId": store,
            "omp": {
                "providers": [
                    {"id": "anthropic", "name": "Anthropic", "available": true, "authenticated": true},
                    {"id": "openai", "name": "OpenAI", "available": true, "authenticated": false},
                    {"id": "github-copilot", "name": "GitHub Copilot", "available": true, "authenticated": false}
                ],
                "accounts": [
                    {"credentialId": 9, "provider": "anthropic", "label": "other@example.com", "detail": "oauth #9", "type": "oauth", "active": false},
                    {"credentialId": 2, "provider": "openai", "label": "API key #2", "detail": "stored API key #2", "type": "api_key", "active": true},
                    {"credentialId": 6, "provider": "zai", "label": "API key #6", "type": "api_key", "active": true}
                ]
            },
            "agy": agy,
            "flows": flows
        }))
    }

    fn flow(id: &str) -> serde_json::Value {
        serde_json::json!({"id": id, "runtime": "omp", "provider": "anthropic", "state": "pending", "kind": "device_code", "verificationUri": "https://v", "userCode": "AB-12", "createdAt": "a", "expiresAt": "b"})
    }

    #[test]
    fn daemons_sharing_a_store_show_one_card() {
        let council = shared("store-1", serde_json::Value::Null, serde_json::json!([flow("c1")]));
        let guardians = shared("store-1", serde_json::json!({"loggedIn": true, "email": "op@example.com"}), serde_json::json!([flow("g1")]));
        let stores = stores(&[(ProgramId::Council, Some(&council)), (ProgramId::Guardians, Some(&guardians))]);
        assert_eq!(stores.len(), 1);
        let store = &stores[0];
        assert_eq!(store.programs, [ProgramId::Council, ProgramId::Guardians]);
        assert_eq!(store.agy, Some(AgyView { program: ProgramId::Guardians, logged_in: true, email: Some("op@example.com".into()) }));
        let omp = store.omp.as_ref().unwrap();
        assert_eq!(omp.program, ProgramId::Council);
        assert_eq!(
            omp.signed_in.iter().map(|p| (p.id.as_str(), p.auth, p.accounts.len())).collect::<Vec<_>>(),
            [("anthropic", ProviderAuth::Authenticated, 1), ("openai", ProviderAuth::Unauthenticated, 1), ("zai", ProviderAuth::Unlisted, 1)]
        );
        assert_eq!(omp.choices.len(), 3);
        assert_eq!(store.flows.iter().map(|f| (f.program, f.id.as_str())).collect::<Vec<_>>(), [(ProgramId::Council, "c1"), (ProgramId::Guardians, "g1")]);
        assert_eq!(
            problems(&stores),
            [AuthProblem::SignedOut { runtime: AuthRuntime::Omp, provider: "openai".into(), name: "OpenAI".into(), programs: vec![ProgramId::Council, ProgramId::Guardians] }]
        );
    }

    #[test]
    fn separate_stores_stay_apart_and_off_daemons_are_left_out() {
        let council = shared("store-c", serde_json::json!({"loggedIn": false}), serde_json::json!([]));
        let guardians = shared("store-g", serde_json::json!({"loggedIn": true}), serde_json::json!([]));
        let both = stores(&[(ProgramId::Council, Some(&council)), (ProgramId::Guardians, Some(&guardians))]);
        assert_eq!(both.iter().map(|s| s.programs.clone()).collect::<Vec<_>>(), [vec![ProgramId::Council], vec![ProgramId::Guardians]]);
        assert_eq!(both[0].agy.as_ref().unwrap().email, None);
        assert!(problems(&both).contains(&AuthProblem::SignedOut {
            runtime: AuthRuntime::Agy,
            provider: AGY_PROVIDER.into(),
            name: "Antigravity".into(),
            programs: vec![ProgramId::Council]
        }));
        let one = stores(&[(ProgramId::Council, Some(&Availability::Off)), (ProgramId::Guardians, Some(&guardians)), (ProgramId::Council, None)]);
        assert_eq!(one.len(), 1);
        assert_eq!(one[0].programs, [ProgramId::Guardians]);
    }

    #[test]
    fn a_broken_store_is_its_own_card_and_a_problem() {
        let broken = Availability::Broken { message: "agy: agyauth: oauth_creds.json is not a valid token file".into() };
        let all = stores(&[(ProgramId::Guardians, Some(&broken))]);
        assert_eq!(all[0].health, StoreHealth::Broken { message: "agy: agyauth: oauth_creds.json is not a valid token file".into() });
        assert_eq!(problems(&all), [AuthProblem::Broken { programs: vec![ProgramId::Guardians], message: "agy: agyauth: oauth_creds.json is not a valid token file".into() }]);
    }
}
