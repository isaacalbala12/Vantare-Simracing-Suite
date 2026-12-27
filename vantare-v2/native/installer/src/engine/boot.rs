//! Las órdenes del lanzador (#3049): `boot` (qué arranco), `started` (he lanzado
//! la sesión), `opened` (ha publicado su testigo) y `closed` (la cerró el usuario
//! sin llegar a publicarlo). Deciden con `step` sobre `install.json`; un error no
//! cambia nada.
use super::{
    Generation, Manifest,
    installation::patient,
    ledger::{ATTEMPTS, Doc, Event, Id, data_of, step},
    operations, store,
    write_fs::{self as disk, Result, WriteError, ensure},
};
use std::{
    fs, io,
    path::{Path, PathBuf},
    time::Duration,
};

#[derive(Debug, PartialEq, Eq)]
pub enum Boot {
    /// Arrancar la sesión de `generation`; `trial`: aún hay que confirmarla.
    Start { generation: Id, trial: bool },
    /// Ya hay una sesión: pedirle el Hub.
    Open,
    /// No hay a qué arrancar: el Setup.
    Repair(String),
}

struct Operation {
    root: PathBuf,
    _lock: fs::File,
}
fn operation(root: &Path) -> Result<Operation> {
    let root = disk::open_root(root, false)?;
    let lock = disk::lock(&root, ".operation.lock")?;
    Ok(Operation { root, _lock: lock })
}
impl Operation {
    fn document(&self) -> Result<Doc> {
        store::current(&self.root)?.ok_or_else(|| {
            WriteError::new(
                1,
                "No hay un estado de instalación que este programa entienda",
            )
        })
    }
    /// Escribe la decisión, si la hay, y asienta.
    fn decide(&self, doc: &Doc, event: &Event) -> Result<Doc> {
        let next = step(Some(doc), event)
            .map_err(|why| WriteError::new(1, format!("Orden no aplicable: {why:?}")))?;
        let next = if next == *doc {
            next
        } else {
            doc.check_change(&next)
                .map_err(|rule| WriteError::new(1, format!("install.json: {rule}")))?;
            store::commit(&self.root, next)?
        };
        store::settle(&self.root, &next, &mut |_| Ok(()))
    }
    fn session_alive(&self) -> Result<bool> {
        match disk::try_lock(&self.root, "beta-session.lock") {
            Ok(_) => Ok(false),
            Err(error) if error.raw_os_error() == Some(32) => Ok(true),
            Err(error) => Err(error.into()),
        }
    }
    /// El testigo empieza por media generación, la que lo publica; el resto es
    /// del arranque.
    fn ready(&self, id: &str) -> Result<bool> {
        let path = self.root.join("session-ready");
        match patient(&path, || fs::read(&path)) {
            Ok(token) => Ok(id
                .get(..16)
                .is_some_and(|half| token.starts_with(half.as_bytes()))),
            Err(error) if error.kind() == io::ErrorKind::NotFound => Ok(false),
            Err(error) => Err(error.into()),
        }
    }
    fn manifest(&self, doc: &Doc, id: &str) -> std::result::Result<Manifest, super::ReadError> {
        let reference = Generation {
            generation: id.to_owned(),
            manifest_sha256: doc
                .generations
                .get(id)
                .and_then(|entry| entry.manifest_sha256.clone()),
        };
        Manifest::bound(&self.root, &reference, &doc.channel)
    }
    /// Ocupado no decide nada y queda anotado.
    fn busy(&self, what: &str, error: &super::ReadError) -> WriteError {
        let message = format!("{what} está ocupada; no se ha cambiado nada: {error}");
        disk::log(&self.root, &message);
        WriteError::new(2, message)
    }
    /// Solo se mira cuando hace falta: verifica todos sus archivos. Ocupada no
    /// es dañada: la orden sale sin decidir.
    fn reserve_usable(&self, doc: &Doc) -> Result<bool> {
        let Some(id) = &doc.fallback else {
            return Ok(false);
        };
        let verified = self.manifest(doc, id).and_then(|manifest| {
            manifest.installed(&self.root.join("generations").join(id), true)?;
            Ok(manifest)
        });
        match verified {
            Ok(manifest) => Ok(manifest.engine() == 2),
            Err(error) if error.is_busy() => Err(self.busy("La versión anterior", &error)),
            Err(error) => {
                disk::log(
                    &self.root,
                    &format!("Vuelta atrás: la versión anterior no vale; motivo: {error}"),
                );
                Ok(false)
            }
        }
    }
}

