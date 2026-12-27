//! Propietario único de una DB de series v1/v2. No se enlaza desde UI/IPC/Core.

use std::io::{self, BufRead, Write};
use std::path::{Path, PathBuf};

use duckdb::{Config, Connection, params};
use serde_json::{Value, json};
use vantare_runtime::flows::{LossCause, MAX_CHUNK_BYTES, SeriesAnalysis, SeriesChunk};
mod inspection;
mod lap_cache;
mod metadata;

pub type Result<T> = std::result::Result<T, Box<dyn std::error::Error + Send + Sync>>;

/// Bloque que salta índices sin declarar exactamente los que faltan (#2949).
#[derive(Debug, PartialEq, Eq)]
struct IncoherentGap {
    watermark: u64,
    index: u64,
    lost_before: u64,
}

impl std::fmt::Display for IncoherentGap {
    fn fmt(&self, formatter: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        write!(
            formatter,
            "bloque {} tras {} declara lost_before {}",
            self.index, self.watermark, self.lost_before
        )
    }
}

impl std::error::Error for IncoherentGap {}
const SCHEMA_V1: &str = "vantare.series-db.v1";
const SCHEMA: &str = "vantare.series-db.v2";
const MAX_REQUEST_BYTES: usize = MAX_CHUNK_BYTES + 128;
use vantare_runtime::flows::MAX_STORAGE_PAGE_CHUNKS as MAX_PAGE_CHUNKS;
/// Bloques por consulta de rango al reanudar (#2948). Solo acota la consulta:
/// la decodificación y el análisis siguen en tandas de `MAX_PAGE_CHUNKS`.
const RESUME_WINDOW: u64 = 1024;
/// Filas por grupo al escribir. Con las 122 880 de serie, cada punto de control
/// reescribe todos los bloques y el parón crece con la grabación. `DuckDB` no lo
/// guarda en el archivo: hay que pedirlo en cada apertura.
const ROW_GROUP_ROWS: u32 = 2048;

/// El modo histórico se conserva para los consumidores de la misma generación.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum OpenMode {
    Legacy,
    ReadOnly,
    Create,
    Resume,
}

fn temporary_database(path: &Path) -> io::Result<PathBuf> {
    let name = path
        .file_name()
        .ok_or_else(|| io::Error::new(io::ErrorKind::InvalidInput, "falta nombre de grabación"))?;
    let mut next = 0_u64;
    loop {
        let mut temporary = name.to_os_string();
        temporary.push(format!(".creating-{}-{next}", std::process::id()));
        let directory = path.with_file_name(temporary);
        // El directorio exclusivo reserva el nombre antes de que DuckDB cree
        // su fichero; no abrir un fichero vacío previamente creado por otro.
        match std::fs::create_dir(&directory) {
            Ok(()) => return Ok(directory.join("recording.duckdb")),
            Err(error) if error.kind() == io::ErrorKind::AlreadyExists => {
                next = next.checked_add(1).ok_or_else(|| {
                    io::Error::new(io::ErrorKind::AlreadyExists, "nombres temporales agotados")
                })?;
            }
            Err(error) => return Err(error),
        }
    }
}

fn require_missing(path: &Path) -> io::Result<()> {
    match std::fs::symlink_metadata(path) {
        Ok(_) => Err(io::Error::new(
            io::ErrorKind::AlreadyExists,
            "grabación o WAL existente",
        )),
        Err(error) if error.kind() == io::ErrorKind::NotFound => Ok(()),
        Err(error) => Err(error),
    }
}

fn wal_path(path: &Path) -> PathBuf {
    let mut wal = path.as_os_str().to_os_string();
    wal.push(".wal");
    wal.into()
}

fn cleanup_temporary(temporary: &Path) {
    // Solo el alias y directorio reservados por esta creación; nunca un barrido.
    if let Err(error) = std::fs::remove_file(temporary) {
        let _written = writeln!(
            io::stderr(),
            "limpiar temporal {}: {error}",
            temporary.display()
        );
    }
    if let Some(directory) = temporary.parent()
        && let Err(error) = std::fs::remove_dir(directory)
    {
        let _written = writeln!(
            io::stderr(),
            "limpiar directorio temporal {}: {error}",
            directory.display()
        );
    }
}

