//! Shared metadata and authenticated generations. No GPUI or mutation.
use super::{
    reject_links,
    validation::{channel, hex, version},
};
use serde::{Deserialize, Serialize};
use serde_json::Value;
use sha2::{Digest, Sha256};
use std::{
    collections::HashSet,
    fmt, fs,
    io::{self, Read, Seek, SeekFrom},
    path::{Path, PathBuf},
    time::{Duration, Instant},
};

/// Lo que se espera a un archivo que otro (un antivirus, un borrado pendiente)
/// tiene cogido un momento, antes de dar el fallo por bueno.
const PATIENCE: Duration = Duration::from_millis(2500);

/// Repite `op` mientras `passing` diga que su error puede pasar solo.
pub(super) fn insist<T, E>(
    passing: impl Fn(&E) -> bool,
    mut op: impl FnMut() -> Result<T, E>,
) -> Result<T, E> {
    let deadline = Instant::now() + PATIENCE;
    let mut pause = Duration::from_millis(25);
    loop {
        match op() {
            Err(error) if passing(&error) && Instant::now() < deadline => {
                std::thread::sleep(pause);
                pause = (pause * 2).min(Duration::from_millis(200));
            }
            result => return result,
        }
    }
}

/// Un error de archivo con la ruta en la que ocurrió; conserva su clase.
#[derive(Debug)]
struct Located(PathBuf, io::Error);
impl fmt::Display for Located {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        write!(f, "{}: {}", self.0.display(), self.1)
    }
}
impl std::error::Error for Located {}

/// `ERROR_ACCESS_DENIED`, `ERROR_SHARING_VIOLATION`, `ERROR_LOCK_VIOLATION` y
/// `ERROR_DIR_NOT_EMPTY` (un borrado por terminar dentro) pueden pasar solos; cualquier otro error no se reintenta.
pub(super) fn patient<T>(path: &Path, op: impl FnMut() -> io::Result<T>) -> io::Result<T> {
    insist(
        |error: &io::Error| matches!(error.raw_os_error(), Some(5 | 32 | 33 | 145)),
        op,
    )
    .map_err(|error| io::Error::new(error.kind(), Located(path.to_path_buf(), error)))
}

#[derive(Debug)]
pub enum ReadError {
    Io(io::Error),
    Invalid(&'static str),
    Rejected(Rejection),
}

/// Stable violated invariants; presentation text is not an error protocol.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Rejection {
    State,
    Manifest,
    Reference,
    Binding,
    Inventory,
    MissingPrevious,
}
impl Rejection {
    pub fn code(self) -> &'static str {
        self.description().0
    }
    fn description(self) -> (&'static str, &'static str) {
        match self {
            Self::State => ("state-contract", "Estado de instalación inválido"),
            Self::Manifest => (
                "manifest-contract",
                "Manifiesto, esquema o canal incompatible",
            ),
            Self::Reference => ("generation-reference", "Referencia de generación inválida"),
            Self::Binding => (
                "generation-binding",
                "Generación activa/anterior incompleta",
            ),
            Self::Inventory => ("inventory", "Lista de archivos inválida o duplicada"),
            Self::MissingPrevious => ("previous-missing", "Falta referencia anterior"),
        }
    }
}
impl From<Rejection> for ReadError {
    fn from(reason: Rejection) -> Self {
        Self::Rejected(reason)
    }
}
impl From<&'static str> for ReadError {
    fn from(reason: &'static str) -> Self {
        Self::Invalid(reason)
    }
}
impl fmt::Display for ReadError {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            Self::Io(error) => error.fmt(f),
            Self::Invalid(reason) => f.write_str(reason),
            Self::Rejected(reason) => f.write_str(reason.description().1),
        }
    }
}
impl std::error::Error for ReadError {}
/// `ERROR_SHARING_VIOLATION` y `ERROR_LOCK_VIOLATION`: otro tiene el archivo.
pub(super) fn busy_io(error: &io::Error) -> bool {
    let code = error.raw_os_error().or_else(|| {
        let located = error.get_ref()?.downcast_ref::<Located>()?;
        located.1.raw_os_error()
    });
    matches!(code, Some(32 | 33))
}
impl ReadError {
    /// Otro tiene el archivo abierto (32, 33): no dice nada de su contenido,
    /// así que no autoriza nada irreversible. Un acceso denegado que persiste
    /// no cuenta: con el arranque pendiente el Setup no deja reparar, y
    /// tratarlo como ocupado dejaría la instalación sin salida.
    pub fn is_busy(&self) -> bool {
        matches!(self, Self::Io(error) if busy_io(error))
    }
}
impl From<io::Error> for ReadError {
    fn from(error: io::Error) -> Self {
        Self::Io(error)
    }
}
#[derive(Clone, Debug, Deserialize, Serialize)]
#[serde(deny_unknown_fields)]
pub struct Generation {
    pub generation: String,
    pub manifest_sha256: Option<String>,
}
impl Generation {
    pub(super) fn valid(&self) -> bool {
        hex(&self.generation, 32)
            && self
                .manifest_sha256
                .as_deref()
                .is_some_and(|hash| hex(hash, 64))
    }
}

