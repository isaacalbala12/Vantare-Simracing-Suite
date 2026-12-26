//! Owned wire variants. The build assembles the closed transport enums.
use serde::{Deserialize, Serialize};
#[cfg(any(test, feature = "bindings"))]
use ts_rs::TS;

#[cfg_attr(any(test, feature = "bindings"), derive(TS))]
#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
#[serde(tag = "method", deny_unknown_fields)]
pub enum Request {
    #[serde(rename = "engineer.get")]
    EngineerGet {},
    #[serde(rename = "engineer.save", rename_all = "camelCase")]
    EngineerSave {
        settings: crate::engineer::EngineerPrefs,
        base_revision: String,
    },
    #[serde(rename = "engineer.restart")]
    EngineerRestart {},
    #[serde(rename = "engineer.preview")]
    EngineerPreview { intent: String },
    #[serde(rename = "engineer.history.list")]
    EngineerHistoryList {},
    #[serde(rename = "engineer.history.get")]
    EngineerHistoryGet { id: String },
}
#[cfg_attr(any(test, feature = "bindings"), derive(TS))]
#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
#[serde(tag = "method", deny_unknown_fields)]
pub enum Reply {
    #[serde(rename = "engineer.get")]
    EngineerGet {
        value: crate::engineer::EngineerView,
    },
    #[serde(rename = "engineer.save")]
    EngineerSave {
        value: crate::engineer::EngineerView,
        rejected: Option<crate::engineer::EngineerKeyRejection>,
    },
    #[serde(rename = "engineer.restart")]
    EngineerRestart {
        value: crate::engineer::EngineerView,
    },
    #[serde(rename = "engineer.preview")]
    EngineerPreview {
        result: crate::engineer::EngineerPreviewResult,
    },
    #[serde(rename = "engineer.history.list")]
    EngineerHistoryList {
        races: Vec<crate::engineer::EngineerRace>,
    },
    #[serde(rename = "engineer.history.get")]
    EngineerHistoryGet {
        value: crate::engineer::EngineerRaceDetail,
    },
}
#[cfg_attr(any(test, feature = "bindings"), derive(TS))]
#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
#[serde(tag = "kind", rename_all = "camelCase", deny_unknown_fields)]
pub enum HostError {
    EngineerConflict {
        current: crate::engineer::EngineerView,
    },
}
#[cfg_attr(any(test, feature = "bindings"), derive(TS))]
#[derive(Clone, Copy, PartialOrd, Ord, Debug, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub enum Topic {
    Engineer,
}
#[cfg_attr(any(test, feature = "bindings"), derive(TS))]
#[derive(Clone, Debug, PartialEq, Eq, Serialize, Deserialize)]
#[serde(tag = "topic", rename_all = "camelCase", deny_unknown_fields)]
pub enum Event {
    Engineer {
        value: crate::engineer::EngineerView,
    },
}

#[cfg(any(test, feature = "bindings"))]
pub(crate) mod bindings;