fn create_database(path: &Path) -> Result<()> {
    require_missing(path)?;
    require_missing(&wal_path(path))?;
    let temporary = temporary_database(path)?;
    // Ante fallo no recuperable o caída se conserva el temporal, sin reparación.
    let store = Store::open(&temporary, false)?;
    store.connection.execute_batch("CHECKPOINT")?;
    store.connection.close().map_err(|(_, error)| error)?;
    require_missing(&wal_path(&temporary))?;
    std::fs::OpenOptions::new()
        .write(true)
        .open(&temporary)?
        .sync_all()?;
    #[cfg(test)]
    tests::creation_step("before-publish");
    // hard_link crea el destino de forma atómica y falla si YA existe,
    // incluso si otro creador ganó después de symlink_metadata. A diferencia
    // de rename en Unix, nunca reemplaza. No se copia ni renombra una DB viva.
    // Si el volumen no soporta enlaces duros, falla conservando el temporal.
    if let Err(error) =
        require_missing(&wal_path(path)).and_then(|()| std::fs::hard_link(&temporary, path))
    {
        if error.kind() == io::ErrorKind::AlreadyExists {
            cleanup_temporary(&temporary);
        }
        return Err(error.into());
    }
    #[cfg(test)]
    tests::creation_step("after-publish");
    // Publicar ya tuvo éxito: la limpieza es de mejor esfuerzo y no impide RW.
    // Si queda un alias, es diagnóstico; no se abre como otra grabación.
    cleanup_temporary(&temporary);
    Ok(())
}

enum Format {
    V1,
    V2,
}

struct Store {
    connection: Connection,
    read_only: bool,
    format: Format,
    watermark: u64,
    finished: bool,
    attempted: u64,
    analysis: SeriesAnalysis,
    failed: bool,
    /// Motivo anotado de las pérdidas (#2916); `None` si no hay nada anotado.
    cause: Option<LossCause>,
    /// Suma de `lost_before` de lo guardado. Solo se cuenta al escribir.
    lost: u64,
    lap_state: Option<lap_cache::Saved>,
    /// `summaries` ya comprobó en esta conexión la huella de `lap_summary`.
    laps_verified: std::cell::Cell<bool>,
}

impl Store {
    fn open(path: &Path, read_only: bool) -> Result<Self> {
        Self::open_with_creation(path, read_only, true)
    }

    fn open_with_creation(path: &Path, read_only: bool, create_if_missing: bool) -> Result<Self> {
        let mut store = Self::connect(path, read_only, create_if_missing)?;
        // Consultas históricas no recorren toda la sesión al abrir.
        if read_only {
            store.cause = store.recorded_cause()?;
            return Ok(store);
        }
        store.lap_state = match lap_cache::restore(&mut store) {
            Ok(Some(state)) => Some(state),
            Ok(None) => {
                store.scan_by_windows()?;
                None
            }
            Err(error) => {
                let _written = writeln!(io::stderr(), "reconstruir resumen de vueltas: {error}");
                lap_cache::rebuild(&mut store)?
            }
        };
        // Un binario anterior ignora las columnas aditivas porque lee y
        // actualiza `series_meta` por nombre de columna.
        if store.records_cause() {
            store.connection.execute_batch(
                "ALTER TABLE series_meta ADD COLUMN IF NOT EXISTS loss_cause VARCHAR",
            )?;
        }
        store.cause = store.recorded_cause()?;
        Ok(store)
    }

