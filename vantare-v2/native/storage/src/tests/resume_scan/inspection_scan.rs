//! #2993: la apertura de Análisis conserva la respuesta y el orden exactos.

use super::*;

#[derive(Debug, PartialEq, Eq)]
struct Inspected {
    summary: std::result::Result<Vec<u8>, String>,
    consumed: Vec<u64>,
    decoded: Vec<u64>,
}

fn inspect(
    store: &Store,
    summarize: impl FnOnce(&Store) -> Result<serde_json::Value>,
) -> Inspected {
    take_consumed();
    DECODING.with_borrow_mut(|seen| *seen = Some(Vec::new()));
    let summary = summarize(store)
        .map(|value| serde_json::to_vec(&value).unwrap())
        .map_err(|error| error.to_string());
    Inspected {
        summary,
        consumed: take_consumed(),
        decoded: DECODING.with_borrow_mut(|seen| seen.take().unwrap()),
    }
}

fn equivalent(db: &Database) -> Inspected {
    let store = Store::open(&db.0, true).unwrap();
    let pages = inspect(&store, inspection::summaries_by_pages);
    let windows = inspect(&store, inspection::summaries);
    assert_eq!(windows, pages);
    windows
}

#[test]
fn empty_single_and_exact_window_boundaries() {
    for count in [0, 1, 1023, 1024, 1025, 2047, 2048] {
        let result = equivalent(&with(&contiguous(count)));
        assert!(result.summary.is_ok(), "{count}: {:?}", result.summary);
        assert_eq!(result.consumed, (1..=count).collect::<Vec<_>>(), "{count}");
    }
}

#[test]
fn sessions_laps_holes_and_loss_cause() {
    let mut chunks = with_holes(2049, 17, 3);
    let last = chunks.last().unwrap().index;
    chunks.push(block(2049, 9_000_000_000, 9_000_000_000 - last - 1));
    let db = with(&chunks);
    Connection::open(&db.0)
        .unwrap()
        .execute("UPDATE series_meta SET loss_cause = 'mixed'", [])
        .unwrap();

    let result = equivalent(&db);
    let summary: serde_json::Value = serde_json::from_slice(&result.summary.unwrap()).unwrap();
    assert!(summary[2].as_u64().unwrap() > 256);
    assert_eq!(summary[5], "mixed");
    assert_eq!(
        summary[4],
        chunks.iter().map(|chunk| chunk.lost_before).sum::<u64>()
    );
    assert_eq!(
        result.consumed,
        chunks.iter().map(|chunk| chunk.index).collect::<Vec<_>>()
    );
}

#[test]
fn old_database_without_loss_cause() {
    let db = with(&with_holes(1031, 17, 2));
    Connection::open(&db.0)
        .unwrap()
        .execute_batch("ALTER TABLE series_meta DROP COLUMN loss_cause")
        .unwrap();
    let result = equivalent(&db);
    let summary: serde_json::Value = serde_json::from_slice(&result.summary.unwrap()).unwrap();
    assert!(summary[5].is_null());
    assert!(!has_loss_cause_column(&db));
}

#[test]
fn middle_corruption_fails_at_the_same_index_and_preserves_the_prefix() {
    let index = 1051;
    let result = equivalent(&corrupt(1100, index, "illegible"));
    assert!(result.summary.is_err());
    assert_eq!(result.decoded.last(), Some(&index));
    assert_eq!(result.consumed, (1..=1040).collect::<Vec<_>>());
}

#[test]
fn corruption_after_a_window_with_holes_preserves_the_partial_batch() {
    let chunks = with_holes(1100, 17, 3);
    let db = with(&chunks);
    // La primera ventana termina con siete filas pendientes de la última tanda.
    // La vuelta se sella en la primera fila de la segunda ventana.
    assert_eq!(chunks[870].index, 1024);
    assert_eq!(chunks[871].index, 1025);
    assert!(chunks[871].block.sealed_at.is_some());
    let index = chunks[872].index;
    Connection::open(&db.0)
        .unwrap()
        .execute(
            "UPDATE series_chunks SET payload = '[]'::BLOB WHERE idx = ?",
            [index],
        )
        .unwrap();

    let result = equivalent(&db);
    assert!(result.summary.is_err());
    assert_eq!(result.decoded.last(), Some(&index));
    assert_eq!(
        result.consumed,
        chunks[..864]
            .iter()
            .map(|chunk| chunk.index)
            .collect::<Vec<_>>()
    );
}
