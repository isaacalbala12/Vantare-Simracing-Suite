//! `install.json` en disco (#3049): leerlo, incorporar lo que hayan escrito
//! otros programas, escribirlo y asentar el disco como dice.
use super::{
    Generation, Manifest, ReadError,
    installation::{self, patient},
    ledger::{Copies, Doc, Files, Status, Version},
    legacy::{self, Found, Marker, View},
    operations,
    write_fs::{self as disk, Result, WriteError},
};
use serde_json::Value;
use sha2::{Digest, Sha256};
use std::{fs, io, path::Path};

pub const FILE: &str = "install.json";
/// El estado, el marcador y los datos conservados, en el orden de `Files`.
const COPIES: [&str; 3] = ["state.json", "boot-pending.json", "retained-data.json"];

/// Asentar avisa tras cada escritura; las pruebas cortan ahí.
pub type Checkpoint<'a> = &'a mut dyn FnMut(&str) -> Result<()>;

#[derive(Debug)]
pub enum Stored {
    Missing,
    Ours(Box<Doc>),
    /// De un programa más nuevo: no se pisa.
    Foreign,
    /// Ilegible o contra las reglas: se reconstruye, guardando lo que había.
    Broken(Vec<u8>),
}

fn optional(path: &Path) -> io::Result<Option<Vec<u8>>> {
    match patient(path, || fs::read(path)) {
        Ok(raw) => Ok(Some(raw)),
        Err(error) if error.kind() == io::ErrorKind::NotFound => Ok(None),
        Err(error) => Err(error),
    }
}
fn json(raw: &[u8]) -> Option<Value> {
    serde_json::from_slice(raw.strip_prefix(b"\xef\xbb\xbf").unwrap_or(raw)).ok()
}
fn digest(raw: &[u8]) -> String {
    format!("{:x}", Sha256::digest(raw))
}

pub fn read(root: &Path) -> Result<Stored> {
    let Some(raw) = optional(&root.join(FILE))? else {
        return Ok(Stored::Missing);
    };
    let Some(value) = json(&raw).filter(|value| value["schema"].is_u64()) else {
        return Ok(Stored::Broken(raw));
    };
    if value["schema"] != 1 {
        return Ok(Stored::Foreign);
    }
    // Con `schema` 1 y una forma que no se conoce, la escribió alguien más nuevo.
    let Ok(doc) = serde_json::from_value::<Doc>(value) else {
        return Ok(Stored::Foreign);
    };
    Ok(match doc.check() {
        Ok(()) => Stored::Ours(Box::new(doc)),
        Err(_) => Stored::Broken(raw),
    })
}

pub fn write(root: &Path, doc: &Doc) -> Result<()> {
    doc.check()
        .map_err(|rule| WriteError::new(1, format!("install.json: {rule}")))?;
    disk::publish_json(&root.join(FILE), doc)
}

fn files(root: &Path) -> Result<Files> {
    let hash = |name| -> Result<Option<String>> {
        Ok(optional(&root.join(name))?.map(|raw| digest(&raw)))
    };
    let [state, marker, retained] = COPIES;
    Ok(Files {
        state_sha256: hash(state)?,
        marker_sha256: hash(marker)?,
        retained_sha256: hash(retained)?,
    })
}
fn each(files: &Files) -> [&Option<String>; 3] {
    [
        &files.state_sha256,
        &files.marker_sha256,
        &files.retained_sha256,
    ]
}
/// Las copias en disco son las que dejó (o estaba dejando) el motor.
fn ours(root: &Path, doc: &Doc, disk: &Files) -> bool {
    let before = doc.copies.before.as_ref().map(each);
    let known = each(disk)
        .into_iter()
        .zip(each(&doc.copies.now))
        .enumerate()
        .all(|(index, (found, now))| {
            found == now || before.is_some_and(|before| before[index] == found)
        });
    // A medias, un lanzador publicado puede haber retirado la generación que
    // aún no nombraba `state.json`: entonces manda el disco.
    let lost = before.is_some()
        && doc
            .active
            .as_ref()
            .is_some_and(|id| !root.join("generations").join(id).is_dir());
    known && !lost
}