    /// Abre y valida los metadatos y el watermark, sin recorrer la serie.
    fn connect(path: &Path, read_only: bool, create_if_missing: bool) -> Result<Self> {
        let exists = path.exists();
        if !exists && (read_only || !create_if_missing) {
            return Err(io::Error::new(io::ErrorKind::NotFound, "DB histórica inexistente").into());
        }
        // Inspección sin permiso de escribir antes de abrir DB existentes RW:
        // ni el engine puede migrar/checkpointar originales Go/LMU ajenos.
        if exists && !read_only {
            let preview = Connection::open_with_flags(path, configuration(true)?)?;
            let schema: String = preview.query_row(
                "SELECT schema_version FROM series_meta WHERE singleton",
                [],
                |row| row.get(0),
            )?;
            if schema != SCHEMA && schema != SCHEMA_V1 {
                return Err("versión de almacenamiento desconocida".into());
            }
        }
        let mut connection = if read_only {
            Connection::open_with_flags(path, configuration(true)?)?
        } else {
            open_writer(path)?
        };
        if !exists {
            #[cfg(test)]
            tests::creation_step("before-meta");
            let tx = connection.transaction()?;
            tx.execute_batch("CREATE TABLE series_meta (singleton BOOLEAN PRIMARY KEY CHECK(singleton), schema_version VARCHAR NOT NULL, watermark UBIGINT NOT NULL, finished BOOLEAN NOT NULL, attempted UBIGINT NOT NULL, loss_cause VARCHAR, lap_state VARCHAR); CREATE TABLE series_chunks (idx UBIGINT PRIMARY KEY, payload BLOB NOT NULL CHECK(octet_length(payload) <= 32768));")?;
            tx.execute_batch(metadata::TABLES)?;
            tx.execute(
                "INSERT INTO series_meta VALUES (true, ?, 0, false, 0, NULL, NULL)",
                [SCHEMA],
            )?;
            lap_cache::initialize(&tx)?;
            tx.commit()?;
            #[cfg(test)]
            tests::creation_step("after-meta");
        }
        // No inicializar ni migrar archivos ajenos, aunque sean DuckDB válidos.
        let (schema, watermark, finished, attempted): (String, u64, bool, u64) = connection.query_row(
            "SELECT schema_version, watermark, finished, attempted FROM series_meta WHERE singleton",
            [],
            |row| Ok((row.get(0)?, row.get(1)?, row.get(2)?, row.get(3)?)),
        )?;
        if schema != SCHEMA && schema != SCHEMA_V1 {
            return Err("versión de almacenamiento desconocida".into());
        }
        let maximum: u64 = connection.query_row(
            "SELECT coalesce(max(idx), 0)::UBIGINT FROM series_chunks",
            [],
            |row| row.get(0),
        )?;
        if maximum != watermark || (finished && attempted < watermark) {
            return Err("watermark inconsistente; preservar DB para diagnóstico".into());
        }
        let analysis = SeriesAnalysis::new(2)?;
        Ok(Self {
            connection,
            read_only,
            format: if schema == SCHEMA {
                Format::V2
            } else {
                Format::V1
            },
            watermark,
            finished,
            attempted,
            analysis,
            failed: false,
            cause: None,
            lost: 0,
            lap_state: None,
            laps_verified: std::cell::Cell::new(false),
        })
    }

    fn scan_by_windows(&mut self) -> Result<()> {
        scan_windows(&self.connection, self.watermark, |batch| {
            absorb(&mut self.analysis, &mut self.lost, batch)
        })
    }

    /// Lectura por páginas de 16 anterior a #2948, conservada como oráculo
    /// para comprobar que la lectura por ventanas es idéntica.
    #[cfg(test)]
    fn scan_by_pages(&mut self) -> Result<()> {
        let mut after = 0;
        loop {
            let page = self.page(after, MAX_PAGE_CHUNKS)?;
            if page.is_empty() {
                break;
            }
            for chunk in page {
                self.analysis.consume(&chunk)?;
                tests::consumed(chunk.index);
                self.lost = self.lost.saturating_add(chunk.lost_before);
                after = chunk.index;
            }
        }
        Ok(())
    }

    /// Solo se anota al escribir una v2: v1 se sigue abriendo sin migrarla.
    fn records_cause(&self) -> bool {
        !self.read_only && matches!(self.format, Format::V2)
    }

    /// La base ya declara pérdidas: en medio o en la cola de un cierre.
    fn lossy(&self) -> bool {
        self.lost > 0 || (self.finished && self.attempted > self.watermark)
    }

