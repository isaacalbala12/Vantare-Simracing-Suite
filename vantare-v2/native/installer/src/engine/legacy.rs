//! Lo que dejan escrito los programas anteriores a `install.json` (#3049):
//! absorberlo en el documento y volver a escribirlo en su forma exacta, para los
//! lanzadores y Setup Rust publicados. Puro: el disco lo lee `store`.
use super::{
    Generation, State,
    ledger::{Doc, Entry, Id, PRODUCT, Status, Version, data_of, data_owner},
    product,
};
use serde_json::{Value, json};

/// Una generación tal como está en disco.
#[derive(Clone, Debug, Default)]
pub struct Found {
    pub id: Id,
    pub sha: Option<String>,
    pub version: Option<Version>,
    /// Verifica contra su manifiesto; `None`: ocupada, no se sabe.
    pub usable: Option<bool>,
}
/// El `boot-pending.json`.
#[derive(Clone, Debug, Default)]
pub enum Marker {
    #[default]
    None,
    /// Está y no se entiende: solo dice que había un arranque sin confirmar.
    Broken,
    Read {
        version: Version,
        /// Generación anterior que nombra; vacía si no hay.
        previous: String,
        /// Generación y manifiesto que pone a prueba; los antiguos no lo dicen.
        bound: Option<(String, String)>,
    },
}
#[derive(Clone, Debug, Default)]
pub struct View {
    pub channel: Option<String>,
    /// La activa y la anterior de `state.json`, si está y se entiende.
    pub installed: Option<(Found, Option<Found>)>,
    pub marker: Marker,
    /// La versión rechazada de un `update-status.json` que dice `rollback`.
    pub rolled_back: Option<Version>,
    /// La versión de `update-status.json`.
    pub noted: Option<Version>,
    pub retained: Option<(Id, Version)>,
    /// Sin estado ni datos conservados: las copias de datos con manifiesto.
    pub copies: Vec<Found>,
}

/// Incorpora lo que ha escrito un programa anterior. Una generación conocida
/// conserva lo que se sabe de ella: una fallida no revive y una confirmada no
/// vuelve a estar a prueba. `None`: no hay nada instalado ni documento.
pub fn absorb(doc: Option<&Doc>, view: &View) -> Option<Doc> {
    let channel = view
        .channel
        .clone()
        .or_else(|| doc.map(|doc| doc.channel.clone()))?;
    let known = doc.filter(|doc| doc.channel == channel);
    let mut next = known.cloned().unwrap_or_else(|| Doc::empty(&channel));
    next.product = PRODUCT.into();
    match &view.installed {
        Some((active, previous)) => installed(&mut next, view, active, previous.as_ref()),
        None => removed(&mut next, view),
    }
    raise_floor(&mut next, view);
    Some(next)
}

fn installed(doc: &mut Doc, view: &View, active: &Found, previous: Option<&Found>) {
    let previous = previous.filter(|previous| previous.id != active.id);
    // Lo que ya no nombra nadie y nunca se confirmó se descarta sin fallar.
    let named = |id: &Id| *id == active.id || previous.is_some_and(|known| known.id == *id);
    doc.generations.retain(|id, entry| {
        named(id) || matches!(entry.status, Status::Confirmed | Status::Failed)
    });
    doc.fallback = previous.and_then(|previous| reserve(doc, view, active, previous));
    let status = match doc.status(&active.id) {
        Some(status @ (Status::Failed | Status::Confirmed)) => status,
        known if on_trial(view, active, previous, known) => Status::Trial,
        _ => Status::Confirmed,
    };
    note(doc, active, status);
    doc.data = Some(data_of(&active.id));
    // Una fallida no puede ser la activa: quedan sus datos.
    doc.active = (status != Status::Failed).then(|| active.id.clone());
    if status == Status::Trial {
        doc.generations
            .retain(|id, entry| entry.status != Status::Trial || *id == active.id);
        doc.launcher = doc.fallback.clone().or_else(|| doc.active.clone());
    } else {
        doc.generations
            .retain(|_, entry| entry.status != Status::Trial);
        doc.launcher.clone_from(&doc.active);
    }
}

/// La anterior de `state.json`: reserva si verifica y no es la que falló.
fn reserve(doc: &mut Doc, view: &View, active: &Found, previous: &Found) -> Option<Id> {
    let newer = active.version.is_some() && previous.version > active.version;
    // La que estaba a prueba como activa y ahora es la anterior: se deshizo.
    let undone = doc.active.as_ref() == Some(&previous.id) && previous.id != active.id;
    let failed = match doc.status(&previous.id) {
        Some(Status::Failed) => true,
        Some(Status::Confirmed) => false,
        Some(Status::Trial) if undone => true,
        _ => newer || (view.rolled_back.is_some() && view.rolled_back == previous.version),
    };
    if failed {
        note(doc, previous, Status::Failed);
        return None;
    }
    let usable = previous.usable != Some(false);
    if usable || doc.status(&previous.id) == Some(Status::Confirmed) {
        note(doc, previous, Status::Confirmed);
    }
    (usable && doc.status(&previous.id) == Some(Status::Confirmed)).then(|| previous.id.clone())
}