#[derive(Clone, Debug, Deserialize, Serialize)]
#[serde(deny_unknown_fields)]
pub struct State {
    pub schema: u32,
    pub product: String,
    pub channel: String,
    pub active: Generation,
    pub previous: Option<Generation>,
}
impl State {
    /// Informational state remains readable after an interrupted legacy retirement.
    /// Mutations validate references from the same decoder before deleting files.
    pub fn read(root: &Path) -> Result<Option<Self>, ReadError> {
        Ok(read_state(root)?.map(|document| document.state))
    }
}

#[derive(Clone, Debug, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Member {
    pub path: String,
    pub size: u64,
    pub sha256: String,
}
#[derive(Clone, Debug, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Manifest {
    schema: u32,
    product: String,
    candidate: bool,
    architecture: String,
    pub version: String,
    pub channel: String,
    data_schema: String,
    source_sha: String,
    pub source_dirty: bool,
    build_profile: String,
    pub files: Vec<Member>,
    #[serde(default)]
    pub engine: Option<u32>,
    #[serde(skip)]
    sha256: String,
    #[serde(skip)]
    pub version_parts: [u16; 3],
}
impl Manifest {
    pub fn read(path: &Path) -> Result<Self, ReadError> {
        Self::decode(&bytes(path)?)
    }
    pub(super) fn decode(raw: &[u8]) -> Result<Self, ReadError> {
        let mut manifest: Self =
            serde_json::from_slice(utf8(raw)).map_err(|_| Rejection::Manifest)?;
        manifest.version_parts = version(&manifest.version).map_err(|_| Rejection::Manifest)?;
        require(
            manifest.schema == 1
                && manifest.product == "vantare-native"
                && manifest.candidate
                && manifest.architecture == "windows-x64"
                && channel(&manifest.channel)
                && manifest.data_schema == "opaque-v1"
                && hex(&manifest.source_sha, 40)
                && matches!(manifest.build_profile.as_str(), "Debug" | "Release")
                && matches!(manifest.engine, None | Some(1 | 2)),
            Rejection::Manifest,
        )?;
        let mut names = HashSet::new();
        require(!manifest.files.is_empty(), Rejection::Inventory)?;
        for file in &manifest.files {
            require(
                safe_member(&file.path)
                    && names.insert(file.path.to_ascii_lowercase())
                    && hex(&file.sha256, 64),
                Rejection::Inventory,
            )?;
        }
        manifest.sha256 = format!("{:x}", Sha256::digest(raw));
        Ok(manifest)
    }
    pub fn sha256(&self) -> &str {
        &self.sha256
    }
    pub fn engine(&self) -> u32 {
        self.engine.unwrap_or(1)
    }
    pub(super) fn bound(
        root: &Path,
        reference: &Generation,
        expected: &str,
    ) -> Result<Self, ReadError> {
        let directory = root.join("generations").join(&reference.generation);
        let manifest = Self::authenticated(&directory, reference, expected)?;
        let data = directory.join("data");
        reject_links(&data).map_err(|_| ReadError::Invalid("Ruta de datos no válida"))?;
        let is_folder = match patient(&data, || fs::metadata(&data)) {
            Ok(metadata) => metadata.is_dir(),
            Err(error) if error.kind() == io::ErrorKind::NotFound => false,
            Err(error) => return Err(error.into()),
        };
        require(is_folder, Rejection::Binding)?;
        Ok(manifest)
    }
    pub(super) fn authenticated(
        directory: &Path,
        reference: &Generation,
        expected: &str,
    ) -> Result<Self, ReadError> {
        require(reference.valid(), Rejection::Reference)?;
        let manifest = Self::read(&directory.join("manifest.json"))?;
        require(
            reference.manifest_sha256.as_deref() == Some(manifest.sha256()),
            Rejection::Binding,
        )?;
        require(manifest.channel == expected, Rejection::Manifest)?;
        Ok(manifest)
    }
    /// Los ejecutables sin los que Vantare no abre siguen en su sitio: un
    /// antivirus se los lleva sin avisar.
    pub(super) fn essentials(&self, directory: &Path) -> Result<(), ReadError> {
        const NAMES: [&str; 6] = [
            "bin/vantare.exe",
            "bin/vantare-core.exe",
            "bin/vantare-services.exe",
            "bin/vantare-hub.exe",
            "bin/vantare-motor.exe",
            "hub-ui/vantare-hub-ui.exe",
        ];
        for file in &self.files {
            if NAMES
                .iter()
                .any(|name| file.path.eq_ignore_ascii_case(name))
            {
                let target = directory.join(&file.path);
                patient(&target, || fs::metadata(&target))?;
            }
        }
        Ok(())
    }
    pub(super) fn installed(&self, directory: &Path, verify_files: bool) -> Result<(), ReadError> {
        let members: HashSet<_> = self
            .files
            .iter()
            .map(|file| file.path.to_ascii_lowercase())
            .collect();
        for (path, is_directory) in walk(directory, true)? {
            if is_directory {
                continue;
            }
            let relative = path
                .strip_prefix(directory)
                .map_err(|_| ReadError::Invalid("Ruta ajena"))?
                .to_string_lossy()
                .replace('\\', "/")
                .to_ascii_lowercase();
            require(
                relative == "manifest.json" || members.contains(&relative),
                "Archivo instalado no enumerado en el manifiesto",
            )?;
        }
        if verify_files {
            for file in &self.files {
                let target = directory.join(&file.path);
                require(
                    patient(&target, || fs::metadata(&target))?.len() == file.size
                        && hash_file(&target)? == file.sha256,
                    "Integridad incorrecta",
                )?;
                if Path::new(&file.path)
                    .extension()
                    .and_then(|extension| extension.to_str())
                    .is_some_and(|extension| extension.eq_ignore_ascii_case("exe"))
                {
                    verify_pe(&target)?;
                    let name = target
                        .file_name()
                        .and_then(|name| name.to_str())
                        .ok_or(ReadError::Invalid("Nombre inválido"))?;
                    let sidecar = directory.join(format!("{}.sha256", file.path));
                    require(
                        patient(&sidecar, || fs::read_to_string(&sidecar))?
                            == format!("{}  {name}\n", file.sha256),
                        "Sidecar incorrecto",
                    )?;
                }
            }
        }
        Ok(())
    }
}

