//! #2916 · El motivo de las pérdidas en la base: se guarda con la orden que las
//! declara, nunca se deduce y las bases sin la columna se siguen leyendo.

use super::*;
use vantare_runtime::flows::LossCause::{
    CaptureBackpressure as Capture, Mixed, Unknown, WriterDown,
};

/// Bloque `index` con `lost` bloques descartados justo antes.
fn lossy(index: u64, lost: u64) -> SeriesChunk {
    let mut value = chunk(index, usize::try_from(index - 1).unwrap());
    value.lost_before = lost;
    value
}

/// Lo que ve Análisis: `lost` y el motivo de una lectura read-only.
fn read(db: &Database) -> (u64, Value) {
    let summaries = inspection::summaries(&Store::open(&db.0, true).unwrap()).unwrap();
    (summaries[4].as_u64().unwrap(), summaries[5].clone())
}

fn recorded(db: &Database) -> Value {
    read(db).1
}

fn has_column(db: &Database) -> bool {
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
fn a_recording_without_losses_has_no_cause_even_if_one_is_sent() {
    let db = Database::new();
    {
        let mut store = Store::open(&db.0, false).unwrap();
        store.append(&chunk(1, 0), None).unwrap();
        store.append(&chunk(2, 1), Some(Capture)).unwrap();
        store.finish(2, Some(WriterDown)).unwrap();
    }
    assert!(has_column(&db));
    assert_eq!(read(&db), (0, Value::Null));
}

#[test]
fn the_cause_is_stored_with_the_block_that_declares_the_loss_and_only_gets_more_doubtful() {
    for (first, second, both) in [
        (Some(Capture), Some(Capture), "captureBackpressure"),
        (Some(WriterDown), Some(WriterDown), "writerDown"),
        (Some(Capture), Some(WriterDown), "mixed"),
        (Some(WriterDown), Some(Capture), "mixed"),
        (Some(Mixed), Some(Capture), "mixed"),
        (Some(Capture), Some(Unknown), "unknown"),
        (Some(Unknown), Some(WriterDown), "unknown"),
        // Una pérdida que llega sin motivo no hereda el anterior.
        (Some(Capture), None, "unknown"),
        (None, Some(Capture), "unknown"),
    ] {
        let db = Database::new();
        {
            let mut store = Store::open(&db.0, false).unwrap();
            store.append(&chunk(1, 0), None).unwrap();
            store.append(&lossy(3, 1), first).unwrap();
        }
        let expected = first.map_or("unknown", LossCause::name);
        // Sin cierre: lo declarado hasta ahora ya tiene su motivo.
        assert_eq!(read(&db), (1, json!(expected)), "{first:?}");
        {
            // Reabrir como `--resume` conserva lo anotado y lo acumula.
            let mut store = Store::open(&db.0, false).unwrap();
            store.append(&lossy(5, 1), second).unwrap();
            store.finish(5, second).unwrap();
        }
        assert_eq!(read(&db), (2, json!(both)), "{first:?} {second:?}");
    }
}

#[test]
fn a_lost_tail_stores_its_cause_at_finish_and_repeats_keep_the_first() {
    for (sent, expected) in [
        (Some(Capture), "captureBackpressure"),
        (Some(WriterDown), "writerDown"),
        (Some(Mixed), "mixed"),
        (None, "unknown"),
    ] {
        let db = Database::new();
        {
            let mut store = Store::open(&db.0, false).unwrap();
            store.append(&chunk(1, 0), None).unwrap();
            store.finish(3, sent).unwrap();
            // Repetir el cierre o el último bloque no cambia lo anotado.
            store.finish(3, Some(Unknown)).unwrap();
            store.finish(3, None).unwrap();
            store.append(&chunk(1, 0), Some(Unknown)).unwrap();
        }
        {
            let mut store = Store::open(&db.0, false).unwrap();
            store.finish(3, Some(Unknown)).unwrap();
        }
        assert_eq!(read(&db), (0, json!(expected)), "{sent:?}");
    }
}

#[test]
fn an_identical_retry_never_changes_the_cause() {
    let db = Database::new();
    let mut store = Store::open(&db.0, false).unwrap();
    store.append(&lossy(2, 1), Some(Capture)).unwrap();
    store.append(&lossy(2, 1), Some(WriterDown)).unwrap();
    store.append(&lossy(2, 1), None).unwrap();
    drop(store);
    assert_eq!(recorded(&db), "captureBackpressure");
}

#[test]
fn the_cause_and_its_block_are_one_transaction() {
    let db = Database::new();
    {
        let mut store = Store::open(&db.0, false).unwrap();
        store.append(&chunk(1, 0), None).unwrap();
        // Error real del motor al anotar el motivo.
        store.connection.execute_batch("CREATE TABLE guarded_meta AS SELECT * FROM series_meta; DROP TABLE series_meta; CREATE TABLE series_meta (singleton BOOLEAN PRIMARY KEY, schema_version VARCHAR, watermark UBIGINT, finished BOOLEAN, attempted UBIGINT, loss_cause VARCHAR CHECK(loss_cause IS NULL), lap_state VARCHAR); INSERT INTO series_meta SELECT * FROM guarded_meta; DROP TABLE guarded_meta;").unwrap();
        assert!(store.append(&lossy(3, 1), Some(Capture)).is_err());
        assert!(store.failed);
        assert_eq!(store.watermark, 1);
    }
    let recovered = Store::open(&db.0, false).unwrap();
    assert_eq!(recovered.watermark, 1, "ni el bloque ni la pérdida");
    drop(recovered);
    assert_eq!(read(&db), (0, Value::Null));
}

#[test]
fn an_unreadable_stored_cause_is_unknown() {
    let db = Database::new();
    {
        let mut store = Store::open(&db.0, false).unwrap();
        store.append(&lossy(2, 1), Some(Capture)).unwrap();
        store
            .connection
            .execute_batch("UPDATE series_meta SET loss_cause='somethingNewer'")
            .unwrap();
    }
    assert_eq!(recorded(&db), "unknown");
}

#[test]
fn the_protocol_only_accepts_the_known_causes() {
    let block: Value = serde_json::from_slice(&lossy(2, 1).to_bytes().unwrap()).unwrap();
    for command in [
        json!(["append", block, "invented"]),
        json!(["append", block, null]),
        json!(["append", block, "mixed", "mixed"]),
        json!(["finish", 2, "pcBusy"]),
        json!(["finish", 2, 1]),
        json!(["finish", 2, "mixed", "mixed"]),
    ] {
        let db = Database::new();
        let input = format!("{command}\n");
        let mut output = Vec::new();
        assert!(
            serve_mode(&db.0, OpenMode::Create, input.as_bytes(), &mut output).is_err(),
            "{command}"
        );
        assert_eq!(output, b"[\"ready\",0,false,0]\n", "{command}");
    }
}

/// Base v2 tal como la crea y escribe el binario anterior: sin `loss_cause`.
fn old_database(db: &Database, blocks: &[SeriesChunk], finish: Option<u64>) {
    let connection = Connection::open(&db.0).unwrap();
    connection.execute_batch("CREATE TABLE series_meta (singleton BOOLEAN PRIMARY KEY CHECK(singleton), schema_version VARCHAR NOT NULL, watermark UBIGINT NOT NULL, finished BOOLEAN NOT NULL, attempted UBIGINT NOT NULL); CREATE TABLE series_chunks (idx UBIGINT PRIMARY KEY, payload BLOB NOT NULL CHECK(octet_length(payload) <= 32768)); INSERT INTO series_meta VALUES (true, 'vantare.series-db.v2', 0, false, 0);").unwrap();
    connection.execute_batch(metadata::TABLES).unwrap();
    for block in blocks {
        connection
            .execute(
                "INSERT INTO series_chunks VALUES (?, ?)",
                params![block.index, block.to_bytes().unwrap()],
            )
            .unwrap();
        connection
            .execute(
                "UPDATE series_meta SET watermark = ? WHERE singleton",
                [block.index],
            )
            .unwrap();
    }
    if let Some(attempted) = finish {
        connection
            .execute(
                "UPDATE series_meta SET finished=true, attempted=? WHERE singleton",
                [attempted],
            )
            .unwrap();
    }
}

#[test]
fn old_recordings_are_read_without_migrating_and_never_get_a_deduced_cause() {
    for (blocks, finish, lost) in [
        (vec![chunk(1, 0)], Some(1), 0),
        (vec![chunk(1, 0), lossy(3, 1)], None, 1),
        (vec![chunk(1, 0), lossy(3, 1)], Some(5), 1),
        (vec![chunk(1, 0)], Some(4), 0),
    ] {
        let db = Database::new();
        old_database(&db, &blocks, finish);
        let original = std::fs::read(&db.0).unwrap();
        assert_eq!(read(&db), (lost, Value::Null), "{finish:?}");
        assert_eq!(std::fs::read(&db.0).unwrap(), original, "sin migrar");
        assert!(!has_column(&db));
        // Abrir para escribir solo añade la columna, vacía; repetir un cierre
        // tampoco inventa nada.
        {
            let mut store = Store::open(&db.0, false).unwrap();
            if let Some(attempted) = finish {
                store.finish(attempted, Some(Capture)).unwrap();
            }
        }
        assert!(has_column(&db));
        assert_eq!(read(&db), (lost, Value::Null), "{finish:?}");
    }
}

#[test]
fn resuming_an_old_recording_with_losses_never_claims_the_new_cause_for_them() {
    // (lo que ya había, motivo final tras una pérdida nueva por carga)
    for (blocks, expected) in [
        (vec![chunk(1, 0), lossy(3, 1)], "unknown"),
        (
            vec![chunk(1, 0), chunk(2, 1), chunk(3, 2)],
            "captureBackpressure",
        ),
    ] {
        let db = Database::new();
        old_database(&db, &blocks, None);
        let next: Value = serde_json::from_slice(&lossy(5, 1).to_bytes().unwrap()).unwrap();
        let input = format!(
            "{}\n{}\n",
            json!(["append", next, "captureBackpressure"]),
            json!(["finish", 5, "captureBackpressure"])
        );
        let mut output = Vec::new();
        serve_mode(&db.0, OpenMode::Resume, input.as_bytes(), &mut output).unwrap();
        assert_eq!(
            output,
            b"[\"ready\",3,false,0]\n[\"ack\",5]\n[\"finished\",5,true,5]\n"
        );
        assert_eq!(recorded(&db), expected);
    }
}

#[test]
fn resuming_an_old_recording_without_losses_stays_without_cause() {
    let db = Database::new();
    old_database(&db, &[chunk(1, 0)], None);
    let mut output = Vec::new();
    serve_mode(
        &db.0,
        OpenMode::Resume,
        &b"[\"finish\",1]\n"[..],
        &mut output,
    )
    .unwrap();
    assert_eq!(read(&db), (0, Value::Null));
}

#[test]
fn an_old_loss_finished_without_new_ones_is_recorded_as_unknown() {
    let db = Database::new();
    old_database(&db, &[chunk(1, 0), lossy(3, 1)], None);
    let mut store = Store::open(&db.0, false).unwrap();
    store.finish(3, None).unwrap();
    drop(store);
    assert_eq!(recorded(&db), "unknown");
}

#[test]
fn v1_recordings_are_resumed_without_the_column() {
    let db = Database::new();
    old_database(&db, &[chunk(1, 0)], None);
    let connection = Connection::open(&db.0).unwrap();
    connection
        .execute_batch("UPDATE series_meta SET schema_version='vantare.series-db.v1'")
        .unwrap();
    drop(connection);
    {
        let mut store = Store::open(&db.0, false).unwrap();
        store.append(&lossy(3, 1), Some(Capture)).unwrap();
        store.finish(3, Some(Capture)).unwrap();
    }
    assert!(!has_column(&db));
    assert_eq!(read(&db), (1, Value::Null));
}