/// El documento que vale: el guardado si las copias son las suyas; si no, con
/// lo que haya escrito otro programa. `None`: nada instalado, o un documento
/// de un programa más nuevo. Quien llama tiene `.operation.lock`.
pub fn current(root: &Path) -> Result<Option<Doc>> {
    let old = match read(root)? {
        Stored::Foreign => return Ok(None),
        Stored::Broken(raw) => {
            disk::publish(&root.join("install.invalid.json"), &raw)?;
            disk::log(
                root,
                "install.json no se entiende; copia en install.invalid.json",
            );
            None
        }
        Stored::Missing => None,
        Stored::Ours(doc) => Some(*doc),
    };
    let found = files(root)?;
    if let Some(doc) = old.as_ref().filter(|doc| ours(root, doc, &found)) {
        return Ok(Some(doc.clone()));
    }
    let view = view(root)?;
    // Un marcador que no se entiende se vuelve a escribir: queda su copia.
    if matches!(view.marker, Marker::Broken)
        && let Some(raw) = optional(&root.join("boot-pending.json"))?
    {
        disk::publish(&root.join("boot-pending.invalid.json"), &raw)?;
        disk::log(
            root,
            "boot-pending.json no se entiende; copia en boot-pending.invalid.json",
        );
    }
    let Some(mut next) = legacy::absorb(old.as_ref(), &view) else {
        return Ok(old);
    };
    next.copies = Copies {
        now: found,
        before: None,
    };
    if old.as_ref() != Some(&next) {
        if let Some(old) = old.as_ref().filter(|old| old.channel == next.channel) {
            old.check_change(&next)
                .map_err(|rule| WriteError::new(1, format!("install.json: {rule}")))?;
        }
        write(root, &next)?;
    }
    Ok(Some(next))
}

/// Lo que cada copia tiene que ser: `None`, se deja como está; `Some(None)`,
/// no está.
type Rendered = [Option<Option<Vec<u8>>>; 3];
fn render(root: &Path, doc: &Doc) -> Result<Rendered> {
    let pretty = |value: &Value| serde_json::to_vec_pretty(value);
    let state = match legacy::state_copy(doc) {
        Some(state) => Some(Some(serde_json::to_vec_pretty(&state)?)),
        // Un `state.json` que no se entiende se deja donde está.
        None => readable(installation::read_state(root))?.map(|_| None),
    };
    let marker = legacy::marker_copy(doc)
        .map(|marker| pretty(&marker))
        .transpose()?;
    let retained = match legacy::retained_copy(doc) {
        Some(saved) => Some(Some(pretty(&saved)?)),
        None => doc.active.is_some().then_some(None),
    };
    Ok([state, Some(marker), retained])
}

/// Escribe la decisión: el punto en el que ha pasado todo. Las copias y el
/// lanzador los pone `settle`.
pub fn commit(root: &Path, mut next: Doc) -> Result<Doc> {
    let found = files(root)?;
    let rendered = render(root, &next)?;
    let mut wanted = found.clone();
    for (slot, content) in [
        &mut wanted.state_sha256,
        &mut wanted.marker_sha256,
        &mut wanted.retained_sha256,
    ]
    .into_iter()
    .zip(&rendered)
    {
        if let Some(content) = content {
            *slot = content.as_deref().map(digest);
        }
    }
    next.copies = Copies {
        before: (wanted != found).then_some(found),
        now: wanted,
    };
    write(root, &next)?;
    Ok(next)
}

/// Deja el disco como dice el documento: retira lo preparado que quedó de un
/// corte, escribe las copias y pone el lanzador. Repetible.
pub fn settle(root: &Path, doc: &Doc, checkpoint: Checkpoint<'_>) -> Result<Doc> {
    let mut next = doc.clone();
    for (id, entry) in &doc.generations {
        if entry.status == Status::Prepared {
            disk::remove_owned_tree(root, &disk::generation(root, id)?)?;
            next.generations.remove(id);
        }
    }
    let rendered = render(root, &next)?;
    // El marcador que aparece va antes que el estado, y el que desaparece
    // después: un lanzador publicado no ve nunca la nueva sin él.
    let order = if next.trial().is_some() {
        [1, 0, 2]
    } else {
        [0, 1, 2]
    };
    for index in order {
        let path = root.join(COPIES[index]);
        match &rendered[index] {
            Some(Some(content)) if optional(&path)?.as_ref() != Some(content) => {
                disk::publish(&path, content)?;
            }
            Some(None) => disk::remove_file(&path)?,
            _ => continue,
        }
        checkpoint(COPIES[index])?;
    }
    operations::place_launcher(root, &next)?;
    checkpoint("launcher")?;
    next.copies.before = None;
    if next != *doc {
        write(root, &next)?;
    }
    Ok(next)
}