/// Names are authorized by the bound manifest, never by an installer catalogue.
pub fn safe_member(path: &str) -> bool {
    !path.eq_ignore_ascii_case("manifest.json")
        && path.split('/').all(|segment| {
            let stem = segment.split('.').next().unwrap_or("").to_ascii_uppercase();
            let device = matches!(stem.as_str(), "CON" | "PRN" | "AUX" | "NUL")
                || ((stem.starts_with("COM") || stem.starts_with("LPT"))
                    && stem.len() == 4
                    && matches!(stem.as_bytes()[3], b'1'..=b'9'));
            if device {
                return false;
            }
            !segment.eq_ignore_ascii_case("data")
                && segment.split('.').all(|part| {
                    !part.is_empty()
                        && part
                            .bytes()
                            .all(|byte| byte.is_ascii_alphanumeric() || matches!(byte, b'_' | b'-'))
                })
        })
}

/// `retained-data.json` dice de quién son los datos conservados. Si no se puede
/// leer, nadie los adopta ni limpia restos a su lado (#2817): se dice así, sin
/// tocar nada, en el Setup, el desinstalador y el registro de la limpieza.
pub(super) const RETAINED_UNREADABLE: &str = "No se puede leer retained-data.json, el archivo que dice de quién son los datos guardados en esta carpeta. No se ha borrado nada y tus datos siguen ahí. Instala en otra carpeta o escribe a soporte";

