use super::prune::{MAX_BYTES, MAX_RECORDINGS, PruneReport};
use arc_swap::ArcSwapOption;
use serde::{Deserialize, Serialize};
use std::fs::{self, OpenOptions};
use std::io::{self, Read, Write};
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicU8, Ordering};
use std::sync::{Arc, Mutex};
use std::time::Duration;

const STATUS_SCHEMA: &str = "vantare.recording-status.v1";
const STATUS_FILE: &str = "recording-status.json";
pub(super) const WRITER_DOWN: &str = "writer caído";

fn temporary(directory: &Path, prefix: &str) -> io::Result<(PathBuf, fs::File)> {
    loop {
        let nanos = std::time::SystemTime::now()
            .duration_since(std::time::UNIX_EPOCH)
            .map_err(io::Error::other)?
            .as_nanos();
        let path = directory.join(format!("{prefix}.{}-{nanos}.tmp", std::process::id()));
        match OpenOptions::new().write(true).create_new(true).open(&path) {
            Ok(file) => return Ok((path, file)),
            Err(error) if error.kind() == io::ErrorKind::AlreadyExists => {}
            Err(error) => return Err(error),
        }
    }
}
pub(super) fn clean_temporary(directory: &Path) {
    let result = (|| -> io::Result<()> {
        for entry in fs::read_dir(directory)? {
            let entry = entry?;
            if !entry.file_type()?.is_file() {
                continue;
            }
            let name = entry.file_name();
            let Some(name) = name.to_str() else {
                continue;
            };
            let parsed = name
                .strip_prefix("recording-status.")
                .and_then(|name| name.strip_suffix(".tmp"))
                .or_else(|| {
                    name.strip_prefix("recording-volume.").and_then(|name| {
                        name.strip_suffix(".tmp")
                            .or_else(|| name.strip_suffix(".link"))
                    })
                });
            if parsed.is_some_and(super::prune::numeric_pair)
                && std::time::SystemTime::now()
                    .duration_since(entry.metadata()?.modified()?)
                    .is_ok_and(|age| age > Duration::from_mins(10))
                && let Err(error) = super::prune::exclusive(&entry.path(), true)
            {
                eprintln!("limpiar temporal de grabación: {error}");
            }
        }
        Ok(())
    })();
    if let Err(error) = result {
        eprintln!("barrer temporales de grabación: {error}");
    }
}
// Los lectores deben abrir recording-status.json con FILE_SHARE_DELETE.
// Tres intentos totales; solo se ejecuta en arranque, cierre o hilo de degradación.
fn replace(source: &Path, target: &Path) -> io::Result<()> {
    for attempt in 0..3 {
        match fs::rename(source, target) {
            Ok(()) => return Ok(()),
            Err(error) if attempt < 2 && matches!(error.raw_os_error(), Some(5 | 32 | 33)) => {
                std::thread::sleep(Duration::from_millis(2));
            }
            Err(error) => return Err(error),
        }
    }
    unreachable!("tres intentos retornan")
}

/// G1 publica con hard links: NTFS/ReFS, no volúmenes que no los admitan.
pub(super) fn validate_volume(directory: &Path) -> io::Result<()> {
    let (source, file) = temporary(directory, "recording-volume")?;
    let target = source.with_extension("link");
    drop(file);
    let result = fs::hard_link(&source, &target);
    let cleanup = if result.is_ok() {
        vec![&target, &source]
    } else {
        vec![&source]
    };
    for path in cleanup {
        if let Err(error) = fs::remove_file(path)
            && error.kind() != io::ErrorKind::NotFound
        {
            eprintln!("limpiar prueba de volumen: {error}");
        }
    }
    result
}

#[derive(Clone, Serialize)]
#[serde(rename_all = "camelCase")]
pub(super) struct Status {
    schema: &'static str,
    pub state: &'static str,
    pub file: Option<String>,
    started_at_ms: u64,
    pub cause: Option<&'static str>,
    pub durable_watermark: Option<String>,
    pub attempted: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub previous: Option<PreviousRecording>,
    limits: Limits,
    counts: super::prune::Counts,
    last_prune: PruneReport,
    #[serde(skip)]
    directory: PathBuf,
}
#[derive(Clone, Serialize)]
#[serde(rename_all = "camelCase")]
struct Limits {
    max_recordings: usize,
    max_bytes: u64,
}
#[derive(Clone, Serialize)]
#[serde(rename_all = "camelCase")]
pub(super) struct PreviousRecording {
    started_at_ms: u64,
    cause: &'static str,
}

