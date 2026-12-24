//! El estado de la instalación en un solo documento (#3049): tipos, las cinco
//! reglas y `step`, que decide. Sin disco y sin Windows.
use super::validation;
use serde::{Deserialize, Serialize};
use serde_json::{Map, Value};
use std::collections::BTreeMap;

/// Identificador de una generación: 32 cifras hexadecimales.
pub type Id = String;
/// Arranques sin abrir con los que una versión a prueba se da por fallida.
pub const ATTEMPTS: u32 = 3;
/// Versiones fallidas que se recuerdan; las más antiguas se olvidan.
const REMEMBERED: usize = 20;
pub const PRODUCT: &str = "vantare-native";

#[derive(Clone, Copy, Debug, PartialEq, Eq, PartialOrd, Ord, Serialize, Deserialize)]
#[serde(try_from = "String", into = "String")]
pub struct Version(pub [u16; 3]);
impl TryFrom<String> for Version {
    type Error = String;
    fn try_from(value: String) -> Result<Self, String> {
        validation::version(&value).map(Self)
    }
}
impl From<Version> for String {
    fn from(Version([major, minor, patch]): Version) -> Self {
        format!("{major}.{minor}.{patch}")
    }
}

#[derive(Clone, Copy, Debug, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum Status {
    Prepared,
    Trial,
    Confirmed,
    Failed,
}

#[derive(Clone, Debug, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct Entry {
    pub version: Option<Version>,
    pub manifest_sha256: Option<String>,
    pub status: Status,
    pub attempts: u32,
    pub data_from: Option<Id>,
    /// Campos de un programa más nuevo: se conservan al reescribir.
    #[serde(flatten)]
    pub extra: Map<String, Value>,
}
impl Entry {
    pub fn new(status: Status, version: Option<Version>, sha: Option<String>) -> Self {
        Self {
            version,
            manifest_sha256: sha,
            status,
            attempts: 0,
            data_from: None,
            extra: Map::new(),
        }
    }
}

/// Huellas de las tres copias; `None`: el archivo no está.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct Files {
    pub state_sha256: Option<String>,
    pub marker_sha256: Option<String>,
    pub retained_sha256: Option<String>,
}

/// Las copias que el motor dejó o está dejando. `before` solo existe mientras
/// se escriben: un archivo que no es ninguna de las dos lo escribió otro.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
pub struct Copies {
    #[serde(flatten)]
    pub now: Files,
    pub before: Option<Files>,
}

#[derive(Clone, Debug, PartialEq, Serialize, Deserialize)]
pub struct Doc {
    pub schema: u32,
    pub product: String,
    pub channel: String,
    pub floor: Option<Version>,
    pub active: Option<Id>,
    pub fallback: Option<Id>,
    pub launcher: Option<Id>,
    /// Dónde están los datos vivos, relativo a la raíz.
    pub data: Option<String>,
    pub generations: BTreeMap<Id, Entry>,
    /// Versión que no arrancó y aún no se ha avisado a la interfaz y al feed.
    #[serde(default)]
    pub notice: Option<Version>,
    pub copies: Copies,
    #[serde(flatten)]
    pub extra: Map<String, Value>,
}

pub fn data_of(id: &str) -> String {
    format!("generations/{id}/data")
}
/// La generación dueña de una ruta de datos.
pub fn data_owner(data: &str) -> Option<&str> {
    data.strip_prefix("generations/")?
        .strip_suffix("/data")
        .filter(|id| validation::hex(id, 32))
}