/// Para las órdenes que aún deciden por las copias: incorpora lo que hayan
/// escrito y termina un Asentar a medias. Un fallo aquí no las detiene.
pub(super) fn follow(root: &Path) {
    let followed = current(root).and_then(|doc| {
        doc.filter(|doc| doc.copies.before.is_some())
            .map(|doc| settle(root, &doc, &mut |_| Ok(())))
            .transpose()
    });
    if let Err(error) = followed {
        disk::log(
            root,
            &format!("No se pudo actualizar install.json: {error}"),
        );
    }
}
/// `follow` antes de una orden: sin documento no hay historia que guardar.
pub(super) fn follow_known(root: &Path) {
    if root.join(FILE).is_file() {
        follow(root);
    }
}

/// Ocupado o sin permiso no dice nada: es un error, no una ausencia.
fn readable<T>(read: std::result::Result<Option<T>, ReadError>) -> Result<Option<T>> {
    match read {
        Ok(value) => Ok(value),
        Err(error @ ReadError::Io(_)) => Err(error.into()),
        Err(_) => Ok(None),
    }
}

/// Lo que hay escrito en la carpeta por programas anteriores al documento.
pub fn view(root: &Path) -> Result<View> {
    let state = readable(installation::read_state(root))?.map(|document| document.state);
    let retained = readable(installation::read_retained(root))?;
    let status = optional(&root.join("update-status.json"))?.and_then(|raw| json(&raw));
    let version = |value: Option<&Value>| {
        value
            .and_then(Value::as_str)
            .and_then(|text| Version::try_from(text.to_owned()).ok())
    };
    let mut view = View {
        rolled_back: version(
            status
                .as_ref()
                .filter(|status| status["state"] == "rollback")
                .map(|status| &status["rejectedVersion"]),
        ),
        noted: version(status.as_ref().map(|status| &status["version"])),
        retained: retained
            .as_ref()
            .map(|saved| (saved.generation.clone(), Version(saved.version_parts))),
        ..View::default()
    };
    if let Some(state) = state {
        view.marker = marker(root, &state.active)?;
        view.installed = Some((
            found(root, &state.active, &state.channel),
            state
                .previous
                .as_ref()
                .map(|previous| found(root, previous, &state.channel)),
        ));
        view.channel = Some(state.channel);
    } else {
        view.channel = retained.map(|saved| saved.channel().to_owned());
        copies(root, &mut view)?;
    }
    Ok(view)
}
fn found(root: &Path, reference: &Generation, channel: &str) -> Found {
    let (version, usable) = match Manifest::bound(root, reference, channel) {
        Ok(manifest) => (Some(Version(manifest.version_parts)), Some(true)),
        Err(error) => (
            installation::recorded_version(root, reference)
                .and_then(|version| Version::try_from(version).ok()),
            (!error.is_busy()).then_some(false),
        ),
    };
    Found {
        id: reference.generation.clone(),
        sha: reference.manifest_sha256.clone(),
        version,
        usable,
    }
}
/// El marcador que vale: un `boot-next.json` que nombra la activa es el suyo.
fn marker(root: &Path, active: &Generation) -> Result<Marker> {
    let next = optional(&root.join(operations::NEXT_MARKER))?
        .and_then(|raw| operations::parse_marker(&raw))
        .filter(|marker| operations::names(marker, active));
    let marker = match next {
        Some(marker) => marker,
        None => match optional(&root.join("boot-pending.json"))? {
            None => return Ok(Marker::None),
            Some(raw) => match operations::parse_marker(&raw) {
                Some(marker) => marker,
                None => return Ok(Marker::Broken),
            },
        },
    };
    let text = |name: &str| marker[name].as_str().unwrap_or("").to_owned();
    Ok(
        Version::try_from(text("version")).map_or(Marker::Broken, |version| Marker::Read {
            version,
            previous: text("previous"),
            bound: operations::bound(&marker)
                .then(|| (text("stagedGeneration"), text("manifestSha256"))),
        }),
    )
}
fn copies(root: &Path, view: &mut View) -> Result<()> {
    for (id, directory) in operations::generations(root)? {
        let manifest = Manifest::read(&directory.join("manifest.json"));
        let Ok(manifest) = manifest else { continue };
        if !super::validation::hex(&id, 32)
            || !directory.join("data").is_dir()
            || view.channel.get_or_insert_with(|| manifest.channel.clone()) != &manifest.channel
        {
            continue;
        }
        view.copies.push(Found {
            id,
            sha: Some(manifest.sha256().to_owned()),
            version: Some(Version(manifest.version_parts)),
            usable: Some(true),
        });
    }
    Ok(())
}
