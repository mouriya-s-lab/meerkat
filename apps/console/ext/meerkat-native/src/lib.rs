pub mod attention;
pub mod config;
pub mod configrepo;
pub mod dag;
pub mod detail;
pub mod digest;
pub mod failure;
pub mod gh;
mod http;
pub mod programs;
pub mod time;

use nsh_core::prelude::*;

#[native_module("meerkat-native")]
fn native(registry: &mut Registry) {
    let _ = registry;
}