impl Doc {
    pub fn empty(channel: &str) -> Self {
        Self {
            schema: 1,
            product: PRODUCT.into(),
            channel: channel.into(),
            floor: None,
            active: None,
            fallback: None,
            launcher: None,
            data: None,
            generations: BTreeMap::new(),
            notice: None,
            copies: Copies::default(),
            extra: Map::new(),
        }
    }
    pub fn status(&self, id: &str) -> Option<Status> {
        Some(self.generations.get(id)?.status)
    }
    /// La activa, si está a prueba.
    pub fn trial(&self) -> Option<&Id> {
        self.active
            .as_ref()
            .filter(|id| self.status(id) == Some(Status::Trial))
    }
    pub fn active_version(&self) -> Option<Version> {
        self.generations.get(self.active.as_ref()?)?.version
    }
    /// Las reglas 1, 2, 3 y 5; la 4 habla de un cambio: `check_change`.
    pub fn check(&self) -> Result<(), &'static str> {
        let require = |holds: bool, rule| if holds { Ok(()) } else { Err(rule) };
        require(
            self.schema == 1 && self.product == PRODUCT && validation::channel(&self.channel),
            "documento de otro producto o formato",
        )?;
        require(
            self.generations.keys().all(|id| validation::hex(id, 32))
                && self
                    .data
                    .as_deref()
                    .is_none_or(|data| data_owner(data).is_some()),
            "identificador inválido",
        )?;
        require(
            [&self.active, &self.fallback, &self.launcher]
                .into_iter()
                .flatten()
                .all(|id| self.generations.contains_key(id)),
            "regla 1: nombra una generación que no está",
        )?;
        require(
            self.active.as_ref().is_none_or(|id| {
                matches!(self.status(id), Some(Status::Trial | Status::Confirmed))
            }),
            "regla 2: la activa no está a prueba ni confirmada",
        )?;
        require(
            self.fallback.as_ref().is_none_or(|id| {
                self.status(id) == Some(Status::Confirmed) && self.active.as_ref() != Some(id)
            }),
            "regla 2: la reserva no vale",
        )?;
        for wanted in [Status::Trial, Status::Prepared] {
            require(
                self.generations
                    .values()
                    .filter(|entry| entry.status == wanted)
                    .count()
                    <= 1,
                "regla 3: hay más de una a prueba o preparada",
            )?;
        }
        require(
            self.generations
                .values()
                .filter(|entry| entry.status == Status::Confirmed)
                .all(|entry| entry.version <= self.floor),
            "regla 5: hay una confirmada por encima del suelo",
        )
    }
    /// Regla 4: una fallida no cambia nunca, solo se olvida. Y el suelo no baja.
    pub fn check_change(&self, next: &Self) -> Result<(), &'static str> {
        let failed_stays = self
            .generations
            .iter()
            .filter(|(_, entry)| entry.status == Status::Failed)
            .all(|(id, _)| next.status(id).is_none_or(|now| now == Status::Failed));
        if !failed_stays {
            return Err("regla 4: una fallida ha cambiado");
        }
        if next.floor < self.floor {
            return Err("el suelo ha bajado");
        }
        Ok(())
    }
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Source {
    Setup,
    Feed,
}

