use crate::protocol::bindings::{declare, sample_response};
use crate::protocol::modules::acc::{AccBlocked, AccState, AccView};
use crate::protocol::{Reply, Request, UiToHost};

pub(crate) fn typescript() -> String {
    let mut text = String::new();
    declare::<AccState>(&mut text);
    declare::<AccBlocked>(&mut text);
    declare::<AccView>(&mut text);
    text
}
pub(crate) fn corpus() -> serde_json::Value {
    let value = AccView {
        state: AccState::Off,
        reason: None,
        game_open: false,
        port: true,
        password: true,
    };
    let blocked = AccView {
        state: AccState::Blocked,
        reason: Some(AccBlocked::ReadOnly),
        game_open: true,
        port: false,
        password: false,
    };
    let host = [
        sample_response(Reply::AccGet {
            value: value.clone(),
        }),
        sample_response(Reply::AccEnable { value }),
        sample_response(Reply::AccDisable { value: blocked }),
    ];
    let ui = [
        Request::AccGet {},
        Request::AccEnable {},
        Request::AccDisable {},
    ]
    .map(|request| UiToHost::Request { id: 1, request });
    serde_json::json!({"host":host,"ui":ui})
}
