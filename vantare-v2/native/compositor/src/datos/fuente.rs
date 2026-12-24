//! De dónde salen las fotos: la tubería del núcleo o la escena de demostración.
use std::time::Duration;

use serde_json::Value;
use vantare_domain::Snapshot;
use vantare_ipc::source::Watch;
use vantare_ipc::{Demand, Photo, Signal, Subscriber};

/// Escena incluida en el ejecutable para `--demo`.
pub const DEMO: &str = include_str!("../../../ui/fixtures/relative-vantare.scene.json");

/// Fotos de una escena ya leída. Réplica del lector de `native/ui`:
/// `label`, `frameMs` (50..=60000), `frames` no vacío, `watchFor` y cada foto
/// por `snapshot_from_saved_json` (migra v7..v11, valida el DTO).
///
/// # Errors
/// JSON mal formado, campos de escena ausentes/fuera de rango, escena vacía o
/// foto inválida.
pub fn fotos_de_escena(texto: &str) -> Result<Vec<Snapshot>, String> {
    let documento: Value =
        serde_json::from_str(texto).map_err(|e| format!("escena: JSON inválido: {e}"))?;
    let objeto = documento
        .as_object()
        .ok_or("se esperaba un objeto de escena")?;
    if objeto.get("label").and_then(Value::as_str).is_none() {
        return Err("falta label".into());
    }
    if objeto.get("watchFor").and_then(Value::as_str).is_none() {
        return Err("falta watchFor".into());
    }
    let frame_ms = objeto
        .get("frameMs")
        .and_then(Value::as_u64)
        .ok_or("falta frameMs")?;
    if !(50..=60_000).contains(&frame_ms) {
        return Err("frameMs fuera de 50..=60000".into());
    }
    let frames = objeto
        .get("frames")
        .and_then(Value::as_array)
        .ok_or("falta frames")?;
    if frames.is_empty() {
        return Err("la escena no contiene fotos".into());
    }
    frames
        .iter()
        .enumerate()
        .map(|(indice, frame)| {
            let foto = frame.get("snapshot").ok_or("frame sin snapshot")?;
            vantare_ipc::snapshot_from_saved_json(&foto.to_string())
                .map_err(|e| format!("escena: foto {indice}: {e}"))
        })
        .collect()
}

/// Cliente del pipe del núcleo, bloqueante: [`Canal::siguiente`] espera la
/// próxima foto. El hilo lector y su cierre son los de `Subscriber`, que al
/// caer detiene la E/S y se une (`native/ipc/src/subscriber.rs:189`).
pub struct Canal {
    suscriptor: Subscriber,
    pedido: Demand,
    vigia: Watch,
}

impl Canal {
    /// Abre el pipe con la demanda del relativo. `None` usa el nombre por
    /// defecto del núcleo (`vantare-core-<usuario>`).
    ///
    /// # Errors
    /// El sistema no puede resolver el nombre del pipe o crear el suscriptor.
    pub fn abrir(nombre: Option<&str>) -> Result<Self, String> {
        let nombre = match nombre {
            Some(nombre) => nombre.to_owned(),
            None => vantare_ipc::default_pipe_name().map_err(|e| e.to_string())?,
        };
        let demanda = demanda_relativo();
        let suscriptor = Subscriber::connect_requested(&nombre, demanda.clone(), |_| true)
            .map_err(|e| e.to_string())?;
        Ok(Self {
            vigia: Watch::new(&suscriptor),
            pedido: demanda,
            suscriptor,
        })
    }

    /// Cambia lo que se pide al núcleo (las señales de la disposición).
    pub fn pedir(&mut self, demanda: Demand) -> Result<(), String> {
        self.suscriptor
            .set_demand(demanda.clone())
            .map_err(|e| e.to_string())?;
        self.vigia = Watch::new(&self.suscriptor);
        self.pedido = demanda;
        Ok(())
    }

    /// Espera hasta `espera` la siguiente foto; `None` si no llega ninguna. Si el
    /// núcleo calla demasiado, la última, caducada o sin fuente. Hay que llamarla
    /// seguido: el silencio se cuenta aquí.
    pub fn siguiente(&mut self, espera: Duration) -> Option<Photo> {
        let llega = self.suscriptor.next_photo(espera);
        self.vigia.look(&self.suscriptor, llega, &self.pedido)
    }

    /// Diagnóstico del host de overlays: el par habla otra versión
    /// (`native/ui/src/connection.rs`).
    #[must_use]
    pub fn incompatible(&self) -> bool {
        self.suscriptor.connection().incompatible()
    }
}

/// Señales que necesita el relativo `standard` (como `Settings::demand`).
fn demanda_relativo() -> Demand {
    let mut demanda = Demand::default();
    for senal in [
        Signal::Cars,
        Signal::Relative,
        Signal::Positions,
        Signal::PitStatus,
        Signal::SessionInfo,
        Signal::TrackName,
        Signal::Flags,
        Signal::LapTimes,
    ] {
        demanda.request(senal, 33);
    }
    demanda.request(Signal::SessionClock, 250);
    demanda.request(Signal::Weather, 500);
    demanda
}