    /// Lo anotado en la base. `None` si no hay nada o la base es anterior a la
    /// columna: nunca se deduce. Un texto que no se conoce es `Unknown`.
    fn recorded_cause(&self) -> Result<Option<LossCause>> {
        let columns: i64 = self.connection.query_row(
            "SELECT count(*) FROM duckdb_columns() WHERE database_name = current_database() AND schema_name = current_schema() AND table_name = 'series_meta' AND column_name = 'loss_cause'",
            [],
            |row| row.get(0),
        )?;
        if columns == 0 {
            return Ok(None);
        }
        let name: Option<String> = self.connection.query_row(
            "SELECT loss_cause FROM series_meta WHERE singleton",
            [],
            |row| row.get(0),
        )?;
        Ok(name.map(|name| LossCause::from_name(&name).unwrap_or(LossCause::Unknown)))
    }

    /// El motivo que describe todas las pérdidas de la base tras una orden que
    /// declara más (`adds`) y llega con `sent`, acumulado por el productor.
    /// Nunca se deduce: lo que ya faltaba sin motivo anotado (grabación de un
    /// binario anterior) o lo que llega sin él deja el conjunto en `Unknown`.
    fn cause_after(&self, adds: bool, sent: Option<LossCause>) -> Option<LossCause> {
        if !self.records_cause() || !(self.lossy() || adds) {
            return self.cause;
        }
        let before = self.cause.or(self.lossy().then_some(LossCause::Unknown));
        let now = sent.or(adds.then_some(LossCause::Unknown));
        before.into_iter().chain(now).reduce(LossCause::merge)
    }

    fn page(&self, after: u64, limit: usize) -> Result<Vec<SeriesChunk>> {
        if !(1..=MAX_PAGE_CHUNKS).contains(&limit) {
            return Err("página fuera de límites".into());
        }
        let mut statement = self.connection.prepare("SELECT idx, CASE WHEN octet_length(payload) <= 32768 THEN payload ELSE NULL END FROM series_chunks WHERE idx > ? ORDER BY idx LIMIT ?")?;
        let rows = statement.query_map(params![after, u64::try_from(limit)?], |row| {
            Ok((row.get::<_, u64>(0)?, row.get::<_, Vec<u8>>(1)?))
        })?;
        let mut chunks = Vec::with_capacity(limit);
        for row in rows {
            let (index, payload) = row?;
            let chunk = decode_chunk(index, &payload)?;
            chunks.push(chunk);
        }
        Ok(chunks)
    }

    fn append(&mut self, chunk: &SeriesChunk, sent: Option<LossCause>) -> Result<u64> {
        if self.read_only {
            return Err("histórico read-only".into());
        }
        if self.failed {
            return Err("transacción incierta; reabrir antes de continuar".into());
        }
        let payload = chunk.to_bytes()?;
        if chunk.index <= self.watermark {
            let previous: Vec<u8> = self.connection.query_row(
                "SELECT payload FROM series_chunks WHERE idx = ?",
                [chunk.index],
                |row| row.get(0),
            )?;
            if previous != payload {
                return Err("índice repetido con contenido distinto".into());
            }
            return Ok(self.watermark);
        }
        if self.finished {
            return Err("grabación ya finalizada; usar una DB nueva".into());
        }
        // Antes de tocar nada: confirmar una pérdida mal declarada dejaría un
        // hueco silencioso (#2949) o una grabación que Análisis no lee (#3010).
        if !lap_cache::valid_loss(self.watermark, chunk) {
            return Err(IncoherentGap {
                watermark: self.watermark,
                index: chunk.index,
                lost_before: chunk.lost_before,
            }
            .into());
        }
        let cause = self.cause_after(chunk.lost_before > 0, sent);
        let previously_active = lap_cache::active_first(&self.analysis);
        self.analysis.consume(chunk)?;
        // Si SQL/COMMIT falla, el estado en memoria ya no describe la DB.
        // Fallar cerrado: solo reabrir recupera el último prefijo confirmado.
        self.failed = true;
        let tx = self.connection.transaction()?;
        // Mismas dos sentencias por chunk; reutilizar el plan del binding,
        // sin volver a preparar SQL en cada entrega (fuera de adquisición).
        let mut saved = self.lap_state.clone();
        if let Some(state) = saved.as_mut() {
            let hash: u64 = tx
                .prepare_cached(
                    "INSERT INTO series_chunks VALUES (?, ?) RETURNING hash(idx, payload)",
                )?
                .query_row(params![chunk.index, payload], |row| row.get(0))?;
            state.fingerprint ^= hash;
            state.advance(&self.analysis, chunk);
            lap_cache::save_laps(&tx, &self.analysis, previously_active, chunk.index, true)?;
        } else {
            tx.prepare_cached("INSERT INTO series_chunks VALUES (?, ?)")?
                .execute(params![chunk.index, payload])?;
        }
        if self.lap_state.is_some() {
            tx.prepare_cached(
                "UPDATE series_meta SET watermark = ?, lap_state = ? WHERE singleton",
            )?
            .execute(params![
                chunk.index,
                saved.as_ref().map(lap_cache::Saved::encode)
            ])?;
        } else {
            tx.prepare_cached("UPDATE series_meta SET watermark = ? WHERE singleton")?
                .execute([chunk.index])?;
        }
        // En la misma transacción que declara la pérdida; solo si cambia.
        if cause != self.cause {
            record_cause(&tx, cause)?;
        }
        tx.commit()?;
        // El cliente nunca recibe watermark adelantado a un COMMIT efectivo.
        self.watermark = chunk.index;
        self.lap_state = saved;
        self.cause = cause;
        self.lost = self.lost.saturating_add(chunk.lost_before);
        self.failed = false;
        Ok(self.watermark)
    }