#[derive(Clone, Debug, Deserialize)]
#[serde(deny_unknown_fields)]
pub(super) struct Retained {
    schema: u32,
    pub generation: String,
    pub version: String,
    /// Producto dueño de los datos (#2812). Beta no lo escribe: así los Setup
    /// beta publicados siguen leyendo su documento, y uno sin canal es de beta.
    #[serde(default)]
    channel: Option<String>,
    #[serde(skip)]
    pub version_parts: [u16; 3],
}
impl Retained {
    pub fn channel(&self) -> &str {
        self.channel
            .as_deref()
            .unwrap_or(super::product::UNDECLARED_CHANNEL)
    }
}
#[derive(Debug, Default)]
pub struct Installation {
    pub state: Option<State>,
    pub manifest: Option<Manifest>,
    pub data_path: PathBuf,
    pub previous_warning: Option<&'static str>,
    pub previous_manifest: Option<Manifest>,
    /// Por qué no hay `previous_manifest` habiendo una referencia anterior.
    pub previous_error: Option<ReadError>,
    /// Por qué no hay `manifest` en una lectura tolerante.
    pub active_error: Option<ReadError>,
    recorded_version: Option<String>,
    pub(super) original_state: Option<Value>,
    pub(super) retained: Option<Retained>,
}
/// El `retained-data.json` de la raíz, si lo hay; uno que no vale es un error.
pub(super) fn read_retained(root: &Path) -> Result<Option<Retained>, ReadError> {
    let path = root.join("retained-data.json");
    if !path.try_exists()? {
        return Ok(None);
    }
    let mut saved: Retained = serde_json::from_slice(utf8(&bytes(&path)?))
        .map_err(|_| ReadError::Invalid(RETAINED_UNREADABLE))?;
    saved.version_parts =
        version(&saved.version).map_err(|_| ReadError::Invalid(RETAINED_UNREADABLE))?;
    require(
        saved.schema == 1
            && hex(&saved.generation, 32)
            && saved.channel.as_deref().is_none_or(channel),
        RETAINED_UNREADABLE,
    )?;
    Ok(Some(saved))
}
pub(super) struct StateDocument {
    pub(super) state: State,
    original: Value,
    pub(super) previous_present: bool,
    pub(super) warning: Option<&'static str>,
}
fn require(valid: bool, reason: impl Into<ReadError>) -> Result<(), ReadError> {
    if valid { Ok(()) } else { Err(reason.into()) }
}
fn bytes(path: &Path) -> Result<Vec<u8>, ReadError> {
    reject_links(path).map_err(|_| ReadError::Invalid("Ruta de instalación no válida"))?;
    let read = patient(path, || {
        let file = fs::File::open(path)?;
        if !file.metadata()?.is_file() {
            return Ok(None);
        }
        let mut raw = Vec::new();
        file.take(65537).read_to_end(&mut raw)?;
        Ok(Some(raw))
    })?;
    let raw = read.ok_or(ReadError::Invalid("Se requiere un archivo regular"))?;
    require(raw.len() <= 65536, "Documento demasiado grande")?;
    Ok(raw)
}
fn utf8(raw: &[u8]) -> &[u8] {
    raw.strip_prefix(&[0xef, 0xbb, 0xbf]).unwrap_or(raw)
}
pub(super) fn read_state(root: &Path) -> Result<Option<StateDocument>, ReadError> {
    let raw = match bytes(&root.join("state.json")) {
        Ok(raw) => raw,
        Err(ReadError::Io(error)) if error.kind() == io::ErrorKind::NotFound => return Ok(None),
        Err(error) => return Err(error),
    };
    let original: Value = serde_json::from_slice(utf8(&raw)).map_err(|_| Rejection::State)?;
    require(
        original.is_object() && original["active"].is_object(),
        Rejection::State,
    )?;
    let mut active = original.clone();
    let previous = active["previous"].take();
    let mut state: State = serde_json::from_value(active).map_err(|_| Rejection::State)?;
    require(
        state.schema == 1 && state.product == "vantare-native" && channel(&state.channel),
        Rejection::State,
    )?;
    require(hex(&state.active.generation, 32), Rejection::Reference)?;
    let mut warning = None;
    if !previous.is_null() {
        match serde_json::from_value(previous) {
            Ok(reference) => state.previous = Some(reference),
            Err(_) => warning = Some("previous-corrupt"),
        }
    }
    Ok(Some(StateDocument {
        state,
        previous_present: original.get("previous").is_some(),
        original,
        warning,
    }))
}

