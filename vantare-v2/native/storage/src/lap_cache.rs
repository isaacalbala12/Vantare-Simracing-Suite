//! Resúmenes derivados. El prefijo confirmado sigue en `series_chunks`.
use duckdb::{Connection, params};
use serde_json::{Value, json};
use vantare_runtime::flows::{ANALYSIS_VERSION, LapSummary};

use super::{Result, SeriesAnalysis, SeriesChunk, Store, inspection, scan_windows_from};

const LAP_SHAPE: u32 = 1;
/// Unos 0,9 MB de respuesta; el Hub admite 2 MB.
const MAX_OLDER_LAPS: usize = 1300;
const TABLE: &str = "
CREATE TABLE IF NOT EXISTS lap_summary (
    first_idx UBIGINT PRIMARY KEY,
    body VARCHAR NOT NULL,
    shape UINTEGER NOT NULL
)";

#[derive(Clone, Default)]
pub(super) struct Saved {
    pub(super) through: u64,
    pub(super) total: u64,
    pub(super) lost: u64,
    active: Option<u64>,
    pub(super) fingerprint: u64,
    duckdb_version: String,
}

impl Saved {
    pub(super) fn encode(&self) -> String {
        json!([
            ANALYSIS_VERSION,
            self.through,
            self.total,
            self.lost,
            self.active,
            self.fingerprint,
            self.duckdb_version,
        ])
        .to_string()
    }

    fn decode(text: &str) -> Option<Self> {
        let value: Value = serde_json::from_str(text).ok()?;
        let [
            version,
            through,
            total,
            lost,
            active,
            fingerprint,
            duckdb_version,
        ] = value.as_array()?.as_slice()
        else {
            return None;
        };
        if version.as_str() != Some(ANALYSIS_VERSION) {
            return None;
        }
        Some(Self {
            through: through.as_u64()?,
            total: total.as_u64()?,
            lost: lost.as_u64()?,
            active: if active.is_null() {
                None
            } else {
                Some(active.as_u64()?)
            },
            fingerprint: fingerprint.as_u64()?,
            duckdb_version: duckdb_version.as_str()?.to_owned(),
        })
    }

    pub(super) fn advance(&mut self, analysis: &SeriesAnalysis, chunk: &SeriesChunk) {
        self.through = chunk.index;
        self.lost = self.lost.saturating_add(chunk.lost_before);
        self.active = active_first(analysis);
        if self.active == Some(chunk.index)
            || analysis
                .recent()
                .back()
                .is_some_and(|lap| lap.first_chunk == chunk.index)
        {
            self.total += 1;
        }
    }
}

pub(super) fn active_first(analysis: &SeriesAnalysis) -> Option<u64> {
    analysis.active().map(|lap| lap.first_chunk)
}

pub(super) fn valid_loss(previous: u64, chunk: &SeriesChunk) -> bool {
    chunk
        .index
        .checked_sub(previous)
        .and_then(|step| step.checked_sub(1))
        == Some(chunk.lost_before)
}

pub(super) fn check_loss(previous: u64, chunk: &SeriesChunk) -> Result<()> {
    if !valid_loss(previous, chunk) {
        return Err(format!("lost_before inconsistente en bloque {}", chunk.index).into());
    }
    Ok(())
}

pub(super) fn read(store: &Store) -> Result<Option<Saved>> {
    let present: bool = store.connection.query_row(
        "SELECT EXISTS(SELECT 1 FROM duckdb_columns() WHERE database_name = current_database() AND schema_name = current_schema() AND table_name = 'series_meta' AND column_name = 'lap_state')",
        [],
        |row| row.get(0),
    )?;
    if !present {
        return Ok(None);
    }
    let (text, duckdb_version): (Option<String>, String) = store.connection.query_row(
        "SELECT lap_state, version() FROM series_meta WHERE singleton",
        [],
        |row| Ok((row.get(0)?, row.get(1)?)),
    )?;
    let Some(text) = text else {
        return Ok(None);
    };
    let state = Saved::decode(&text).ok_or("estado de vueltas ilegible o incompatible")?;
    if state.duckdb_version != duckdb_version {
        return Err("versión de la huella incompatible con DuckDB".into());
    }
    if state.through != store.watermark
        || state.lost > state.through
        || state.total > state.through - state.lost
        || (state.total == 0) != (state.through == 0)
    {
        return Err("estado de vueltas incompatible con watermark".into());
    }
    let (count, compatible, last): (u64, u64, u64) = store.connection.query_row(
        "SELECT count(*)::UBIGINT, count(*) FILTER (WHERE shape = ?)::UBIGINT, coalesce(max(first_idx), 0)::UBIGINT FROM lap_summary",
        [LAP_SHAPE],
        |row| Ok((row.get(0)?, row.get(1)?, row.get(2)?)),
    )?;
    if count != state.total
        || compatible != count
        || last > state.through
        || state
            .active
            .is_some_and(|first| first != last || first == 0)
    {
        return Err("tabla de vueltas incompatible con el estado".into());
    }
    let chunks: u64 = store.connection.query_row(
        "SELECT count(*)::UBIGINT FROM series_chunks WHERE idx > 0",
        [],
        |row| row.get(0),
    )?;
    if chunks != state.through - state.lost {
        return Err("total de pérdidas incompatible con los índices".into());
    }
    Ok(Some(state))
}