    fn finish(&mut self, attempted: u64, sent: Option<LossCause>) -> Result<()> {
        if self.read_only
            || self.failed
            || attempted < self.watermark
            || (self.finished && attempted != self.attempted)
        {
            return Err("cierre incompatible con estado durable".into());
        }
        // Repetir el cierre no cambia lo anotado.
        let cause = if self.finished {
            self.cause
        } else {
            self.cause_after(attempted > self.watermark, sent)
        };
        self.failed = true;
        let tx = self.connection.transaction()?;
        tx.execute(
            "UPDATE series_meta SET finished=true, attempted=? WHERE singleton",
            [attempted],
        )?;
        if cause != self.cause {
            record_cause(&tx, cause)?;
        }
        tx.commit()?;
        self.finished = true;
        self.attempted = attempted;
        self.cause = cause;
        self.failed = false;
        Ok(())
    }

    fn state(&self, kind: &str) -> Value {
        json!([kind, self.watermark, self.finished, self.attempted])
    }
}

/// Lee rangos sobre la clave primaria y entrega las mismas tandas decodificadas
/// que la lectura por páginas de 16. Los rangos pueden atravesar huecos.
fn scan_windows(
    connection: &Connection,
    watermark: u64,
    consume: impl FnMut(&[SeriesChunk]) -> Result<()>,
) -> Result<()> {
    scan_windows_from(connection, 0, watermark, consume)
}

fn scan_windows_from(
    connection: &Connection,
    mut after: u64,
    watermark: u64,
    mut consume: impl FnMut(&[SeriesChunk]) -> Result<()>,
) -> Result<()> {
    let mut statement = connection.prepare("SELECT idx, CASE WHEN octet_length(payload) <= 32768 THEN payload ELSE NULL END FROM series_chunks WHERE idx > ? AND idx <= ? ORDER BY idx")?;
    let mut batch = Vec::with_capacity(MAX_PAGE_CHUNKS);
    while after < watermark {
        let until = after.saturating_add(RESUME_WINDOW);
        let mut found = false;
        let rows = statement.query_map(params![after, until], |row| {
            Ok((row.get::<_, u64>(0)?, row.get::<_, Vec<u8>>(1)?))
        })?;
        for row in rows {
            let (index, payload) = row?;
            let chunk = decode_chunk(index, &payload)?;
            found = true;
            batch.push(chunk);
            if batch.len() == MAX_PAGE_CHUNKS {
                consume(&batch)?;
                batch.clear();
            }
        }
        after = if found {
            until
        } else {
            // Hueco largo de índices: saltar al siguiente bloque guardado
            // en vez de recorrer ventanas vacías.
            let next: Option<u64> = connection.query_row(
                "SELECT min(idx) FROM series_chunks WHERE idx > ?",
                [until],
                |row| row.get(0),
            )?;
            next.map_or(watermark, |index| index - 1)
        };
    }
    if !batch.is_empty() {
        consume(&batch)?;
    }
    Ok(())
}