pub fn hash_file(path: &Path) -> Result<String, ReadError> {
    reject_links(path).map_err(|_| ReadError::Invalid("Ruta de instalación no válida"))?;
    Ok(patient(path, || {
        let mut hash = Sha256::new();
        io::copy(&mut fs::File::open(path)?, &mut hash)?;
        Ok(format!("{:x}", hash.finalize()))
    })?)
}

pub(super) fn verify_pe(path: &Path) -> Result<(), ReadError> {
    let mut file = patient(path, || fs::File::open(path))?;
    let length = file.metadata()?.len();
    require(length >= 64, "Binario sin cabecera MZ")?;
    let mut header = [0; 64];
    file.read_exact(&mut header)?;
    require(header.starts_with(b"MZ"), "Binario sin cabecera MZ")?;
    let offset = u64::from(u32::from_le_bytes([
        header[60], header[61], header[62], header[63],
    ]));
    require(offset <= length - 6, "Cabecera PE fuera del archivo")?;
    file.seek(SeekFrom::Start(offset))?;
    let mut signature = [0; 6];
    file.read_exact(&mut signature)?;
    require(
        signature == *b"PE\0\0\x64\x86",
        "Se requiere PE Windows x64",
    )
}

pub(super) fn walk(root: &Path, skip_data: bool) -> Result<Vec<(PathBuf, bool)>, ReadError> {
    walk_leaving(root, skip_data, None)
}
/// The whole installation, except its entry `recordings` (ADR 0111, T2b):
/// whatever the user put there, a link or a junction included, is neither
/// checked, entered nor followed. Only that name, and only at the root.
pub(super) fn walk_installation(root: &Path) -> Result<Vec<(PathBuf, bool)>, ReadError> {
    walk_leaving(root, false, Some("recordings"))
}
fn walk_leaving(
    root: &Path,
    skip_data: bool,
    own: Option<&str>,
) -> Result<Vec<(PathBuf, bool)>, ReadError> {
    let mut pending = vec![root.to_path_buf()];
    let mut files = Vec::new();
    while let Some(directory) = pending.pop() {
        let top = directory == root;
        for entry in patient(&directory, || fs::read_dir(&directory))? {
            let entry = entry?;
            let path = entry.path();
            if own.is_some_and(|name| top && entry.file_name().eq_ignore_ascii_case(name)) {
                continue;
            }
            require(
                !entry
                    .file_name()
                    .to_string_lossy()
                    .to_ascii_lowercase()
                    .starts_with(".env"),
                "Árbol .env rechazado antes de leerlo",
            )?;
            reject_links(&path).map_err(|_| ReadError::Invalid("Árbol con reparse point"))?;
            let in_data = skip_data && path == root.join("data");
            let is_directory = entry.file_type()?.is_dir();
            if is_directory && !in_data {
                pending.push(path.clone());
            }
            if !in_data {
                files.push((path, is_directory));
            }
        }
    }
    Ok(files)
}

