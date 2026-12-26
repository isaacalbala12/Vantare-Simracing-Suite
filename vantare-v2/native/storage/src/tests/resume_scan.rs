//! #2948 · Reanudar relee la serie por ventanas de rango. El resultado debe ser
//! idéntico al de la lectura por páginas de 16 anterior, que se conserva como
//! oráculo (`Store::scan_by_pages`), sobre la misma base.

mod inspection_scan;
mod persisted;

use super::*;
use vantare_runtime::flows::{LossCause, MAX_ANALYZED_LAPS};

/// Lo que deja una lectura: error, contadores, análisis completo (256 vueltas)
/// y la secuencia exacta de índices analizados (con más de 256 vueltas el
/// análisis olvida las antiguas; la secuencia no).
#[derive(Debug, PartialEq)]
struct Scanned {
    error: Option<String>,
    watermark: u64,
    lost: u64,
    analysis: String,
    read: Vec<u64>,
}

fn describe(analysis: &SeriesAnalysis) -> String {
    format!("{:?} {:?}", analysis.recent(), analysis.active())
}

fn scanned(db: &Database, windows: bool) -> Scanned {
    let mut store = Store::connect(&db.0, false, false).unwrap();
    store.analysis = SeriesAnalysis::new(MAX_ANALYZED_LAPS).unwrap();
    take_consumed();
    let result = if windows {
        store.scan_by_windows()
    } else {
        store.scan_by_pages()
    };
    Scanned {
        error: result.err().map(|error| error.to_string()),
        watermark: store.watermark,
        lost: store.lost,
        analysis: describe(&store.analysis),
        read: take_consumed(),
    }
}

/// Las dos rutas sobre la MISMA base, una tras otra, y exige igualdad exacta.
fn both(db: &Database) -> Scanned {
    let pages = scanned(db, false);
    let windows = scanned(db, true);
    assert_eq!(windows, pages);
    windows
}

