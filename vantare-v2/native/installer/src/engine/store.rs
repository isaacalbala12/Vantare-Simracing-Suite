//! `install.json` en disco (#3049): leerlo, absorber lo que hayan escrito otros
//! programas, escribirlo y asentar el disco como dice.
use super::{
    Generation, Manifest, ReadError,
    installation::{self, patient},
    ledger::{Doc, Status, Version},
    legacy::{self, Found, Marker, View},
    operations,
    write_fs::{self as disk, Result, WriteError},
};
use serde_json::Value;
use std::{fs, io, path::Path};

pub const FILE: &str = "install.json";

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

/// Pone el documento al día con lo que hay en disco. Uno ajeno no se toca.
/// Quien llama tiene `.operation.lock`.
pub fn sync(root: &Path) -> Result<Option<Doc>> {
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
    let Some(mut next) = legacy::absorb(old.as_ref(), &view(root)?) else {
        return Ok(old);
    };
    let state = optional(&root.join("state.json"))?.map(|raw| digest(&raw));
    if next.copies.state_sha256 != state {
        next.copies.state_before = next.copies.state_sha256.take();
        next.copies.state_sha256 = state;
    }
    if old.as_ref() != Some(&next) {
        if let Some(old) = old.as_ref().filter(|old| old.channel == next.channel) {
            old.check_change(&next)
                .map_err(|rule| WriteError::new(1, format!("install.json: {rule}")))?;
        }
        write(root, &next)?;
    }
    Ok(Some(next))
}
fn digest(raw: &[u8]) -> String {
    use sha2::{Digest, Sha256};
    format!("{:x}", Sha256::digest(raw))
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
        failed: installation::record(root).failed,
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

/// Deja el disco como dice el documento: retira lo preparado que quedó de un
/// corte, escribe las copias y pone el lanzador. Repetible. Todavía no lo llama
/// ninguna orden: hasta que el documento decida, mandan las copias.
pub fn settle(root: &Path, doc: &Doc) -> Result<Doc> {
    let mut next = doc.clone();
    for (id, entry) in &doc.generations {
        if entry.status == Status::Prepared {
            disk::remove_owned_tree(root, &disk::generation(root, id)?)?;
            next.generations.remove(id);
        }
    }
    if next != *doc {
        write(root, &next)?;
    }
    // El marcador antes que el estado: un Rust publicado no ve nunca la nueva
    // sin él.
    match legacy::marker_copy(&next) {
        Some(marker) => disk::publish_json(&root.join("boot-pending.json"), &marker)?,
        None => disk::remove_file(&root.join("boot-pending.json"))?,
    }
    match legacy::state_copy(&next) {
        Some(state) => {
            disk::publish_json(&root.join("state.json"), &state)?;
            disk::remove_file(&root.join("retained-data.json"))?;
        }
        None => {
            if let Some(saved) = legacy::retained_copy(&next) {
                disk::publish_json(&root.join("retained-data.json"), &saved)?;
                // Un `state.json` que no se entiende se deja donde está.
                if readable(installation::read_state(root))?.is_some() {
                    disk::remove_file(&root.join("state.json"))?;
                }
            }
        }
    }
    if let Some(id) = &next.launcher {
        let source = disk::generation(root, id)?.join("bin/vantare.exe");
        if source.is_file() {
            operations::renew_launcher_from(root, &source)?;
        }
    }
    Ok(next)
}