impl Installation {
    pub fn read(root: &Path) -> Result<Self, ReadError> {
        Self::read_inner(root, true)
    }
    /// Para volver atrás y para el Setup: una versión activa dañada no impide
    /// leer el resto; su fallo queda en `active_error`.
    pub fn read_tolerant(root: &Path) -> Result<Self, ReadError> {
        Self::read_inner(root, false)
    }
    fn read_inner(root: &Path, inspect_active: bool) -> Result<Self, ReadError> {
        let mut view = Self {
            data_path: root.join("generations"),
            ..Self::default()
        };
        let Some(document) = read_state(root)? else {
            if let Some(saved) = read_retained(root)? {
                view.data_path = root
                    .join("generations")
                    .join(&saved.generation)
                    .join("data");
                view.retained = Some(saved);
            }
            return Ok(view);
        };
        require(document.previous_present, Rejection::MissingPrevious)?;
        let state = document.state;
        view.data_path = root
            .join("generations")
            .join(&state.active.generation)
            .join("data");
        match Manifest::bound(root, &state.active, &state.channel) {
            Ok(manifest) => view.manifest = Some(manifest),
            Err(error) if inspect_active => return Err(error),
            Err(error) => {
                view.recorded_version = recorded_version(root, &state.active);
                view.active_error = Some(error);
            }
        }
        view.previous_warning = document.warning;
        if let Some(previous) = &state.previous {
            if previous.generation == state.active.generation {
                view.previous_warning = Some("previous-corrupt");
            } else {
                let cached = Manifest::bound(root, previous, &state.channel);
                match cached {
                    Ok(manifest) => view.previous_manifest = Some(manifest),
                    Err(error) => view.reject_previous(error),
                }
            }
        }
        view.original_state = Some(document.original);
        view.state = Some(state);
        if inspect_active {
            view.check_files(root, false)?;
        }
        Ok(view)
    }
    /// Lo que dice `install.json`, sin mirar más.
    #[cfg(all(windows, feature = "write-engine"))]
    pub(super) fn known(root: &Path, doc: &super::ledger::Doc) -> Self {
        Self {
            data_path: root.join(doc.data.as_deref().unwrap_or("generations")),
            recorded_version: doc.active_version().map(String::from),
            ..Self::default()
        }
    }
    /// Reuses decoded/bound manifests. A repair may inspect the active failure
    /// while retaining a verified previous; neither generation is re-read.
    pub fn verify(&mut self, root: &Path) -> Result<(), ReadError> {
        self.check_files(root, true)
    }
    fn check_files(&mut self, root: &Path, verify_files: bool) -> Result<(), ReadError> {
        let Some(state) = &self.state else {
            return Ok(());
        };
        let active = match &self.manifest {
            Some(manifest) => manifest.installed(
                &root.join("generations").join(&state.active.generation),
                verify_files,
            ),
            None => Err(ReadError::Invalid("Falta manifiesto activo")),
        };
        if let (Some(reference), Some(manifest)) = (&state.previous, &self.previous_manifest)
            && let Err(error) = manifest.installed(
                &root.join("generations").join(&reference.generation),
                verify_files,
            )
        {
            self.reject_previous(error);
        }
        active
    }
    fn reject_previous(&mut self, error: ReadError) {
        self.previous_warning = Some(if matches!(error, ReadError::Io(_)) {
            "previous-unreadable"
        } else {
            "previous-corrupt"
        });
        self.previous_manifest = None;
        self.previous_error = Some(error);
    }
    pub fn usable_previous(&self) -> Option<&Generation> {
        self.previous_manifest.as_ref()?;
        self.state.as_ref()?.previous.as_ref()
    }
    pub fn installed_version(&self) -> Option<&str> {
        self.manifest
            .as_ref()
            .map(|manifest| manifest.version.as_str())
            .or(self.recorded_version.as_deref())
    }
}
/// Sin manifiesto activo legible, solo vale lo que habla de ESA generación: el
/// marcador que la nombra y el recurso de su propio `vantare.exe`.
pub(super) fn recorded_version(root: &Path, active: &Generation) -> Option<String> {
    let marker = bytes(&root.join("boot-pending.json"))
        .ok()
        .and_then(|raw| serde_json::from_slice::<Value>(utf8(&raw)).ok())
        .filter(|marker| {
            marker["stagedGeneration"] == active.generation.as_str()
                && marker["manifestSha256"].as_str() == active.manifest_sha256.as_deref()
        })
        .and_then(|marker| marker["version"].as_str().map(str::to_owned));
    let recorded = marker;
    #[cfg(all(windows, feature = "write-engine"))]
    let recorded = recorded.or_else(|| {
        super::windows::file_version(
            &root
                .join("generations")
                .join(&active.generation)
                .join("bin/vantare.exe"),
        )
    });
    recorded.filter(|recorded| version(recorded).is_ok())
}

