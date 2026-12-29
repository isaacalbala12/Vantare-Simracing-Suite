//! Broadcasting de ACC: lo lee y lo escribe el anfitrión; la contraseña no viaja.
use serde::{Deserialize, Serialize};
#[cfg(any(test, feature = "bindings"))]
use ts_rs::TS;

#[cfg_attr(any(test, feature = "bindings"), derive(TS))]
#[derive(Clone, Copy, Debug, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub enum AccState {
    Absent,
    Off,
    ByVantare,
    Already,
    Blocked,
}
#[cfg_attr(any(test, feature = "bindings"), derive(TS))]
#[derive(Clone, Copy, Debug, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub enum AccBlocked {
    NoFolder,
    Unreadable,
    Link,
    ReadOnly,
    TooLarge,
    Copy,
}
#[cfg_attr(any(test, feature = "bindings"), derive(TS))]
#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct AccView {
    pub state: AccState,
    pub reason: Option<AccBlocked>,
    pub game_open: bool,
    pub port: bool,
    pub password: bool,
}
#[cfg_attr(any(test, feature = "bindings"), derive(TS))]
#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
#[serde(tag = "method", deny_unknown_fields)]
pub enum Request {
    #[serde(rename = "acc.get")]
    AccGet {},
    #[serde(rename = "acc.enable")]
    AccEnable {},
    #[serde(rename = "acc.disable")]
    AccDisable {},
}
#[cfg_attr(any(test, feature = "bindings"), derive(TS))]
#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
#[serde(tag = "method", deny_unknown_fields)]
pub enum Reply {
    #[serde(rename = "acc.get")]
    AccGet {
        value: crate::protocol::modules::acc::AccView,
    },
    #[serde(rename = "acc.enable")]
    AccEnable {
        value: crate::protocol::modules::acc::AccView,
    },
    #[serde(rename = "acc.disable")]
    AccDisable {
        value: crate::protocol::modules::acc::AccView,
    },
}

#[cfg(any(test, feature = "bindings"))]
pub(crate) mod bindings;