fn decode_chunk(index: u64, payload: &[u8]) -> Result<SeriesChunk> {
    #[cfg(test)]
    tests::decoding(index);
    let chunk = SeriesChunk::from_bytes(payload)?;
    if chunk.index != index {
        return Err("índice/payload inconsistente".into());
    }
    Ok(chunk)
}

/// Analiza una tanda ya decodificada.
fn absorb(analysis: &mut SeriesAnalysis, lost: &mut u64, batch: &[SeriesChunk]) -> Result<()> {
    for chunk in batch {
        analysis.consume(chunk)?;
        #[cfg(test)]
        tests::consumed(chunk.index);
        *lost = lost.saturating_add(chunk.lost_before);
    }
    Ok(())
}

fn record_cause(connection: &Connection, cause: Option<LossCause>) -> duckdb::Result<()> {
    connection.execute(
        "UPDATE series_meta SET loss_cause = ? WHERE singleton",
        [cause.map(LossCause::name)],
    )?;
    Ok(())
}

/// El motivo opcional que cierra `append` y `finish`; comandos cerrados.
fn sent_cause(fields: &[Value]) -> Result<Option<LossCause>> {
    match fields {
        [] => Ok(None),
        [Value::String(name)] => LossCause::from_name(name)
            .map(Some)
            .ok_or_else(|| "motivo de pérdida desconocido".into()),
        _ => Err("comando desconocido o campos inválidos".into()),
    }
}

/// Abre para escribir con grupos de `ROW_GROUP_ROWS`. Esa opción solo existe en
/// `ATTACH`: se abre una base vacía en memoria, se cierra el acceso externo
/// dejando solo esta grabación y después se engancha. El archivo nunca se toca
/// con el acceso abierto y el motor no permite reabrirlo.
fn open_writer(path: &Path) -> duckdb::Result<Connection> {
    let text = path
        .to_str()
        .ok_or_else(|| duckdb::Error::InvalidPath(path.to_owned()))?;
    let quoted = |suffix: &str| format!("'{}{suffix}'", text.replace('\'', "''"));
    let config = configuration(false)?
        .enable_external_access(true)?
        // Junto a la grabación, como al abrirla directamente; en memoria sería
        // `.tmp` en la carpeta actual.
        .with("temp_directory", format!("{text}.tmp"))?;
    let connection = Connection::open_in_memory_with_flags(config)?;
    connection.execute_batch(&format!(
        "SET allowed_paths = [{}, {}, {}, {}]; SET enable_external_access = false; ATTACH {} AS recording (ROW_GROUP_SIZE {ROW_GROUP_ROWS}); USE recording;",
        quoted(""),
        quoted(".wal"),
        quoted(".wal.checkpoint"),
        quoted(".wal.recovery"),
        quoted(""),
    ))?;
    Ok(connection)
}

fn configuration(read_only: bool) -> duckdb::Result<Config> {
    Config::default()
        .access_mode(if read_only {
            duckdb::AccessMode::ReadOnly
        } else {
            duckdb::AccessMode::ReadWrite
        })?
        .enable_autoload_extension(false)?
        .enable_external_access(false)?
        .threads(2)?
        .max_memory("256MB")
}

/// Protocolo local de arrays JSON, un frame por línea, comandos cerrados.
/// EOF cierra la conexión. Error termina el proceso sin ACK ni reintento oculto.
pub fn serve(path: &Path, read_only: bool, input: impl BufRead, output: impl Write) -> Result<()> {
    serve_mode(
        path,
        if read_only {
            OpenMode::ReadOnly
        } else {
            OpenMode::Legacy
        },
        input,
        output,
    )
}