impl Status {
    /// Solo cuenta el estado propio de la última grabación. Su campo
    /// previous, si lo tenía, queda fuera de esta lectura.
    pub fn read_previous(directory: &Path) -> Option<PreviousRecording> {
        #[derive(Deserialize)]
        #[serde(rename_all = "camelCase")]
        struct LastStatus {
            schema: String,
            state: String,
            cause: Option<String>,
            started_at_ms: u64,
        }

        const MAX_STATUS_BYTES: u64 = 64 * 1024;
        let path = directory.join(STATUS_FILE);
        if !fs::symlink_metadata(&path).ok()?.is_file() {
            return None;
        }
        let mut bytes = Vec::new();
        fs::File::open(path)
            .ok()?
            .take(MAX_STATUS_BYTES + 1)
            .read_to_end(&mut bytes)
            .ok()?;
        if bytes.len() as u64 > MAX_STATUS_BYTES {
            return None;
        }
        let last: LastStatus = serde_json::from_slice(&bytes).ok()?;
        (last.schema == STATUS_SCHEMA
            && last.state == "stopped"
            && last.cause.as_deref() == Some(WRITER_DOWN)
            && last.started_at_ms < (1 << 53))
            .then_some(PreviousRecording {
                started_at_ms: last.started_at_ms,
                cause: "writerDown",
            })
    }

    pub fn new(directory: &Path, epoch: u64, report: PruneReport) -> Self {
        Self {
            schema: STATUS_SCHEMA,
            state: "recording",
            file: None,
            started_at_ms: epoch,
            cause: None,
            durable_watermark: None,
            attempted: None,
            previous: None,
            limits: Limits {
                max_recordings: MAX_RECORDINGS,
                max_bytes: MAX_BYTES,
            },
            counts: report.counts.clone(),
            last_prune: report,
            directory: directory.into(),
        }
    }
    pub fn write(&self) {
        self.write_with_gate(None);
    }
    /// `false`: no se pudo escribir y en disco sigue el estado anterior.
    pub fn write_with_gate(&self, gate: Option<&Mutex<bool>>) -> bool {
        let written = self.persist(gate);
        if let Err(error) = &written {
            eprintln!("escribir estado de grabación: {error}");
        }
        written.is_ok()
    }
    // El hilo lento prepara el temporal sin bloquear al Core ni al cierre.
    // Solo el rename comparte la guarda: un hilo que sigue escribiendo no
    // publica después de stopped. Solo un stopped que ya está en disco cancela
    // lo pendiente; si falla, la degradación todavía puede publicarse (#2916).
    pub fn persist(&self, cancelled: Option<&Mutex<bool>>) -> io::Result<()> {
        let path = self.directory.join(STATUS_FILE);
        let (temporary, mut file) = temporary(&self.directory, "recording-status")?;
        let result = (|| -> io::Result<()> {
            file.write_all(&serde_json::to_vec(self)?)?;
            file.sync_all()?;
            drop(file);
            let mut guard = cancelled.map(|gate| {
                gate.lock()
                    .unwrap_or_else(std::sync::PoisonError::into_inner)
            });
            let stopped = self.state == "stopped";
            if !stopped && guard.as_ref().is_some_and(|cancelled| **cancelled) {
                return Ok(());
            }
            replace(&temporary, &path)?;
            if stopped && let Some(cancelled) = guard.as_mut() {
                **cancelled = true;
            }
            Ok(())
        })();
        if let Err(error) = fs::remove_file(&temporary)
            && error.kind() != io::ErrorKind::NotFound
        {
            eprintln!("limpiar temporal de estado: {error}");
        }
        result
    }
}

/// Espera del hilo de estado entre dos intentos cuando el disco no deja
/// escribir. Un estado nuevo o el cierre la interrumpen; el Core nunca espera.
/// Si tampoco se escribe `stopped`, reintenta hasta que sale el proceso y puede
/// quedar publicado un estado atrasado.
const RETRY: Duration = Duration::from_millis(500);
const OPEN: u8 = 0;
/// Cierre: no llegan más estados; lo pendiente se sigue intentando.
const FINISHING: u8 = 1;
/// Soltado sin cierre (el Core se desmorona): un último intento.
const DROPPED: u8 = 2;

/// La última escritura gana y ninguna se tira (#2916): un estado se conserva
/// hasta que está en disco, lo sustituye uno más nuevo o un `stopped` ya escrito
/// lo cancela (`write` responde entonces `Ok`). `wait` aguarda un cambio; con
/// `true` hay un intento pendiente.
fn publish_latest(
    latest: &ArcSwapOption<Status>,
    phase: &AtomicU8,
    mut write: impl FnMut(&Status) -> io::Result<()>,
    mut wait: impl FnMut(bool),
) {
    let mut owed: Option<Arc<Status>> = None;
    let mut reported = false;
    loop {
        // La fase se lee antes de recoger: lo entregado antes de cerrar se ve.
        let phase_now = phase.load(Ordering::Acquire);
        if let Some(status) = latest.swap(None) {
            owed = Some(status);
        }
        if let Some(status) = &owed {
            match write(status) {
                Ok(()) => {
                    owed = None;
                    reported = false;
                }
                Err(error) => {
                    // Una vez por racha: un disco lleno no llena el registro.
                    if !reported {
                        eprintln!("escribir estado de grabación: {error}; se reintenta");
                    }
                    reported = true;
                }
            }
        }
        if phase_now == DROPPED || (phase_now == FINISHING && owed.is_none()) {
            return;
        }
        // `write` puede haber consumido el aviso de `unpark` (`park` es del
        // hilo): se mira otra vez antes de aguardar. Lo que cambie después de
        // esta mirada sí despierta a `wait`.
        if latest.load().is_none() && phase.load(Ordering::Acquire) == phase_now {
            wait(owed.is_some());
        }
    }
}