#[derive(Clone, Debug)]
pub enum Event {
    /// Arrancar. `ready`: el testigo de la activa está publicado.
    Boot {
        session_alive: bool,
        ready: bool,
        reserve_usable: bool,
    },
    Started {
        id: Id,
    },
    Opened {
        id: Id,
    },
    /// El usuario cerró la prueba con el Hub ya abierto: ese arranque no cuenta.
    Closed {
        id: Id,
    },
    /// La confirmada no abre y la persona elige la anterior.
    Back {
        reserve_usable: bool,
    },
    Prepare {
        id: Id,
        version: Version,
        sha: String,
        channel: String,
        from: Source,
    },
    Activate {
        id: Id,
        active_usable: bool,
    },
    Uninstall,
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Refusal {
    NotInstalled,
    OtherChannel,
    Known,
    /// Setup menor que la instalada o que el suelo: código 3.
    Older,
    NotNewer,
    FailedVersion,
    PendingTrial,
    NotPrepared,
}

/// El documento que queda tras el suceso. Puro: un rechazo no cambia nada, y un
/// suceso que no nombra a la activa se ignora.
pub fn step(doc: Option<&Doc>, event: &Event) -> Result<Doc, Refusal> {
    if let Event::Prepare {
        id,
        version,
        sha,
        channel,
        from,
    } = event
    {
        let entry = Entry::new(Status::Prepared, Some(*version), Some(sha.clone()));
        return prepare(doc, id, entry, channel, *from);
    }
    let mut next = doc.ok_or(Refusal::NotInstalled)?.clone();
    match event {
        Event::Boot {
            session_alive,
            ready,
            reserve_usable,
        } => boot(&mut next, *session_alive, *ready, *reserve_usable),
        Event::Started { id } => {
            if next.trial() == Some(id)
                && let Some(entry) = next.generations.get_mut(id)
            {
                entry.attempts = entry.attempts.saturating_add(1);
            }
        }
        Event::Opened { id } => confirm(&mut next, id),
        Event::Closed { id } => {
            if next.trial() == Some(id)
                && let Some(entry) = next.generations.get_mut(id)
            {
                entry.attempts = entry.attempts.saturating_sub(1);
            }
        }
        // Cambian de sitio: la que se deja sigue siendo una salida.
        Event::Back { reserve_usable } => {
            if *reserve_usable
                && next.trial().is_none()
                && let Some(left) = next.active.take()
            {
                next.active = next.fallback.replace(left);
                next.launcher.clone_from(&next.active);
                next.data = next.active.as_deref().map(data_of);
            }
        }
        Event::Activate { id, active_usable } => activate(&mut next, id, *active_usable)?,
        Event::Uninstall => uninstall(&mut next),
        Event::Prepare { .. } => unreachable!("handled above"),
    }
    Ok(next)
}

fn prepare(
    doc: Option<&Doc>,
    id: &Id,
    entry: Entry,
    channel: &str,
    from: Source,
) -> Result<Doc, Refusal> {
    let mut next = match (doc, from) {
        (Some(doc), _) => doc.clone(),
        (None, Source::Setup) => Doc::empty(channel),
        (None, Source::Feed) => return Err(Refusal::NotInstalled),
    };
    if next.channel != channel {
        return Err(Refusal::OtherChannel);
    }
    if next.generations.contains_key(id) {
        return Err(Refusal::Known);
    }
    let installed = next.active_version();
    match from {
        Source::Setup => {
            if entry.version < next.floor.max(installed) {
                return Err(Refusal::Older);
            }
        }
        Source::Feed => {
            if next.active.is_none() {
                return Err(Refusal::NotInstalled);
            }
            if next.trial().is_some() {
                return Err(Refusal::PendingTrial);
            }
            // Sin saber la instalada no hay «mayor que»: no se cambia nada.
            if installed.is_none() || entry.version <= installed || entry.version < next.floor {
                return Err(Refusal::NotNewer);
            }
            let failed =
                |known: &Entry| known.status == Status::Failed && known.version == entry.version;
            if next.generations.values().any(failed) {
                return Err(Refusal::FailedVersion);
            }
        }
    }
    // Una preparada que quedó de un corte no arrancó nunca.
    next.generations
        .retain(|_, known| known.status != Status::Prepared);
    next.generations.insert(id.clone(), entry);
    Ok(next)
}

fn boot(doc: &mut Doc, session_alive: bool, ready: bool, reserve_usable: bool) {
    let Some(id) = doc.trial().cloned() else {
        return;
    };
    // El testigo de la activa prueba que abrió, siga viva o no la sesión.
    if ready {
        return confirm(doc, &id);
    }
    if session_alive {
        return;
    }
    let Some(entry) = doc.generations.get_mut(&id) else {
        return;
    };
    if entry.attempts < ATTEMPTS {
        return;
    }
    entry.status = Status::Failed;
    doc.notice = entry.version;
    let back = doc.fallback.take().filter(|_| reserve_usable);
    if let Some(back) = &back {
        doc.data = Some(data_of(back));
        if doc.launcher.as_ref() == Some(&id) {
            doc.launcher = Some(back.clone());
        }
    }
    doc.active = back;
    let owner = doc.data.as_deref().and_then(data_owner);
    let mut failed: Vec<_> = doc
        .generations
        .iter()
        .filter(|(id, entry)| entry.status == Status::Failed && owner != Some(id.as_str()))
        .map(|(id, entry)| (entry.version, id.clone()))
        .collect();
    failed.sort();
    for (_, id) in failed.iter().rev().skip(REMEMBERED) {
        doc.generations.remove(id);
    }
}

fn confirm(doc: &mut Doc, id: &Id) {
    if doc.trial() != Some(id) {
        return;
    }
    let Some(entry) = doc.generations.get_mut(id) else {
        return;
    };
    entry.status = Status::Confirmed;
    entry.attempts = 0;
    doc.floor = doc.floor.max(entry.version);
    doc.launcher = Some(id.clone());
}

fn activate(doc: &mut Doc, id: &Id, active_usable: bool) -> Result<(), Refusal> {
    if doc.status(id) != Some(Status::Prepared) {
        return Err(Refusal::NotPrepared);
    }
    match doc.active.take() {
        Some(confirmed) if doc.status(&confirmed) == Some(Status::Confirmed) => {
            if active_usable {
                doc.fallback = Some(confirmed);
            }
        }
        Some(_) => {}
        None => doc.fallback = None,
    }
    // La que estaba a prueba se descarta sin darla por fallida.
    doc.generations
        .retain(|_, entry| entry.status != Status::Trial);
    let from = doc.data.as_deref().and_then(data_owner).map(str::to_owned);
    if let Some(entry) = doc.generations.get_mut(id) {
        entry.status = Status::Trial;
        entry.attempts = 0;
        entry.data_from = from;
    }
    doc.data = Some(data_of(id));
    doc.active = Some(id.clone());
    let confirmed = doc
        .launcher
        .as_ref()
        .is_some_and(|launcher| doc.status(launcher) == Some(Status::Confirmed));
    if !confirmed {
        doc.launcher = Some(id.clone());
    }
    Ok(())
}

/// Las entradas quedan: la de la dueña de los datos dice su versión.
fn uninstall(doc: &mut Doc) {
    doc.generations
        .retain(|_, entry| entry.status != Status::Prepared);
    doc.active = None;
    doc.fallback = None;
    doc.launcher = None;
}

#[cfg(test)]
#[path = "ledger_tests.rs"]
mod tests;