fn on_trial(view: &View, active: &Found, previous: Option<&Found>, known: Option<Status>) -> bool {
    match &view.marker {
        // Confirmar es quitarlo.
        Marker::None => false,
        Marker::Broken => known == Some(Status::Trial) || previous.is_some(),
        // Un marcador que habla de otra no confirma a la que estaba a prueba.
        Marker::Read { .. } if known == Some(Status::Trial) => true,
        Marker::Read {
            version,
            previous: before,
            bound,
        } => {
            before == previous.map_or("", |previous| previous.id.as_str())
                && match bound {
                    Some((id, sha)) => *id == active.id && active.sha.as_ref() == Some(sha),
                    None => active.version == Some(*version),
                }
        }
    }
}

fn note(doc: &mut Doc, found: &Found, status: Status) {
    let entry = doc
        .generations
        .entry(found.id.clone())
        .or_insert_with(|| Entry::new(status, None, None));
    entry.status = status;
    entry.version = found.version.or(entry.version);
    if found.sha.is_some() {
        entry.manifest_sha256.clone_from(&found.sha);
    }
    if status != Status::Trial {
        entry.attempts = 0;
    }
}

/// Sin `state.json`: desinstalada o ilegible. Los datos quedan donde estén.
fn removed(doc: &mut Doc, view: &View) {
    doc.active = None;
    doc.fallback = None;
    doc.launcher = None;
    doc.generations
        .retain(|_, entry| entry.status != Status::Prepared);
    let copy = view.copies.iter().max_by_key(|copy| copy.version);
    if let Some((id, version)) = &view.retained {
        let entry = doc
            .generations
            .entry(id.clone())
            .or_insert_with(|| Entry::new(Status::Confirmed, None, None));
        entry.version = Some(*version);
        doc.data = Some(data_of(id));
    } else if let Some(copy) = copy.filter(|_| doc.data.is_none()) {
        note(doc, copy, Status::Confirmed);
        doc.data = Some(data_of(&copy.id));
    }
}

/// El suelo es la confirmada más alta; sin ninguna conocida, la mayor versión
/// que conste en cualquier otro documento.
fn raise_floor(doc: &mut Doc, view: &View) {
    let confirmed = doc
        .generations
        .values()
        .filter(|entry| entry.status == Status::Confirmed)
        .filter_map(|entry| entry.version)
        .max();
    let retained = view.retained.as_ref().map(|(_, version)| *version);
    doc.floor = doc.floor.max(confirmed).max(retained);
    if doc.floor.is_none() {
        let marked = match &view.marker {
            Marker::Read { version, .. } => Some(*version),
            _ => None,
        };
        doc.floor = marked.max(view.noted);
    }
}

fn reference(doc: &Doc, id: &Id) -> Option<Generation> {
    Some(Generation {
        generation: id.clone(),
        manifest_sha256: doc.generations.get(id)?.manifest_sha256.clone(),
    })
}

/// `state.json`, con la clave `previous` siempre presente.
pub fn state_copy(doc: &Doc) -> Option<State> {
    Some(State {
        schema: 1,
        product: PRODUCT.into(),
        channel: doc.channel.clone(),
        active: reference(doc, doc.active.as_ref()?)?,
        previous: doc.fallback.as_ref().and_then(|id| reference(doc, id)),
    })
}

/// `boot-pending.json`, mientras hay prueba.
pub fn marker_copy(doc: &Doc) -> Option<Value> {
    let id = doc.trial()?;
    let entry = doc.generations.get(id)?;
    Some(json!({
        "schema": 1,
        "previous": doc.fallback.as_deref().unwrap_or(""),
        "version": String::from(entry.version?),
        "stagedGeneration": id,
        "manifestSha256": entry.manifest_sha256.as_deref()?,
    }))
}

/// `retained-data.json`, sin activa. Beta no declara canal.
pub fn retained_copy(doc: &Doc) -> Option<Value> {
    if doc.active.is_some() {
        return None;
    }
    let id = data_owner(doc.data.as_deref()?)?;
    let version = String::from(doc.generations.get(id)?.version?);
    let mut saved = json!({"schema": 1, "generation": id, "version": version});
    if doc.channel != product::UNDECLARED_CHANNEL {
        saved["channel"] = doc.channel.clone().into();
    }
    Some(saved)
}

#[cfg(test)]
#[path = "legacy_tests.rs"]
mod tests;