pub(super) struct PendingStatus {
    task: Option<std::thread::JoinHandle<()>>,
    cancelled: Arc<Mutex<bool>>,
    latest: Arc<ArcSwapOption<Status>>,
    phase: Arc<AtomicU8>,
}
impl PendingStatus {
    /// Nace con la grabación: degradar después no depende de crear un hilo.
    pub fn spawn() -> io::Result<Self> {
        Self::spawn_with(Status::persist)
    }

    fn spawn_with(
        mut write: impl FnMut(&Status, Option<&Mutex<bool>>) -> io::Result<()> + Send + 'static,
    ) -> io::Result<Self> {
        let cancelled = Arc::new(Mutex::new(false));
        let gate = Arc::clone(&cancelled);
        let latest = Arc::new(ArcSwapOption::empty());
        let pending = Arc::clone(&latest);
        let phase = Arc::new(AtomicU8::new(OPEN));
        let current = Arc::clone(&phase);
        let task = std::thread::Builder::new()
            .name("series-status".into())
            .spawn(move || {
                publish_latest(
                    &pending,
                    &current,
                    |status| write(status, Some(&gate)),
                    |retry| {
                        if retry {
                            std::thread::park_timeout(RETRY);
                        } else {
                            std::thread::park();
                        }
                    },
                );
            })?;
        Ok(Self {
            task: Some(task),
            cancelled,
            latest,
            phase,
        })
    }

    /// No espera: entrega el estado al hilo y vuelve.
    pub fn replace(&self, status: Status) {
        self.latest.store(Some(Arc::new(status)));
        if let Some(task) = &self.task {
            task.thread().unpark();
        }
    }

    /// El plazo solo evita retener al Core en el cierre: vencido, el hilo
    /// conserva lo pendiente y lo sigue intentando hasta escribirlo o hasta que
    /// `stopped` esté en disco. Devuelve la guarda que ese `stopped` necesita.
    pub fn finish(mut self) -> Arc<Mutex<bool>> {
        const JOIN_TIMEOUT: Duration = Duration::from_millis(100);
        self.phase.store(FINISHING, Ordering::Release);
        let task = self.task.take().expect("hilo de estado presente");
        task.thread().unpark();
        let deadline = std::time::Instant::now() + JOIN_TIMEOUT;
        while !task.is_finished() && std::time::Instant::now() < deadline {
            std::thread::sleep(Duration::from_millis(1));
        }
        if task.is_finished() {
            if task.join().is_err() {
                eprintln!("hilo de estado de grabación terminó con panic");
            }
        } else {
            eprintln!("hilo de estado de grabación sigue escribiendo; el cierre no lo espera");
        }
        Arc::clone(&self.cancelled)
    }
}

impl Drop for PendingStatus {
    fn drop(&mut self) {
        if let Some(task) = &self.task {
            self.phase.store(DROPPED, Ordering::Release);
            task.thread().unpark();
        }
    }
}

/// Los tests deciden cuándo escribe el hilo y esperan al hilo, nunca al reloj.
#[cfg(test)]
impl PendingStatus {
    /// Hilo retenido en su escritura hasta que se suelte el emisor.
    pub fn held() -> (Self, std::sync::mpsc::Sender<()>) {
        let (release, released) = std::sync::mpsc::channel::<()>();
        let writer = Self::spawn_with(move |status, gate| {
            let _ = released.recv(); // `Err` en cuanto el test suelta el emisor.
            status.persist(gate)
        })
        .expect("hilo de estado");
        (writer, release)
    }

    /// Cierra y espera sin plazo. Un cuelgue lo corta el límite de Nextest.
    pub fn join(mut self) {
        self.phase.store(FINISHING, Ordering::Release);
        let task = self.task.take().expect("hilo de estado presente");
        task.thread().unpark();
        task.join().expect("hilo de estado");
    }

    /// Devuelve una espera sin plazo a que el hilo termine, también si `finish`
    /// ya dejó de esperarlo.
    pub fn exit(&self) -> impl FnOnce() + use<> {
        let held_by_thread = Arc::downgrade(&self.latest);
        move || {
            while held_by_thread.strong_count() != 0 {
                std::thread::yield_now();
            }
        }
    }
}

#[cfg(test)]
#[path = "status_tests.rs"]
mod tests;