#[cfg(test)]
mod member_tests {
    #[test]
    fn arbitrary_safe_members_are_allowed_but_data_and_escapes_are_not() {
        assert!(super::safe_member("assets/new-resource.bin"));
        for path in [
            "data/user.json",
            "../outside",
            "/rooted",
            "C:/rooted",
            ".env",
            "bin//a.exe",
            "manifest.json",
            "bin/CON.txt",
            "bin/LPT1.exe",
        ] {
            assert!(!super::safe_member(path), "{path}");
        }
    }
}

// ADR 0111 T2b: solo el recorrido de la instalación entera deja en paz a
// `recordings`. Cualquier otro (una generación, sus datos, un árbol que se
// borra) sigue rechazando un enlace con ese nombre en su primer nivel.
#[cfg(all(test, windows))]
mod walk_tests {
    struct LinkGuard(std::path::PathBuf);

    impl Drop for LinkGuard {
        // Quita el enlace sin seguirlo, también si el test falla antes de su limpieza.
        fn drop(&mut self) {
            let _ = std::fs::remove_dir(&self.0);
        }
    }

    #[test]
    fn only_the_installation_walk_leaves_recordings_alone() {
        let name = format!("vantare-walk-{}", std::process::id());
        let base = std::env::temp_dir().join(name);
        let (tree, outside) = (base.join("arbol"), base.join("fuera"));
        for folder in [&tree, &outside] {
            std::fs::create_dir_all(folder).unwrap();
        }
        std::fs::write(outside.join("mio.txt"), b"mine").unwrap();
        std::os::windows::fs::symlink_dir(&outside, tree.join("recordings")).unwrap();
        let _recordings = LinkGuard(tree.join("recordings"));
        assert!(super::walk(&tree, false).is_err());
        assert!(super::walk(&tree, true).is_err());
        let nothing: Vec<(std::path::PathBuf, bool)> = Vec::new();
        assert_eq!(super::walk_installation(&tree).unwrap(), nothing);
        std::fs::remove_dir(tree.join("recordings")).unwrap();
        std::fs::remove_dir_all(base).unwrap();
    }
}