/// Bloque `n` con índice guardado `index`: vueltas de 7 bloques y una sesión
/// nueva cada 23 (la vuelta que queda a medias se abandona). Sella la última
/// de cada vuelta.
pub(super) fn block(n: u64, index: u64, lost: u64) -> SeriesChunk {
    let (session, lap, offset) = (n / 23, (n % 23) / 7, (n % 23) % 7);
    let sealed = if offset == 6 {
        (index + 1).to_string()
    } else {
        "null".to_owned()
    };
    SeriesChunk::from_bytes(format!(r#"["vantare.series-chunk.v1",{index},{lost},{offset},["vantare.player-lap.v1",1,{session},7,{lap},{sealed},false,[[{index},[1,{offset}],[1,{offset}],[1,50.0],[2,0.5],[0,null]]]]]"#).as_bytes()).unwrap()
}

/// Índices `1..=count` sin saltos.
pub(super) fn contiguous(count: u64) -> Vec<SeriesChunk> {
    (0..count).map(|n| block(n, n + 1, 0)).collect()
}

/// Índices con saltos: `lost_before` declara los bloques que faltan.
fn with_holes(count: u64, hole_every: u64, hole: u64) -> Vec<SeriesChunk> {
    let mut index = 0;
    (0..count)
        .map(|n| {
            let skipped = if n > 0 && n % hole_every == 0 {
                hole
            } else {
                0
            };
            index += 1 + skipped;
            block(n, index, skipped)
        })
        .collect()
}

/// Escribe los bloques en una sola transacción y deja el watermark al final.
pub(super) fn with(chunks: &[SeriesChunk]) -> Database {
    let db = Database::new();
    drop(Store::open(&db.0, false).unwrap());
    let mut connection = Connection::open(&db.0).unwrap();
    let tx = connection.transaction().unwrap();
    for value in chunks {
        tx.execute(
            "INSERT INTO series_chunks VALUES (?, ?)",
            params![value.index, value.to_bytes().unwrap()],
        )
        .unwrap();
    }
    let last = chunks.last().map_or(0, |value| value.index);
    tx.execute("UPDATE series_meta SET watermark = ?", [last])
        .unwrap();
    tx.commit().unwrap();
    drop(connection);
    db
}

fn has_loss_cause_column(db: &Database) -> bool {
    let connection = Connection::open(&db.0).unwrap();
    let columns: i64 = connection
        .query_row(
            "SELECT count(*) FROM duckdb_columns() WHERE table_name = 'series_meta' AND column_name = 'loss_cause'",
            [],
            |row| row.get(0),
        )
        .unwrap();
    columns == 1
}

#[test]
fn empty_and_single_block_bases_read_identically() {
    let empty = Database::new();
    drop(Store::open(&empty.0, false).unwrap());
    let seen = both(&empty);
    assert_eq!((seen.error, seen.watermark, seen.lost), (None, 0, 0));
    let one = with(&contiguous(1));
    let seen = both(&one);
    assert_eq!((seen.error, seen.watermark), (None, 1));
    assert_eq!(Store::open(&one.0, false).unwrap().watermark, 1);
}

#[test]
fn sizes_around_window_and_page_boundaries_read_identically() {
    for count in [2, 15, 16, 17, 1023, 1024, 1025, 2047, 2048, 2049] {
        let db = with(&contiguous(count));
        let seen = both(&db);
        assert_eq!(seen.error, None, "{count}");
        assert_eq!(seen.watermark, count);
        assert_eq!(seen.read, (1..=count).collect::<Vec<_>>(), "{count}");
        assert_eq!(Store::open(&db.0, false).unwrap().watermark, count);
    }
}

#[test]
fn the_production_open_reads_like_the_window_scan() {
    let chunks = contiguous(1500);
    let db = with(&chunks);
    let seen = both(&db);
    let store = Store::open(&db.0, false).unwrap();
    // La primera apertura reconstruye el estado desde el prefijo completo.
    let mut direct = SeriesAnalysis::new(2).unwrap();
    for value in &chunks {
        direct.consume(value).unwrap();
    }
    assert_eq!(describe(&store.analysis), describe(&direct));
    assert_eq!((store.watermark, store.lost), (seen.watermark, seen.lost));
}

#[test]
fn index_holes_and_accumulated_losses_read_identically() {
    for (count, every, hole) in [
        (1500, 100, 3),
        (1100, 1024, 1),
        (1100, 1023, 2),
        (1100, 1025, 5),
        (1100, 16, 1),
        (1100, 17, 1500),
        (200, 50, 5000),
    ] {
        let chunks = with_holes(count, every, hole);
        let expected: u64 = chunks.iter().map(|value| value.lost_before).sum();
        let db = with(&chunks);
        let seen = both(&db);
        assert_eq!(seen.error, None, "{count}/{every}/{hole}");
        assert_eq!(seen.lost, expected);
        assert_eq!(seen.read.len(), chunks.len());
        assert_eq!(seen.read.last(), chunks.last().map(|value| &value.index));
        assert!(expected > 0);
        assert_eq!(Store::open(&db.0, false).unwrap().lost, expected);
    }
}

#[test]
fn empty_windows_and_giant_index_holes_are_crossed_identically() {
    let mut chunks = contiguous(1000);
    chunks.push(block(1000, 3000, 2000));
    chunks.extend((1001..1010).map(|n| block(n, 2000 + n, 0)));
    chunks.push(block(1010, 9_000_000_000, 8_999_990_000));
    let db = with(&chunks);
    let seen = both(&db);
    assert_eq!(seen.error, None);
    assert_eq!(seen.watermark, 9_000_000_000);
    assert_eq!(Store::open(&db.0, false).unwrap().watermark, 9_000_000_000);
}

#[test]
fn every_recorded_cause_and_a_base_without_the_column_are_preserved() {
    for (stored, expected) in [
        (None, None),
        (
            Some("captureBackpressure"),
            Some(LossCause::CaptureBackpressure),
        ),
        (Some("writerDown"), Some(LossCause::WriterDown)),
        (Some("mixed"), Some(LossCause::Mixed)),
        (Some("unknown"), Some(LossCause::Unknown)),
        (Some("motivo-de-otra-version"), Some(LossCause::Unknown)),
    ] {
        let db = with(&with_holes(1100, 100, 2));
        Connection::open(&db.0)
            .unwrap()
            .execute("UPDATE series_meta SET loss_cause = ?", [stored])
            .unwrap();
        both(&db);
        let store = Store::open(&db.0, false).unwrap();
        assert_eq!(store.cause, expected, "{stored:?}");
    }
    // Base anterior a #2916: sin la columna; se lee igual y se añade al abrir RW.
    let db = with(&with_holes(1100, 100, 2));
    Connection::open(&db.0)
        .unwrap()
        .execute_batch("ALTER TABLE series_meta DROP COLUMN loss_cause")
        .unwrap();
    assert!(!has_loss_cause_column(&db));
    both(&db);
    let store = Store::open(&db.0, false).unwrap();
    assert_eq!(store.cause, None);
    assert!(store.lost > 0);
    drop(store);
    assert!(has_loss_cause_column(&db));
}

#[test]
fn sealed_and_open_laps_across_sessions_read_identically() {
    // Vueltas selladas, sesiones que terminan con la vuelta abierta
    // (abandonada) y una última vuelta abierta al final.
    for count in [22, 23, 24, 46, 1024, 1027] {
        let db = with(&contiguous(count));
        let seen = both(&db);
        assert_eq!(seen.error, None);
        assert!(seen.analysis.len() > 10);
    }
}

/// Base de `count` bloques con el bloque `at` roto de una de tres formas.
fn corrupt(count: u64, at: u64, how: &str) -> Database {
    let db = with(&contiguous(count));
    let connection = Connection::open(&db.0).unwrap();
    match how {
        "illegible" => {
            connection
                .execute(
                    "UPDATE series_chunks SET payload = '[]'::BLOB WHERE idx = ?",
                    [at],
                )
                .unwrap();
        }
        "other-index" => {
            connection
                .execute(
                    "UPDATE series_chunks SET payload = (SELECT payload FROM series_chunks WHERE idx = ?) WHERE idx = ?",
                    [at - 1, at],
                )
                .unwrap();
        }
        _ => {
            // Misma vuelta que el bloque anterior pero con el desplazamiento
            // hacia atrás: el análisis lo rechaza.
            let n = at - 1;
            let mut value = block(n, at, 0);
            value.offset = 0;
            connection
                .execute(
                    "UPDATE series_chunks SET payload = ? WHERE idx = ?",
                    params![value.to_bytes().unwrap(), at],
                )
                .unwrap();
        }
    }
    db
}

#[test]
fn a_corrupt_block_in_the_middle_fails_identically_in_both_routes() {
    for how in ["illegible", "other-index", "offset-back"] {
        // `at` con vuelta a medias (`n % 7` ≠ 0) para que el análisis pueda
        // rechazarlo, y en fronteras de tanda (16) y de ventana (1024).
        for at in [3, 16, 17, 504, 1024, 1025] {
            let seen = both(&corrupt(1100, at, how));
            assert!(seen.error.is_some(), "{how} {at}");
            assert_eq!(seen.watermark, 1100);
        }
    }
    // Dos fallos: el de decodificación de la misma tanda se ve antes que el de
    // análisis anterior; en tandas distintas manda el primero. Igual en ambas.
    for later in [12, 20] {
        let db = corrupt(1100, 5, "offset-back");
        Connection::open(&db.0)
            .unwrap()
            .execute(
                "UPDATE series_chunks SET payload = '[]'::BLOB WHERE idx = ?",
                [later],
            )
            .unwrap();
        assert!(both(&db).error.is_some());
    }
}

#[test]
fn the_failure_leaves_exactly_the_blocks_before_the_failing_batch_analysed() {
    // El análisis parcial que queda tras el fallo identifica el índice: con el
    // bloque `at` ilegible solo se analizaron las tandas completas anteriores.
    for at in [9, 1030] {
        let seen = both(&corrupt(1100, at, "illegible"));
        let consumed = (at - 1) / 16 * 16;
        assert_eq!(
            seen.analysis,
            scanned(&with(&contiguous(consumed)), true).analysis,
            "{at}"
        );
    }
}

#[test]
fn a_watermark_that_does_not_match_the_last_block_is_rejected_before_reading_windows() {
    for watermark in [1499_u64, 1501, 0] {
        let db = with(&contiguous(1500));
        Connection::open(&db.0)
            .unwrap()
            .execute("UPDATE series_meta SET watermark = ?", [watermark])
            .unwrap();
        assert!(Store::connect(&db.0, false, false).is_err(), "{watermark}");
        assert!(Store::open(&db.0, false).is_err(), "{watermark}");
    }
}
