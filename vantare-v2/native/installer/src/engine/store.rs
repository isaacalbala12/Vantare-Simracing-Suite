//! `install.json` en disco (#3049): leerlo, incorporar lo que hayan escrito
//! otros programas, escribirlo y asentar el disco como dice.
use super::{
    ReadError,
    installation::{self, patient},
    ledger::{Copies, Doc, Files, Status, data_of},
    legacy::{self, Marker},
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

pub(super) fn optional(path: &Path) -> io::Result<Option<Vec<u8>>> {
    match patient(path, || fs::read(path)) {
        Ok(raw) => Ok(Some(raw)),
        Err(error) if error.kind() == io::ErrorKind::NotFound => Ok(None),
        Err(error) => Err(error),
    }
}
pub(super) fn json(raw: &[u8]) -> Option<Value> {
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

/// Con un documento de una versión más nueva de Vantare no se decide ni se toca
/// nada: quien no lo entiende se niega.
pub(super) fn understood(root: &Path) -> Result<()> {
    if matches!(read(root)?, Stored::Foreign) {
        return Err(newer());
    }
    Ok(())
}
fn newer() -> WriteError {
    WriteError::new(
        3,
        "Esta carpeta la usa una versión más nueva de Vantare. No se ha cambiado nada: usa el Setup más reciente",
    )
}

pub fn write(root: &Path, doc: &Doc) -> Result<()> {
    doc.check()
        .map_err(|rule| WriteError::new(1, format!("install.json: {rule}")))?;
    understood(root)?;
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

/// `state.json` es una copia: si no está o no se entiende y nadie ha
/// desinstalado (quien lo hace deja antes `retained-data.json`), manda el
/// documento y la copia se rehace.
fn copy_lost(root: &Path, doc: &Doc, found: &Files) -> Result<bool> {
    let uninstalled = if found.state_sha256.is_none() {
        found.retained_sha256.is_some()
    } else {
        found.retained_sha256 != doc.copies.now.retained_sha256
    };
    Ok(doc.active.is_some()
        && found.state_sha256 != doc.copies.now.state_sha256
        && !uninstalled
        && readable(installation::read_state(root))?.is_none())
}
/// Lo que hay que arreglar antes de que una orden mire la carpeta. Lo de otro
/// canal no se toca.
pub(super) fn mend(root: &Path, channel: &str) -> Result<()> {
    let Stored::Ours(doc) = read(root)? else {
        return Ok(());
    };
    if doc.channel != channel {
        return Ok(());
    }
    // Una primera instalación cortada: su carpeta nunca llegó a ser nada, y sin
    // retirarla sus datos vacíos parecerían los de alguien.
    let unborn = doc.active.is_none()
        && !root.join("state.json").try_exists()?
        && doc
            .generations
            .values()
            .any(|entry| entry.status == Status::Prepared);
    if copy_lost(root, &doc, &files(root)?)? {
        settle(root, &commit(root, *doc)?, &mut |_| Ok(()))?;
    } else if unborn {
        settle(root, &doc, &mut |_| Ok(()))?;
    }
    Ok(())
}
/// El documento, para quien solo lee y no entiende `state.json`.
pub(super) fn instead_of_state(root: &Path) -> Option<Doc> {
    match read(root) {
        Ok(Stored::Ours(doc)) if doc.active.is_some() => Some(*doc),
        _ => None,
    }
}

/// Un Setup cortado antes de la primera copia, y la versión de siempre usada
/// después: un lanzador publicado no conoce el documento. Lo que decidió ya no
/// vale, porque sus datos se quedaron atrás.
fn overtaken(root: &Path, doc: &Doc, found: &Files) -> Result<bool> {
    let Some(source) = doc
        .trial()
        .and_then(|id| doc.generations.get(id))
        .filter(|entry| entry.attempts == 0 && doc.copies.before.as_ref() == Some(found))
        .and_then(|entry| entry.data_from.as_deref())
    else {
        return Ok(false);
    };
    let decided = fs::metadata(root.join(FILE))?.modified()?;
    // Igual también: el reloj de los archivos avanza a saltos.
    Ok(disk::last_change(&root.join(data_of(source)))?.is_some_and(|used| used >= decided))
}

/// El documento que vale: el guardado si las copias son las suyas; si no, con
/// lo que haya escrito otro programa. `None`: nada instalado. Quien llama tiene `.operation.lock`.
pub fn current(root: &Path) -> Result<Option<Doc>> {
    let old = match read(root)? {
        Stored::Foreign => return Err(newer()),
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
        if !overtaken(root, doc, &found)? {
            return Ok(Some(doc.clone()));
        }
        disk::log(
            root,
            "Un Setup anterior se cortó y se ha seguido usando la versión de antes: vale esa, con sus datos de ahora",
        );
    }
    if let Some(doc) = &old
        && copy_lost(root, doc, &found)?
    {
        return commit(root, doc.clone()).map(Some);
    }
    let view = legacy::disk::view(root)?;
    // Con la anterior ocupada no se puede saber si hay a qué volver.
    let previous_busy = view
        .installed
        .as_ref()
        .and_then(|(_, previous)| previous.as_ref())
        .is_some_and(|previous| previous.usable.is_none());
    if matches!(view.marker, Marker::Broken) && previous_busy {
        return Err(WriteError::new(
            2,
            "La versión anterior está ocupada; no se ha cambiado nada",
        ));
    }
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
    // Sin activa, `state.json` se queda como esté: lo retira quien desinstala.
    let state = legacy::state_copy(doc)
        .map(|state| serde_json::to_vec_pretty(&state))
        .transpose()?
        .map(Some);
    let marker = legacy::marker_copy(doc)
        .map(|marker| pretty(&marker))
        .transpose()?;
    // Solo se escribe si no hay `state.json`; retirarlo es cosa del Setup.
    let retained = match legacy::retained_copy(doc) {
        Some(saved) if !root.join("state.json").try_exists()? => Some(Some(pretty(&saved)?)),
        _ => None,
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

/// Lo que la interfaz y el feed leen de la que no llegó a abrir.
fn announce(root: &Path, doc: &mut Doc, checkpoint: Checkpoint<'_>) -> Result<()> {
    let Some(version) = doc.notice else {
        return Ok(());
    };
    let (state, message) = if let Some(back) = &doc.active {
        let left = doc.generations.iter().find(|(id, entry)| {
            entry.version == doc.notice && doc.status(id) == Some(Status::Failed)
        });
        let left = left.map_or_else(String::new, |(id, _)| {
            format!(
                " Lo que hicieras con la nueva sigue en {}.",
                root.join(data_of(id)).display()
            )
        });
        (
            "rollback",
            format!(
                "La versión {} no llegó a abrir y se ha vuelto a la {}, con tus datos del {}.{left}",
                String::from(version),
                doc.active_version().map(String::from).unwrap_or_default(),
                disk::day_of(&root.join(data_of(back))),
            ),
        )
    } else {
        (
            "repair",
            "La versión nueva no llegó a abrir. Vuelve a instalar Vantare con su Setup: tus datos están a salvo.".into(),
        )
    };
    let version = String::from(version);
    operations::publish_status(root, state, &message, &version, Some(&version))?;
    doc.notice = None;
    checkpoint("notice")
}

/// Deja el disco como dice el documento: retira lo preparado que quedó de un
/// corte, escribe las copias y pone el lanzador. Repetible.
pub fn settle(root: &Path, doc: &Doc, checkpoint: Checkpoint<'_>) -> Result<Doc> {
    let mut next = doc.clone();
    for (id, entry) in &doc.generations {
        if entry.status == Status::Prepared {
            // Si algo la tiene cogida, se reintenta en la orden siguiente.
            match disk::remove_owned_tree(root, &disk::generation(root, id)?) {
                Ok(()) => {
                    next.generations.remove(id);
                }
                Err(error) => disk::log(root, &format!("Preparada sin retirar: {error}")),
            }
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
        // El rechazo se publica antes de quitar el marcador: si no se puede,
        // queda el marcador y la orden siguiente lo repite.
        if index == 1 && next.trial().is_none() {
            announce(root, &mut next, checkpoint)?;
        }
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
    announce(root, &mut next, checkpoint)?;
    // Asentar el lanzador solo avisa: ocupado o dañado no deshace nada.
    if let Err(error) = operations::place_launcher(root, &next) {
        disk::log(root, &format!("No se pudo poner el lanzador: {error}"));
    }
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
        doc.filter(|doc| {
            doc.copies.before.is_some()
                || doc.notice.is_some()
                || doc
                    .generations
                    .values()
                    .any(|entry| entry.status == Status::Prepared)
        })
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
pub(super) fn readable<T>(read: std::result::Result<Option<T>, ReadError>) -> Result<Option<T>> {
    match read {
        Ok(value) => Ok(value),
        Err(error @ ReadError::Io(_)) => Err(error.into()),
        Err(_) => Ok(None),
    }
}
