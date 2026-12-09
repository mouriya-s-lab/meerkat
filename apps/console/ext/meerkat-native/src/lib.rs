pub mod attention;
pub mod config;
pub mod configrepo;
pub mod console;
pub mod dag;
pub mod detail;
pub mod digest;
pub mod env;
pub mod failure;
pub mod gh;
mod http;
pub mod icon;
pub mod js;
pub mod programs;
pub mod target;
pub mod time;
pub mod views;

use nsh_core::prelude::*;

#[native_module("meerkat-native")]
fn native(registry: &mut Registry) {
    registry
        .register::<icon::Icon>()
        .module::<env::Env>()
        .module::<views::shell::Shell>()
        .class::<console::Console>();
}
