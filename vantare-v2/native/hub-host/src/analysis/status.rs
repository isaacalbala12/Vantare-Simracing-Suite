//! Tolerant projection of the Core status; no catalog mutation or worker.
use serde_json::Value;
use std::{
    collections::BTreeMap,
    fs,
    io::Read,
    path::{Path, PathBuf},
};
pub const PRUNE_MAX: usize = 50;
const LIMIT: u64 = 64 * 1024;
#[cfg_attr(any(test, feature = "bindings"), derive(ts_rs::TS))]
#[derive(Clone, Debug, PartialEq, Eq, serde::Serialize, serde::Deserialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub enum AnalysisRecordingState {
    Recording,
    Degraded,
    Stopped,
}
#[cfg_attr(any(test, feature = "bindings"), derive(ts_rs::TS))]
#[derive(Clone, Debug, PartialEq, Eq, serde::Serialize, serde::Deserialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub enum AnalysisRecordingCause {
    InvalidDirectory,
    HelperMissing,
    VolumeWithoutHardLinks,
    WriterDown,
    FinishTimeout,
    QuotaUnmet,
    PruneIncomplete,
    Unknown,
}
#[cfg_attr(any(test, feature = "bindings"), derive(ts_rs::TS))]
#[derive(Clone, Debug, PartialEq, Eq, serde::Serialize, serde::Deserialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub enum AnalysisPruneReason {
    Count,
    Bytes,
    Orphan,
}
#[cfg_attr(any(test, feature = "bindings"), derive(ts_rs::TS))]
#[derive(Clone, Debug, PartialEq, Eq, serde::Serialize, serde::Deserialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub enum AnalysisPruneResult {
    Deleted,
    SkippedInUse,
    Error,
}
#[cfg_attr(any(test, feature = "bindings"), derive(ts_rs::TS))]
#[derive(Clone, Debug, PartialEq, Eq, serde::Serialize, serde::Deserialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub enum AnalysisPreviousRecordingCause {
    WriterDown,
}
#[cfg_attr(any(test, feature = "bindings"), derive(ts_rs::TS))]
#[derive(Clone, Debug, PartialEq, Eq, serde::Serialize, serde::Deserialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct AnalysisPreviousRecording {
    #[cfg_attr(any(test, feature = "bindings"), ts(type = "number"))]
    pub started_at_ms: u64,
    pub cause: AnalysisPreviousRecordingCause,
}
#[cfg_attr(any(test, feature = "bindings"), derive(ts_rs::TS))]
#[derive(Clone, Debug, PartialEq, Eq, serde::Serialize, serde::Deserialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct AnalysisRecordingStatus {
    pub state: AnalysisRecordingState,
    pub cause: Option<AnalysisRecordingCause>,
    pub row_id: Option<String>,
    #[cfg_attr(any(test, feature = "bindings"), ts(type = "number"))]
    pub started_at_ms: u64,
    pub durable_watermark: Option<String>,
    pub attempted: Option<String>,
    pub limits: AnalysisRecordingLimits,
    pub last_prune: AnalysisLastPrune,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    #[cfg_attr(any(test, feature = "bindings"), ts(optional = nullable))]
    pub previous: Option<AnalysisPreviousRecording>,
}
#[cfg_attr(any(test, feature = "bindings"), derive(ts_rs::TS))]
#[derive(Clone, Debug, PartialEq, Eq, serde::Serialize, serde::Deserialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct AnalysisRecordingLimits {
    #[cfg_attr(any(test, feature = "bindings"), ts(type = "number"))]
    pub max_recordings: u64,
    #[cfg_attr(any(test, feature = "bindings"), ts(type = "number"))]
    pub max_bytes: u64,
}
#[cfg_attr(any(test, feature = "bindings"), derive(ts_rs::TS))]
#[derive(Clone, Debug, PartialEq, Eq, serde::Serialize, serde::Deserialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct AnalysisLastPrune {
    #[cfg_attr(any(test, feature = "bindings"), ts(type = "number"))]
    pub at_ms: u64,
    pub items: Vec<AnalysisPruneItem>,
}
#[cfg_attr(any(test, feature = "bindings"), derive(ts_rs::TS))]
#[derive(Clone, Debug, PartialEq, Eq, serde::Serialize, serde::Deserialize)]
#[serde(rename_all = "camelCase", deny_unknown_fields)]
pub struct AnalysisPruneItem {
    pub name: String,
    #[cfg_attr(any(test, feature = "bindings"), ts(type = "number"))]
    pub size_bytes: u64,
    #[cfg_attr(any(test, feature = "bindings"), ts(type = "number"))]
    pub modified_at_ms: u64,
    pub reason: AnalysisPruneReason,
    pub result: AnalysisPruneResult,
}