/// También detecta cambios en el payload que conservan idx y watermark.
/// `DuckDB` lee el `BLOB` de forma vectorizada, sin parsear cada bloque como JSON.
fn fingerprint(connection: &Connection) -> duckdb::Result<u64> {
    connection.query_row(
        "SELECT coalesce(bit_xor(hash(idx, payload)), 0)::UBIGINT FROM series_chunks WHERE idx > 0",
        [],
        |row| row.get(0),
    )
}

pub(super) fn summaries(store: &Store) -> Result<Option<Value>> {
    let Some(state) = read(store)? else {
        return Ok(None);
    };
    if fingerprint(&store.connection)? != state.fingerprint {
        return Err("bloques incompatibles con la tabla de vueltas".into());
    }
    let limit = inspection::CLOSED_LAPS + usize::from(state.active.is_some());
    let laps = laps(&store.connection, state.through, limit)?;
    store.laps_verified.set(true);
    Ok(Some(inspection::summary_frame(
        store,
        state.total,
        state.lost,
        laps,
    )))
}

/// Las `limit` últimas vueltas que empiezan en `last` o antes, en orden.
fn laps(connection: &Connection, last: u64, limit: usize) -> Result<Vec<Value>> {
    let mut statement = connection.prepare(
        "SELECT first_idx, body FROM lap_summary WHERE first_idx <= ? ORDER BY first_idx DESC LIMIT ?",
    )?;
    let rows = statement.query_map([last, u64::try_from(limit)?], |row| {
        Ok((row.get::<_, u64>(0)?, row.get::<_, String>(1)?))
    })?;
    let mut laps = Vec::new();
    for row in rows {
        let (first, body) = row?;
        let value: Value = serde_json::from_str(&body)?;
        if value["first_chunk"].as_u64() != Some(first) || first == 0 {
            return Err("resumen de vuelta incompatible con su índice".into());
        }
        laps.push(value);
    }
    laps.reverse();
    Ok(laps)
}

/// Las vueltas guardadas anteriores al bloque `before`. Solo tras `summaries`,
/// que es quien comprueba la huella de los bloques: en lectura nadie puede
/// cambiarlos con la base abierta. Sin tabla fiable, el Hub relee los bloques.
pub(super) fn older(store: &Store, before: u64, limit: usize) -> Result<Value> {
    if before == 0 || !(1..=MAX_OLDER_LAPS).contains(&limit) {
        return Err("petición de vueltas fuera de límites".into());
    }
    if !store.laps_verified.get() {
        return Ok(json!(["unsupported", "laps"]));
    }
    let mut laps = laps(&store.connection, before - 1, limit)?;
    inspection::link(&mut laps, Some(before));
    Ok(json!(["older-laps", ANALYSIS_VERSION, laps]))
}

