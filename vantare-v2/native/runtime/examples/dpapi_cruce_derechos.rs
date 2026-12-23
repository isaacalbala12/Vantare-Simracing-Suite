//! Sonda de cruce Rust↔Go (#3049) de los derechos: el `Owner` real del núcleo
//! sobre una raíz temporal. La identidad del equipo es inventada: no lee el registro.
//! Entrada: lista JSON de órdenes por stdin. Salida: lista JSON de resultados.
use std::io::Read as _;
use std::path::PathBuf;
use std::time::Duration;

use chrono::{DateTime, Utc};
use serde_json::{Value, json};
use vantare_domain::{Quality, SessionId, SessionKind, Snapshot, SourceKind, SourceState};
use vantare_runtime::rights::{Devices, Owner};

// Nanosegundos: el núcleo real compara el reloj de pared con esa precisión.
fn time(nanos: &Value) -> DateTime<Utc> {
    DateTime::from_timestamp_nanos(nanos.as_i64().expect("reloj"))
}
fn tick(step: &Value) -> Duration {
    Duration::from_millis(step["tick"].as_u64().unwrap_or_default())
}

fn run(owner: &mut Owner, step: &Value) -> vantare_services::Result<()> {
    let now = time(&step["now"]);
    let text = || step["credential"].as_str().expect("credencial").to_owned();
    match step["op"].as_str().expect("orden") {
        "install" => owner.install(text(), now, tick(step)),
        "install_online" => owner.install_online(text(), now, tick(step)),
        "invalidate" => owner.invalidate(now, tick(step)),
        "advance" => {
            let mut snapshot = Snapshot::default();
            snapshot.state.session.id = SessionId(step["session"].as_u64().unwrap_or(47));
            snapshot.origin.source.kind = SourceKind::Live;
            snapshot.state.source_state = if step["live"].as_bool().unwrap_or(false) {
                SourceState::Live
            } else {
                SourceState::Waiting
            };
            // Con circuito, la sesión es identificable y la gracia sobrevive al reinicio.
            let started = step["track"].as_str().map(|track| {
                snapshot.origin.source.simulator = "lmu";
                snapshot.state.session.track_name = Quality::Reliable(track.into());
                snapshot.state.session.kind = Quality::Reliable(SessionKind::Race);
                "inicio-inventado"
            });
            owner
                .advance_observed_session(&snapshot, started, now, now, tick(step))
                .map(|_| ())
        }
        "open" => Ok(()),
        other => panic!("orden desconocida {other}"),
    }
}

fn main() {
    let guard = PathBuf::from(std::env::var_os("VANTARE_NATIVE_DATA_ROOT").expect("raíz temporal"));
    let mut input = String::new();
    std::io::stdin()
        .read_to_string(&mut input)
        .expect("órdenes");
    let script: Value = serde_json::from_str(&input).expect("órdenes");
    let root = PathBuf::from(script["root"].as_str().expect("raíz"));
    assert!(
        root.starts_with(&guard),
        "raíz fuera de la carpeta temporal"
    );
    let steps = script["steps"].as_array().expect("pasos");
    let devices = Devices {
        legacy: script["device"].as_str().expect("equipo").into(),
    };
    let opened = Owner::open(
        &root,
        script["keys"].as_str(),
        devices,
        11,
        time(&script["opened"]),
    );
    let results: Vec<Value> = match opened {
        Err(error) => vec![json!({"open_error": format!("{error:?}")})],
        Ok(mut owner) => steps
            .iter()
            .map(|step| {
                let error = run(&mut owner, step)
                    .err()
                    .map(|error| format!("{error:?}"));
                json!({"error": error, "policy": owner.policy()})
            })
            .collect(),
    };
    println!("{}", serde_json::to_string(&results).expect("resultados"));
}