pub fn boot(root: &Path) -> Result<Boot> {
    let operation = operation(root)?;
    // Antes de que nada reescriba las copias.
    let reliable = operations::reliable_references(&operation.root);
    let mut doc = operation.document()?;
    let alive = operation.session_alive()?;
    let trial = doc.trial().cloned();
    let ready = match &trial {
        Some(id) => operation.ready(id)?,
        None => false,
    };
    // Una a prueba que no se puede leer no se ejecuta: cada uno de sus
    // arranques es un intento sin abrir.
    if let Some(id) = trial.as_ref().filter(|_| !alive && !ready)
        && operation
            .manifest(&doc, id)
            .is_err_and(|error| !error.is_busy())
    {
        for _ in doc.generations[id].attempts..ATTEMPTS {
            doc = operation.decide(&doc, &Event::Started { id: id.clone() })?;
        }
    }
    let spent = trial
        .as_ref()
        .is_some_and(|id| doc.generations[id].attempts >= ATTEMPTS);
    if spent
        && !alive
        && !ready
        && let Some(id) = &trial
        && let Err(error) = operation.manifest(&doc, id)
        && error.is_busy()
    {
        return Err(operation.busy("La versión nueva", &error));
    }
    let reserve_usable = spent && !alive && !ready && operation.reserve_usable(&doc)?;
    let next = operation.decide(
        &doc,
        &Event::Boot {
            session_alive: alive,
            ready,
            reserve_usable,
        },
    )?;
    if ready && next.trial().is_none() {
        operations::after_confirm(&operation.root, reliable, Duration::ZERO, &mut |_| {});
    }
    let Some(id) = next.active.clone() else {
        return Ok(Boot::Repair("Ejecuta el Setup de Vantare".into()));
    };
    if alive {
        return Ok(Boot::Open);
    }
    let trial = next.trial().is_some();
    let readable = operation.manifest(&next, &id).and_then(|manifest| {
        // Un archivo que no es de la versión impide abrirla (igual que antes).
        let generation = operation.root.join("generations").join(&id);
        manifest.installed(&generation, false)?;
        manifest.essentials(&generation)?;
        Ok(manifest)
    });
    match readable {
        Ok(manifest) if manifest.engine() != 2 => {
            return Ok(Boot::Repair(
                "Motor anterior: ejecuta Reparar con el Setup nuevo".into(),
            ));
        }
        Ok(_) => {}
        Err(error) if error.is_busy() => return Err(error.into()),
        // A prueba se intenta igual: si no abre, gasta sus arranques.
        Err(_) if trial => {}
        Err(error) => return Ok(Boot::Repair(error.to_string())),
    }
    Ok(Boot::Start {
        generation: id,
        trial,
    })
}

/// La versión anterior y de cuándo son sus datos, para quien no consigue abrir
/// la suya. Con `go`, además vuelve a ella.
pub fn previous(root: &Path, go: bool) -> Result<Option<(String, String)>> {
    let operation = operation(root)?;
    let doc = operation.document()?;
    let Some(id) = doc.fallback.clone().filter(|_| doc.trial().is_none()) else {
        return Ok(None);
    };
    if operation.session_alive()? || !operation.reserve_usable(&doc)? {
        return Ok(None);
    }
    let used = disk::day_of(&operation.root.join(data_of(&id)));
    if go {
        let event = Event::Back {
            reserve_usable: true,
        };
        operation.decide(&doc, &event)?;
    }
    let version = doc.generations[&id].version.map(String::from);
    Ok(Some((version.unwrap_or_default(), used)))
}

pub fn started(root: &Path, id: &str) -> Result<()> {
    let operation = operation(root)?;
    let doc = operation.document()?;
    operation.decide(&doc, &Event::Started { id: id.to_owned() })?;
    Ok(())
}

pub fn closed(root: &Path, id: &str) -> Result<()> {
    let operation = operation(root)?;
    let doc = operation.document()?;
    operation.decide(&doc, &Event::Closed { id: id.to_owned() })?;
    Ok(())
}

pub fn opened(root: &Path, id: &str) -> Result<()> {
    opened_within(root, id, operations::GATHER_BUDGET, &mut |note| {
        eprintln!("{note}");
    })
}
/// `opened` con su plazo para recoger grabaciones y quien recibe las notas.
pub fn opened_within(
    root: &Path,
    id: &str,
    budget: Duration,
    note: &mut dyn FnMut(&str),
) -> Result<()> {
    let operation = operation(root)?;
    let reliable = operations::reliable_references(&operation.root);
    let doc = operation.document()?;
    ensure(
        doc.active.as_deref() == Some(id),
        "Confirmación de generación inválida",
    )?;
    let trial = doc.trial().is_some();
    if trial {
        ensure(
            operation
                .manifest(&doc, id)
                .map_err(WriteError::from)?
                .engine()
                == 2,
            "Confirmación de generación inválida",
        )?;
    }
    let next = operation.decide(&doc, &Event::Opened { id: id.to_owned() })?;
    if trial {
        // Desde aquí nada puede deshacer la confirmación.
        let version = next.active_version().map(String::from).unwrap_or_default();
        let message = "Versión actualizada y arranque confirmado";
        if let Err(error) = operations::status(&operation.root, "current", message, &version) {
            disk::log(
                &operation.root,
                &format!("No se pudo publicar el estado: {error}"),
            );
        }
        operations::after_confirm(&operation.root, reliable, budget, note);
    }
    Ok(())
}