/// Crear exige un nombre nuevo; reanudar nunca inicializa una DB ausente.
pub fn serve_mode(
    path: &Path,
    mode: OpenMode,
    mut input: impl BufRead,
    mut output: impl Write,
) -> Result<()> {
    if mode == OpenMode::Create {
        create_database(path)?;
        require_missing(&wal_path(path))?;
    }
    let read_only = mode == OpenMode::ReadOnly;
    let mut store = match Store::open_with_creation(path, read_only, mode == OpenMode::Legacy) {
        Ok(store) => store,
        Err(error) => {
            if read_only {
                respond(&mut output, &inspection::open_error(error.as_ref()))?;
            }
            return Err(error);
        }
    };
    respond(&mut output, &store.state("ready"))?;
    while let Some(bytes) = read_frame(&mut input)? {
        let command: Value = serde_json::from_slice(&bytes)?;
        let fields = command.as_array().ok_or("comando inválido")?;
        let response = match fields.as_slice() {
            [Value::String(name), chunk, cause @ ..] if name == "append" => {
                let cause = sent_cause(cause)?;
                let chunk = SeriesChunk::from_bytes(&serde_json::to_vec(chunk)?)?;
                json!(["ack", store.append(&chunk, cause)?])
            }
            [Value::String(name), event]
                if matches!(name.as_str(), "session-open" | "session-close" | "lap") =>
            {
                metadata::write(&mut store, name, event)?
            }
            [Value::String(name)] if name == "session-summaries" => metadata::sessions(&store)?,
            [Value::String(name), epoch, session] if name == "lap-times" => {
                metadata::laps(&store, epoch, session, &Value::Null, &json!(256))?
            }
            [Value::String(name), epoch, session, after, limit] if name == "lap-times" => {
                metadata::laps(&store, epoch, session, after, limit)?
            }
            [Value::String(name)] if name == "status" => store.state("status"),
            [Value::String(name)] if name == "summaries" && read_only => {
                inspection::summaries(&store)?
            }
            [Value::String(name), before, limit] if name == "older-laps" && read_only => {
                let before = before.as_u64().ok_or("cursor inválido")?;
                let limit = usize::try_from(limit.as_u64().ok_or("límite inválido")?)?;
                lap_cache::older(&store, before, limit)?
            }
            [Value::String(name), after, limit] if name == "plot-page" && read_only => {
                let after = after.as_u64().ok_or("cursor inválido")?;
                let limit = usize::try_from(limit.as_u64().ok_or("límite inválido")?)?;
                inspection::page(&store, after, limit)?
            }
            [Value::String(name), attempted, cause @ ..] if name == "finish" => {
                let attempted = attempted.as_u64().ok_or("intentos inválidos")?;
                store.finish(attempted, sent_cause(cause)?)?;
                store.state("finished")
            }
            [Value::String(name), after, limit] if name == "page" => {
                let after = after.as_u64().ok_or("cursor inválido")?;
                let limit = usize::try_from(limit.as_u64().ok_or("límite inválido")?)?;
                let chunks = store.page(after, limit)?;
                let values = chunks
                    .iter()
                    .map(|chunk| Ok(serde_json::from_slice::<Value>(&chunk.to_bytes()?)?))
                    .collect::<Result<Vec<_>>>()?;
                json!(["page", values])
            }
            [Value::String(name)] if name == "stop" => break,
            _ => return Err("comando desconocido o campos inválidos".into()),
        };
        respond(&mut output, &response)?;
    }
    Ok(())
}

fn read_frame(input: &mut impl BufRead) -> io::Result<Option<Vec<u8>>> {
    let mut bytes = Vec::new();
    let count =
        io::Read::take(input, (MAX_REQUEST_BYTES + 1) as u64).read_until(b'\n', &mut bytes)?;
    if count == 0 {
        return Ok(None);
    }
    if count > MAX_REQUEST_BYTES || bytes.last() != Some(&b'\n') {
        return Err(io::Error::new(
            io::ErrorKind::InvalidData,
            "frame truncado o fuera de límites",
        ));
    }
    bytes.pop();
    Ok(Some(bytes))
}

fn respond(output: &mut impl Write, value: &Value) -> Result<()> {
    serde_json::to_writer(&mut *output, value)?;
    output.write_all(b"\n")?;
    output.flush()?;
    Ok(())
}

#[cfg(test)]
mod tests;
