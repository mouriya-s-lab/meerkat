use nsh_core::{
    JsonValue,
    element::{JsHost, JsIn, JsOwned, JsValue, PropError, TsTypes},
};
use serde::{Serialize, de::DeserializeOwned};
use ts_rs::{Config, TS, TypeVisitor};

fn config() -> Config {
    Config::new().with_large_int("number")
}

struct Declare<'a> {
    types: &'a mut TsTypes,
}

impl TypeVisitor for Declare<'_> {
    fn visit<T: TS + 'static + ?Sized>(&mut self) {
        if T::output_path().is_some() {
            declare::<T>(self.types);
        }
    }
}

pub fn declare<T: TS + 'static + ?Sized>(types: &mut TsTypes) -> String {
    let cfg = config();
    types.declare(std::any::type_name::<T>(), |types| {
        T::visit_dependencies(&mut Declare { types });
        format!("export {}", T::decl(&cfg))
    });
    T::ident(&cfg)
}

pub fn from_js<T: DeserializeOwned>(value: JsIn<'_>) -> Result<T, PropError> {
    let json = JsonValue::from_js(value)?;
    serde_json::from_value(json).map_err(|error| PropError(error.to_string()))
}

pub fn refused<T>(name: &str) -> Result<T, PropError> {
    Err(PropError(format!("{name} only goes from Rust to JS")))
}

pub fn to_js<'a, T: Serialize>(value: &T, host: &'a dyn JsHost) -> Result<JsOwned<'a>, PropError> {
    serde_json::to_value(value)
        .map_err(|error| PropError(error.to_string()))?
        .to_js(host)
}

#[macro_export]
macro_rules! js_serde {
    ($($ty:ty),* $(,)?) => {$(
        impl ::nsh_core::element::JsValue for $ty {
            fn ts_type(types: &mut ::nsh_core::element::TsTypes) -> String {
                $crate::js::declare::<$ty>(types)
            }

            fn from_js(value: ::nsh_core::element::JsIn<'_>) -> Result<Self, ::nsh_core::element::PropError> {
                $crate::js::from_js(value)
            }

            fn to_js<'a>(
                &self,
                host: &'a dyn ::nsh_core::element::JsHost,
            ) -> Result<::nsh_core::element::JsOwned<'a>, ::nsh_core::element::PropError> {
                $crate::js::to_js(self, host)
            }
        }
    )*};
}

#[macro_export]
macro_rules! js_out {
    ($($ty:ty),* $(,)?) => {$(
        impl ::nsh_core::element::JsValue for $ty {
            fn ts_type(types: &mut ::nsh_core::element::TsTypes) -> String {
                $crate::js::declare::<$ty>(types)
            }

            fn from_js(_: ::nsh_core::element::JsIn<'_>) -> Result<Self, ::nsh_core::element::PropError> {
                $crate::js::refused(stringify!($ty))
            }

            fn to_js<'a>(
                &self,
                host: &'a dyn ::nsh_core::element::JsHost,
            ) -> Result<::nsh_core::element::JsOwned<'a>, ::nsh_core::element::PropError> {
                $crate::js::to_js(self, host)
            }
        }
    )*};
}