fn safe(v: &Value) -> Option<u64> {
    v.as_u64().filter(|n| *n < (1_u64 << 53))
}
fn decimal(v: &Value) -> Result<Option<String>, ()> {
    if v.is_null() {
        return Ok(None);
    }
    let s = v.as_str().ok_or(())?;
    let n = s.parse::<u64>().map_err(|_| ())?;
    (n.to_string() == s).then(|| Some(s.to_owned())).ok_or(())
}
fn text(v: &Value) -> Result<Option<&str>, ()> {
    if v.is_null() {
        Ok(None)
    } else {
        v.as_str().map(Some).ok_or(())
    }
}
/// `previous` (v74, #2916): la grabación anterior que paró la caída del
/// guardado, solo con la forma exacta del contrato. Con cualquier otra no hay
/// parada confirmada, y el resto del estado se sigue leyendo.
fn previous(v: &Value) -> Option<AnalysisPreviousRecording> {
    let fields = v.as_object().filter(|fields| fields.len() == 2)?;
    if fields.get("cause")?.as_str()? != "writerDown" {
        return None;
    }
    Some(AnalysisPreviousRecording {
        started_at_ms: safe(fields.get("startedAtMs")?)?,
        cause: AnalysisPreviousRecordingCause::WriterDown,
    })
}
// Same grammar as runtime::service::series::prune; no cross-crate dependency.
pub fn recording_name(name: &str) -> bool {
    fn pair(s: &str) -> bool {
        s.split_once('-').is_some_and(|(a, b)| {
            [a, b]
                .iter()
                .all(|s| !s.is_empty() && s.bytes().all(|b| b.is_ascii_digit()))
        })
    }
    fn database(s: &str) -> bool {
        s.strip_prefix("series-")
            .and_then(|s| s.strip_suffix(".duckdb"))
            .is_some_and(pair)
    }
    !name.is_empty()
        && !name.contains(['/', '\\', ':'])
        && !name.contains("..")
        && (database(name)
            || name
                .split_once(".creating-")
                .is_some_and(|(base, suffix)| database(base) && pair(suffix)))
}
/// Fecha de una grabación a partir de su nombre `series-<época>-<pid>.duckdb`
/// (milisegundos desde 1970; el Core usa nanosegundos solo si el nombre ya
/// existía). `None` si no hay época válida: 0, desbordada o más de un día en
/// el futuro. Así el catálogo no depende de la fecha de creación del archivo,
/// que cada copia (actualización o Reparar) reinicia.
pub fn recording_epoch_ms(path: &Path, now_ms: u64) -> Option<u64> {
    const NANOS_FROM: u64 = 100_000_000_000_000; // 1e14 ms sería el año 5138
    const FUTURE_MARGIN_MS: u64 = 24 * 60 * 60 * 1000;
    let name = path.file_name()?.to_str()?;
    let (epoch, _) = name
        .strip_prefix("series-")?
        .strip_suffix(".duckdb")?
        .split_once('-')?;
    if epoch.is_empty() || !epoch.bytes().all(|b| b.is_ascii_digit()) {
        return None;
    }
    let value = epoch.parse::<u64>().ok()?;
    let ms = if value >= NANOS_FROM {
        value / 1_000_000
    } else {
        value
    };
    (ms > 0 && ms <= now_ms.saturating_add(FUTURE_MARGIN_MS)).then_some(ms)
}
fn cause(s: &str) -> AnalysisRecordingCause {
    use AnalysisRecordingCause::{
        FinishTimeout, HelperMissing, InvalidDirectory, PruneIncomplete, QuotaUnmet, Unknown,
        VolumeWithoutHardLinks, WriterDown,
    };
    match s {
        "directorio inválido" => InvalidDirectory,
        "helper ausente" => HelperMissing,
        "volumen sin enlaces duros (NTFS/ReFS)" => VolumeWithoutHardLinks,
        WRITER_DOWN => WriterDown,
        "finish vencido" => FinishTimeout,
        "cuota no alcanzada" => QuotaUnmet,
        "poda incompleta" => PruneIncomplete,
        _ => Unknown,
    }
}
/// Con esta causa el guardado cayó del todo: el Core ya no vuelve a escribir.
const WRITER_DOWN: &str = "writer caído";
/// ¿Puede el Core volver a escribir en la grabación que describe el estado? No
/// si está parada o su guardado cayó del todo.
pub fn expects_writer(state: &AnalysisRecordingState, cause: Option<&str>) -> bool {
    match state {
        AnalysisRecordingState::Recording => true,
        AnalysisRecordingState::Degraded => cause != Some(WRITER_DOWN),
        AnalysisRecordingState::Stopped => false,
    }
}
/// ¿Sigue en marcha el Core de esta grabación? Se pasa como argumento para que
/// los tests lo decidan sin procesos reales.
pub type CoreAlive = fn(&str) -> bool;
/// Lo dice el nombre, `series-<época>-<pid>.duckdb`, sin tocar el archivo
/// (#2916): mientras viva, su Core puede necesitarlo en escritura aunque ahora
/// nadie lo retenga. Cualquier duda (nombre sin época o PID, proceso que no se
/// deja consultar, otro sistema) cuenta como vivo.
pub fn core_alive(file: &str) -> bool {
    #[cfg(windows)]
    {
        core_owner(file)
            .is_none_or(|(epoch_ms, pid)| process_owns(pid, epoch_ms, CORE_IMAGE))
    }
    #[cfg(not(windows))]
    {
        let _ = file;
        true
    }
}
/// Nombre de archivo (sin ruta) del ejecutable del Core.
#[cfg(windows)]
const CORE_IMAGE: &str = "vantare-core.exe";
/// Época (ms) y PID del Core que lleva el nombre de una grabación.
#[cfg(windows)]
fn core_owner(file: &str) -> Option<(u64, u32)> {
    let now_ms = std::time::SystemTime::now()
        .duration_since(std::time::UNIX_EPOCH)
        .ok()?
        .as_millis();
    let epoch_ms = recording_epoch_ms(Path::new(file), u64::try_from(now_ms).ok()?)?;
    let (_, pid) = file
        .strip_prefix("series-")?
        .strip_suffix(".duckdb")?
        .split_once('-')?;
    Some((epoch_ms, pid.parse().ok()?))
}
/// ¿Pudo un proceso nacido en `created` (`FILETIME`: centenas de ns desde 1601)
/// crear una grabación con esa época? El Core toma la época al arrancar; quien
/// reutiliza su PID nace después. El minuto cubre un ajuste del reloj.
#[cfg(windows)]
fn born_in_time(created: u64, epoch_ms: u64) -> bool {
    const UNIX_EPOCH_SINCE_1601_MS: u64 = 11_644_473_600_000;
    const MARGIN_MS: u64 = 60_000;
    (created / 10_000).saturating_sub(UNIX_EPOCH_SINCE_1601_MS)
        <= epoch_ms.saturating_add(MARGIN_MS)
}
/// ¿Es `path` (ruta del ejecutable de un proceso) el programa `image`? Solo
/// cuenta el nombre de archivo, sin distinguir mayúsculas.
#[cfg(windows)]
fn is_image(path: &str, image: &str) -> bool {
    path.rsplit(['\\', '/']).next().is_some_and(|name| name.eq_ignore_ascii_case(image))
}
/// ¿Está en marcha el proceso `pid`, es el programa `image` y nació en esa
/// época? Si Windows no deja consultar su nombre o su fecha de nacimiento (por
/// ejemplo un proceso de otro usuario), cuenta como el Core: es el lado seguro,
/// no se abre una grabación que quizá siga escribiendo.
#[cfg(windows)]
#[allow(
    unsafe_code,
    reason = "query-only Win32 process handle, owned until return"
)]
fn process_owns(pid: u32, epoch_ms: u64, image: &str) -> bool {
    use std::os::windows::io::{AsRawHandle, FromRawHandle, OwnedHandle};
    use windows_sys::Win32::{
        Foundation::{ERROR_INVALID_PARAMETER, FILETIME, GetLastError, STILL_ACTIVE},
        System::Threading::{
            GetExitCodeProcess, GetProcessTimes, OpenProcess, PROCESS_QUERY_LIMITED_INFORMATION,
            QueryFullProcessImageNameW,
        },
    };
    // SAFETY: query-only access; a null result is handled below.
    let raw = unsafe { OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION, 0, pid) };
    if raw.is_null() {
        // «Parámetro no válido» es que ese PID no existe.
        // SAFETY: reads this thread's error from the call that just failed.
        return unsafe { GetLastError() } != ERROR_INVALID_PARAMETER;
    }
    // SAFETY: a new handle owned only by this value, which closes it.
    let process = unsafe { OwnedHandle::from_raw_handle(raw) };
    let mut code = 0;
    // Un proceso terminado se sigue abriendo mientras otro conserve su acceso.
    // SAFETY: owned handle and valid output pointer.
    if unsafe { GetExitCodeProcess(process.as_raw_handle(), &raw mut code) } != 0
        && i64::from(code) != i64::from(STILL_ACTIVE)
    {
        return false;
    }
    // Un PID reutilizado por otro programa en el primer minuto no es el Core.
    let mut buffer = [0_u16; 1024];
    let mut length = 1024;
    // SAFETY: owned handle; the buffer holds `length` units and both outlive the call.
    let named = unsafe {
        QueryFullProcessImageNameW(process.as_raw_handle(), 0, buffer.as_mut_ptr(), &raw mut length)
    };
    if named != 0 && !is_image(&String::from_utf16_lossy(&buffer[..length as usize]), image) {
        return false;
    }
    let [mut created, mut exited, mut kernel, mut user] = [FILETIME::default(); 4];
    // SAFETY: owned handle and four valid output pointers.
    let dated = unsafe {
        GetProcessTimes(
            process.as_raw_handle(),
            &raw mut created,
            &raw mut exited,
            &raw mut kernel,
            &raw mut user,
        )
    };
    let created = u64::from(created.dwHighDateTime) << 32 | u64::from(created.dwLowDateTime);
    dated == 0 || born_in_time(created, epoch_ms)
}
fn project(
    v: &Value,
    root: &Path,
    paths: &BTreeMap<String, PathBuf>,
    core_alive: CoreAlive,
) -> Option<AnalysisRecordingStatus> {
    if v.get("schema")?.as_str()? != "vantare.recording-status.v1" {
        return None;
    }
    let mut state = serde_json::from_value(v.get("state")?.clone()).ok()?;
    let file = text(v.get("file")?).ok()?;
    if file.is_some_and(|name| !recording_name(name)) {
        return None;
    }
    let reported = text(v.get("cause")?).ok()?;
    // Un corte del Core deja su JSON como estaba. Si ya no está en marcha nadie
    // va a escribir: el host lo muestra como parada, sin causa inventada.
    let dead = expects_writer(&state, reported) && file.is_some_and(|name| !core_alive(name));
    if dead {
        state = AnalysisRecordingState::Stopped;
    }
    let row_id = file.and_then(|name| {
        paths
            .iter()
            .find(|(_, path)| **path == root.join(name))
            .map(|(id, _)| id.clone())
    });
    let limits = v.get("limits")?;
    let prune = v.get("lastPrune")?;
    let raw = prune.get("items")?.as_array()?;
    if raw.len() > PRUNE_MAX {
        return None;
    }
    let mut items = Vec::new();
    for item in raw {
        let name = item.get("name")?.as_str()?;
        if !recording_name(name) {
            return None;
        }
        let reason = match item.get("reason")?.as_str()? {
            "cuota de nº" => AnalysisPruneReason::Count,
            "cuota de bytes" => AnalysisPruneReason::Bytes,
            "huérfano" => AnalysisPruneReason::Orphan,
            _ => return None,
        };
        let result = match item.get("result")?.as_str()? {
            "borrada" => AnalysisPruneResult::Deleted,
            "omitida en uso" => AnalysisPruneResult::SkippedInUse,
            "error" => AnalysisPruneResult::Error,
            _ => return None,
        };
        items.push(AnalysisPruneItem {
            name: name.into(),
            size_bytes: safe(item.get("sizeBytes")?)?,
            modified_at_ms: safe(item.get("modifiedAtMs")?)?,
            reason,
            result,
        });
    }
    let mut said = if dead { None } else { reported.map(cause) };
    // `stopped` + `invalidDirectory` solo lo dice el anfitrión, de una carpeta
    // que no es una carpeta normal (read_with). El núcleo cierra como `stopped`
    // con esa misma causa una grabación que no pudo empezar en su carpeta: es
    // un fallo pasajero y se dice como tal, nunca como un enlace (ADR 0111, T2b).
    if state == AnalysisRecordingState::Stopped
        && said == Some(AnalysisRecordingCause::InvalidDirectory)
    {
        said = Some(AnalysisRecordingCause::Unknown);
    }
    Some(AnalysisRecordingStatus {
        previous: v.get("previous").and_then(previous),
        state,
        cause: said,
        row_id,
        started_at_ms: safe(v.get("startedAtMs")?)?,
        durable_watermark: decimal(v.get("durableWatermark")?).ok()?,
        attempted: decimal(v.get("attempted")?).ok()?,
        limits: AnalysisRecordingLimits {
            max_recordings: safe(limits.get("maxRecordings")?)?,
            max_bytes: safe(limits.get("maxBytes")?)?,
        },
        last_prune: AnalysisLastPrune {
            at_ms: safe(prune.get("atMs")?)?,
            items,
        },
    })
}
pub fn read(
    root: &Path,
    paths: &BTreeMap<String, PathBuf>,
    core_alive: CoreAlive,
) -> Option<AnalysisRecordingStatus> {
    read_with(root, paths, core_alive, open_status)
}
fn open_status(path: &Path) -> std::io::Result<fs::File> {
    let mut options = fs::OpenOptions::new();
    options.read(true);
    #[cfg(windows)]
    {
        use std::os::windows::fs::OpenOptionsExt;
        // Open the reparse point itself so handle metadata can reject it.
        options.custom_flags(windows_sys::Win32::Storage::FileSystem::FILE_FLAG_OPEN_REPARSE_POINT);
    }
    #[cfg(any(target_os = "linux", target_os = "macos"))]
    {
        use std::os::unix::fs::OpenOptionsExt;
        // O_NOFOLLOW | O_NONBLOCK: do not follow a swapped link or block on a FIFO.
        #[cfg(target_os = "linux")]
        options.custom_flags(0x0002_0000 | 0x0800);
        #[cfg(target_os = "macos")]
        options.custom_flags(0x100 | 0x4);
    }
    options.open(path)
}
fn read_with(
    root: &Path,
    paths: &BTreeMap<String, PathBuf>,
    core_alive: CoreAlive,
    open: impl FnOnce(&Path) -> std::io::Result<fs::File>,
) -> Option<AnalysisRecordingStatus> {
    match super::regular_directory(root) {
        Ok(()) => {}
        // Un enlace, una unión o un archivo en su lugar: no se lee y se dice,
        // para que Análisis explique por qué no se graba (ADR 0111, T2b). La
        // pareja es solo del anfitrión: `project` nunca la pasa desde el núcleo.
        Err(error) if error.code == super::ErrorCode::Unreadable => {
            return Some(AnalysisRecordingStatus {
                previous: None,
                state: AnalysisRecordingState::Stopped,
                cause: Some(AnalysisRecordingCause::InvalidDirectory),
                row_id: None,
                started_at_ms: 0,
                durable_watermark: None,
                attempted: None,
                limits: AnalysisRecordingLimits {
                    max_recordings: 0,
                    max_bytes: 0,
                },
                last_prune: AnalysisLastPrune {
                    at_ms: 0,
                    items: Vec::new(),
                },
            });
        }
        Err(_) => return None,
    }
    let path = root.join("recording-status.json");
    // std OpenOptions on Windows keeps FILE_SHARE_DELETE for atomic Core replacement.
    let file = open(&path).ok()?;
    let metadata = file.metadata().ok()?;
    if !metadata.is_file() || super::reparse(&metadata) || metadata.len() > LIMIT {
        return None;
    }
    let mut bytes = Vec::new();
    file.take(LIMIT + 1).read_to_end(&mut bytes).ok()?;
    if bytes.len() as u64 > LIMIT {
        return None;
    }
    project(
        &serde_json::from_slice(&bytes).ok()?,
        root,
        paths,
        core_alive,
    )
}
#[cfg(test)]
#[path = "status_tests.rs"]
mod tests;