pub(super) fn restore(store: &mut Store) -> Result<Option<Saved>> {
    let Some(state) = read(store)? else {
        return Ok(None);
    };
    if state.through != 0 {
        // La vuelta activa necesita el idx anterior hasta si empieza tras un
        // hueco. Releer ese bloque si existe siembra el análisis canónico.
        let first = state.active.unwrap_or(state.through);
        let anchor = if state.active.is_some() {
            store.connection.query_row(
                "SELECT coalesce(max(idx), 0)::UBIGINT FROM series_chunks WHERE idx < ?",
                [first],
                |row| row.get::<_, u64>(0),
            )?
        } else {
            first
        };
        let mut analysis = SeriesAnalysis::new(2)?;
        let mut previous = 0;
        scan_windows_from(
            &store.connection,
            anchor.saturating_sub(1),
            state.through,
            |batch| {
                for chunk in batch {
                    if chunk.index != anchor {
                        check_loss(previous, chunk)?;
                    }
                    analysis.consume(chunk)?;
                    #[cfg(test)]
                    super::tests::consumed(chunk.index);
                    previous = chunk.index;
                }
                Ok(())
            },
        )?;
        // Un cursor que apunta a mitad de vuelta podría parecer válido solo
        // con el último idx. Comparar el resumen reconstruido antes de usarlo.
        if previous != state.through || active_first(&analysis) != state.active {
            return Err("vuelta activa incompatible con el estado".into());
        }
        if let Some(lap) = analysis.active() {
            let body: String = store.connection.query_row(
                "SELECT body FROM lap_summary WHERE first_idx = ?",
                [lap.first_chunk],
                |row| row.get(0),
            )?;
            if serde_json::from_str::<Value>(&body)? != inspection::lap(lap) {
                return Err("vuelta activa incompatible con su resumen".into());
            }
        }
        store.analysis = analysis;
    }
    store.lost = state.lost;
    Ok(Some(state))
}

fn save_lap(connection: &Connection, lap: &LapSummary) -> Result<()> {
    connection
        .prepare_cached(
            "INSERT OR REPLACE INTO lap_summary (first_idx, body, shape) VALUES (?, ?, ?)",
        )?
        .execute(params![
            lap.first_chunk,
            inspection::lap(lap).to_string(),
            LAP_SHAPE
        ])?;
    Ok(())
}

pub(super) fn save_laps(
    connection: &Connection,
    analysis: &SeriesAnalysis,
    previously_active: Option<u64>,
    index: u64,
    include_active: bool,
) -> Result<()> {
    for lap in analysis.recent() {
        if Some(lap.first_chunk) == previously_active || lap.first_chunk == index {
            save_lap(connection, lap)?;
        }
    }
    if include_active && let Some(lap) = analysis.active() {
        save_lap(connection, lap)?;
    }
    Ok(())
}

fn version(connection: &Connection) -> duckdb::Result<String> {
    connection.query_row("SELECT version()", [], |row| row.get(0))
}

pub(super) fn initialize(connection: &Connection) -> Result<()> {
    connection.execute_batch(TABLE)?;
    let state = Saved {
        duckdb_version: version(connection)?,
        ..Saved::default()
    };
    connection.execute(
        "UPDATE series_meta SET lap_state = ? WHERE singleton",
        [state.encode()],
    )?;
    Ok(())
}

pub(super) fn rebuild(store: &mut Store) -> Result<Option<Saved>> {
    let mut state = Saved {
        duckdb_version: version(&store.connection)?,
        ..Saved::default()
    };
    let mut consistent = true;
    let tx = store.connection.transaction()?;
    tx.execute_batch(TABLE)?;
    tx.execute_batch("ALTER TABLE lap_summary ADD COLUMN IF NOT EXISTS shape UINTEGER DEFAULT 0")?;
    tx.execute("DELETE FROM lap_summary", [])?;
    scan_windows_from(&tx, 0, store.watermark, |batch| {
        for chunk in batch {
            consistent &= valid_loss(state.through, chunk);
            let before = active_first(&store.analysis);
            store.analysis.consume(chunk)?;
            #[cfg(test)]
            super::tests::consumed(chunk.index);
            state.advance(&store.analysis, chunk);
            save_laps(&tx, &store.analysis, before, chunk.index, false)?;
        }
        Ok(())
    })?;
    if let Some(lap) = store.analysis.active() {
        save_lap(&tx, lap)?;
    }
    // Solo bases escritas antes de #2949/#3010 pueden guardar una pérdida mal
    // declarada. Ese prefijo no se presenta como validado en Análisis; hoy
    // `append` ya no admite bloques así.
    let lost = state.lost;
    let saved = if consistent {
        state.fingerprint = fingerprint(&tx)?;
        Some(state)
    } else {
        tx.execute("DELETE FROM lap_summary", [])?;
        None
    };
    tx.execute(
        "UPDATE series_meta SET lap_state = ? WHERE singleton",
        [saved.as_ref().map(Saved::encode)],
    )?;
    tx.commit()?;
    store.lost = lost;
    Ok(saved)
}
