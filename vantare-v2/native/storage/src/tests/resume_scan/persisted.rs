use super::*;

fn cached(db: &Database) -> Vec<u8> {
    let store = Store::open(&db.0, true).unwrap();
    let saved = lap_cache::summaries(&store).unwrap().unwrap();
    let full = inspection::summaries_by_windows(&store).unwrap();
    let bytes = serde_json::to_vec(&saved).unwrap();
    assert_eq!(bytes, serde_json::to_vec(&full).unwrap());
    assert_eq!(
        bytes,
        serde_json::to_vec(&inspection::summaries(&store).unwrap()).unwrap()
    );
    bytes
}

#[test]
fn rebuild_once_and_serialize_the_same_laps_at_window_boundaries() {
    for count in [0, 1, 1023, 1024, 1025, 2047, 2048] {
        let chunks = with_holes(count, 307, 2);
        let db = with(&chunks);
        let read = Store::open(&db.0, true).unwrap();
        let expected =
            serde_json::to_vec(&inspection::summaries_by_windows(&read).unwrap()).unwrap();
        drop(read);
        take_consumed();
        drop(Store::open(&db.0, false).unwrap());
        assert_eq!(take_consumed().len(), usize::try_from(count).unwrap());
        assert_eq!(cached(&db), expected);

        take_consumed();
        let mut store = Store::open(&db.0, false).unwrap();
        let tail = take_consumed();
        if let Some(last) = chunks.last() {
            assert_eq!(tail.last(), Some(&last.index));
            let first = store
                .analysis
                .active()
                .map_or(last.index, |lap| lap.first_chunk);
            assert!(tail.first().is_some_and(|&index| {
                index == first
                    || chunks
                        .iter()
                        .rfind(|chunk| chunk.index < first)
                        .is_some_and(|chunk| chunk.index == index)
            }));
            assert!(tail.len() <= 8);
        } else {
            assert_eq!(tail, [] as [u64; 0]);
        }
        let next = block(count, store.watermark + 1, 0);
        assert_eq!(store.append(&next, None).unwrap(), next.index);
        assert_eq!(store.append(&next, None).unwrap(), next.index);
        store.finish(next.index + 2, None).unwrap();
        drop(store);
        cached(&db);
    }
}

#[test]
fn append_updates_old_and_new_laps_and_validates_the_first_loss_after_a_resume() {
    let db = Database::new();
    let mut store = Store::open(&db.0, false).unwrap();
    // Pérdidas antes del primer bloque y al arrancar la siguiente vuelta.
    store.append(&block(0, 3, 2), None).unwrap();
    drop(store);
    let mut store = Store::open(&db.0, false).unwrap();
    let mut sealed = block(7, 7, 3);
    sealed.block.sealed_at = Some(8);
    store.append(&sealed, None).unwrap();
    drop(store);
    let summary: Value = serde_json::from_slice(&cached(&db)).unwrap();
    assert_eq!(summary[2], 2);
    assert_eq!(summary[3][0]["gap"], true);
    assert_eq!(summary[3][1]["sealed"], true);
    assert_eq!(summary[4], 5);
}

#[test]
fn stale_state_after_an_old_writer_falls_back_in_both_modes() {
    let db = with(&contiguous(60));
    drop(Store::open(&db.0, false).unwrap());
    let last = block(60, 61, 0);
    {
        let mut old = Connection::open(&db.0).unwrap();
        let tx = old.transaction().unwrap();
        tx.execute(
            "INSERT INTO series_chunks VALUES (?, ?)",
            params![last.index, last.to_bytes().unwrap()],
        )
        .unwrap();
        tx.execute("UPDATE series_meta SET watermark = ?", [last.index])
            .unwrap();
        tx.commit().unwrap();
    }
    {
        let read = Store::open(&db.0, true).unwrap();
        assert!(lap_cache::read(&read).is_err());
        assert_eq!(
            inspection::summaries(&read).unwrap(),
            inspection::summaries_by_windows(&read).unwrap()
        );
    }
    take_consumed();
    drop(Store::open(&db.0, false).unwrap());
    assert_eq!(take_consumed(), (1..=61).collect::<Vec<_>>());
    cached(&db);
}

#[test]
fn lap_state_with_wrong_watermark_is_rejected_even_when_counts_match() {
    let db = with(&contiguous(20));
    drop(Store::open(&db.0, false).unwrap());
    {
        let connection = Connection::open(&db.0).unwrap();
        let text: String = connection
            .query_row("SELECT lap_state FROM series_meta", [], |row| row.get(0))
            .unwrap();
        let mut state: Value = serde_json::from_str(&text).unwrap();
        state[1] = json!(22);
        state[3] = json!(2);
        connection
            .execute("UPDATE series_meta SET lap_state = ?", [state.to_string()])
            .unwrap();
    }
    let read = Store::open(&db.0, true).unwrap();
    assert!(lap_cache::read(&read).is_err());
    assert_eq!(
        inspection::summaries(&read).unwrap(),
        inspection::summaries_by_windows(&read).unwrap()
    );
}

#[test]
fn missing_summary_rows_fall_back_even_when_the_watermark_matches() {
    let db = with(&contiguous(20));
    drop(Store::open(&db.0, false).unwrap());
    Connection::open(&db.0)
        .unwrap()
        .execute("DELETE FROM lap_summary WHERE first_idx = 1", [])
        .unwrap();
    {
        let read = Store::open(&db.0, true).unwrap();
        let full = inspection::summaries_by_windows(&read).unwrap();
        assert_eq!(inspection::summaries(&read).unwrap(), full);
    }
    drop(Store::open(&db.0, false).unwrap());
    cached(&db);
}

#[test]
fn corrupt_prefix_with_the_same_watermark_is_rejected_by_analysis() {
    for invalid_json in [true, false] {
        let db = with(&contiguous(20));
        drop(Store::open(&db.0, false).unwrap());
        cached(&db);
        let payload = if invalid_json {
            b"[]".to_vec()
        } else {
            block(2, 3, 1).to_bytes().unwrap()
        };
        Connection::open(&db.0)
            .unwrap()
            .execute(
                "UPDATE series_chunks SET payload = ? WHERE idx = 3",
                [payload],
            )
            .unwrap();
        let store = Store::open(&db.0, true).unwrap();
        let cached_error = inspection::summaries(&store).unwrap_err().to_string();
        let full_error = inspection::summaries_by_windows(&store)
            .unwrap_err()
            .to_string();
        assert_eq!(cached_error, full_error);
        if !invalid_json {
            assert!(cached_error.contains("bloque 3"));
            assert!(
                inspection::page(&store, 2, 1)
                    .unwrap_err()
                    .to_string()
                    .contains("bloque 3")
            );
        }
    }
}

#[test]
fn failed_rebuild_rolls_back_the_shape_migration_and_can_retry() {
    let db = with(&contiguous(9));
    {
        let connection = Connection::open(&db.0).unwrap();
        connection.execute_batch(
            "ALTER TABLE lap_summary DROP COLUMN shape; UPDATE series_chunks SET payload = '[]'::BLOB WHERE idx = 9",
        ).unwrap();
    }
    assert!(Store::open(&db.0, false).is_err());
    let connection = Connection::open(&db.0).unwrap();
    let additions: u64 = connection.query_row(
        "SELECT count(*)::UBIGINT FROM duckdb_columns() WHERE table_name = 'lap_summary' AND column_name = 'shape'",
        [],
        |row| row.get(0),
    ).unwrap();
    assert_eq!(additions, 0);
    connection
        .execute(
            "UPDATE series_chunks SET payload = ? WHERE idx = 9",
            [block(8, 9, 0).to_bytes().unwrap()],
        )
        .unwrap();
    drop(connection);
    drop(Store::open(&db.0, false).unwrap());
    cached(&db);
}

#[test]
fn failing_to_update_the_lap_rolls_back_the_block_and_state() {
    let db = Database::new();
    let mut store = Store::open(&db.0, false).unwrap();
    store.append(&block(0, 1, 0), None).unwrap();
    store.connection.execute_batch(
        "ALTER TABLE lap_summary RENAME TO original_laps;
         CREATE TABLE lap_summary(first_idx UBIGINT PRIMARY KEY, shape UINTEGER, body VARCHAR CHECK(body = 'rechazar la escritura'))",
    ).unwrap();
    assert!(store.append(&block(1, 2, 0), None).is_err());
    store
        .connection
        .execute_batch("DROP TABLE lap_summary; ALTER TABLE original_laps RENAME TO lap_summary")
        .unwrap();
    drop(store);
    let reopened = Store::open(&db.0, false).unwrap();
    assert_eq!(reopened.watermark, 1);
    assert_eq!(reopened.page(1, 1).unwrap(), [] as [SeriesChunk; 0]);
    assert_eq!(lap_cache::read(&reopened).unwrap().unwrap().through, 1);
    drop(reopened);
    cached(&db);
}

#[test]
fn failing_to_update_the_saved_state_rolls_back_the_block_and_lap() {
    let db = Database::new();
    let mut store = Store::open(&db.0, false).unwrap();
    store.append(&block(0, 1, 0), None).unwrap();
    let snapshot = |store: &Store| -> (u64, String, String, u64) {
        store.connection.query_row(
            "SELECT watermark, lap_state, (SELECT body FROM lap_summary WHERE first_idx = 1), (SELECT count(*)::UBIGINT FROM series_chunks) FROM series_meta",
            [],
            |row| Ok((row.get(0)?, row.get(1)?, row.get(2)?, row.get(3)?)),
        ).unwrap()
    };
    let confirmed = snapshot(&store);
    store
        .connection
        .execute_batch(
            r#"CREATE TABLE snapshot_meta AS SELECT * FROM series_meta;
           DROP TABLE series_meta;
           CREATE TABLE series_meta (
               singleton BOOLEAN PRIMARY KEY, schema_version VARCHAR, watermark UBIGINT,
               finished BOOLEAN, attempted UBIGINT, loss_cause VARCHAR,
               lap_state VARCHAR CHECK(lap_state NOT LIKE '["series-summary.v1",2,%'));
           INSERT INTO series_meta SELECT * FROM snapshot_meta;
           DROP TABLE snapshot_meta;"#,
        )
        .unwrap();
    assert!(store.append(&block(1, 2, 0), None).is_err());
    assert_eq!(snapshot(&store), confirmed);
}

#[test]
fn old_recordings_keep_the_original_schema_even_when_resumed() {
    let db = with(&contiguous(9));
    Connection::open(&db.0)
        .unwrap()
        .execute_batch("ALTER TABLE series_meta DROP COLUMN lap_state; DROP TABLE lap_summary")
        .unwrap();
    let original = std::fs::read(&db.0).unwrap();
    let read = Store::open(&db.0, true).unwrap();
    assert!(lap_cache::read(&read).unwrap().is_none());
    assert_eq!(
        inspection::summaries(&read).unwrap(),
        inspection::summaries_by_windows(&read).unwrap()
    );
    drop(read);
    assert_eq!(std::fs::read(&db.0).unwrap(), original);
    let mut store = Store::open(&db.0, false).unwrap();
    assert!(store.lap_state.is_none());
    store.append(&block(9, 10, 0), None).unwrap();
    store.finish(10, None).unwrap();
    let additions: u64 = store.connection.query_row(
        "SELECT ((SELECT count(*) FROM duckdb_columns() WHERE table_name = 'series_meta' AND column_name = 'lap_state') + (SELECT count(*) FROM duckdb_tables() WHERE table_name = 'lap_summary'))::UBIGINT",
        [],
        |row| row.get(0),
    ).unwrap();
    assert_eq!(additions, 0);
}

#[test]
fn cached_retention_preserves_exactly_the_latest_closed_laps_and_any_active_lap() {
    for completed in [254, 255, 256, 257] {
        for active in [false, true] {
            let count = completed + u64::from(active);
            let chunks: Vec<_> = (1..=count)
                .map(|index| {
                    let mut chunk = block(0, index, 0);
                    chunk.block.lap = u32::try_from(index).unwrap();
                    chunk.block.sealed_at = (index <= completed).then_some(index + 1);
                    chunk
                })
                .collect();
            let db = with(&chunks);
            drop(Store::open(&db.0, false).unwrap());
            let frame: Value = serde_json::from_slice(&cached(&db)).unwrap();
            assert_eq!(frame[2], count);
            assert_eq!(
                frame[3].as_array().unwrap().len(),
                usize::try_from(completed.min(255)).unwrap() + usize::from(active)
            );
        }
    }
    let db = with(&contiguous(1493));
    drop(Store::open(&db.0, false).unwrap());
    cached(&db);
}

#[test]
fn one_append_persists_both_the_abandoned_lap_and_the_new_sealed_lap() {
    let db = Database::new();
    let mut store = Store::open(&db.0, false).unwrap();
    store.append(&block(0, 1, 0), None).unwrap();
    assert!(!store.analysis.active().unwrap().gap);
    let mut next = block(7, 2, 0);
    next.block.sealed_at = Some(3);
    store.append(&next, None).unwrap();
    drop(store);
    let frame: Value = serde_json::from_slice(&cached(&db)).unwrap();
    assert_eq!(frame[3][0]["gap"], true);
    assert_eq!(frame[3][1]["sealed"], true);
}

#[test]
fn a_different_active_lap_body_rebuilds_the_full_prefix() {
    let db = with(&contiguous(59));
    drop(Store::open(&db.0, false).unwrap());
    Connection::open(&db.0).unwrap().execute(
        "UPDATE lap_summary SET body = '{}' WHERE first_idx = (SELECT max(first_idx) FROM lap_summary)",
        [],
    ).unwrap();
    take_consumed();
    drop(Store::open(&db.0, false).unwrap());
    assert!(take_consumed().ends_with(&(1..=59).collect::<Vec<_>>()));
    cached(&db);
}

#[test]
fn a_different_duckdb_version_reads_the_full_prefix_and_refreshes_once_on_resume() {
    let db = with(&contiguous(60));
    drop(Store::open(&db.0, false).unwrap());
    let connection = Connection::open(&db.0).unwrap();
    let text: String = connection
        .query_row("SELECT lap_state FROM series_meta", [], |row| row.get(0))
        .unwrap();
    let mut state: Value = serde_json::from_str(&text).unwrap();
    state[5] = json!(0);
    state[6] = json!("versión anterior");
    connection
        .execute("UPDATE series_meta SET lap_state = ?", [state.to_string()])
        .unwrap();
    drop(connection);
    let original = std::fs::read(&db.0).unwrap();
    let read = Store::open(&db.0, true).unwrap();
    assert!(lap_cache::summaries(&read).is_err());
    assert_eq!(
        inspection::summaries(&read).unwrap(),
        inspection::summaries_by_windows(&read).unwrap()
    );
    drop(read);
    assert_eq!(std::fs::read(&db.0).unwrap(), original);
    take_consumed();
    drop(Store::open(&db.0, false).unwrap());
    assert_eq!(take_consumed(), (1..=60).collect::<Vec<_>>());
    take_consumed();
    let mut store = Store::open(&db.0, false).unwrap();
    assert!(take_consumed().len() <= 8);
    store.append(&block(60, 61, 0), None).unwrap();
    drop(store);
    cached(&db);
}

#[test]
fn a_different_lap_shape_uses_the_canonical_summary() {
    let db = with(&contiguous(60));
    drop(Store::open(&db.0, false).unwrap());
    Connection::open(&db.0)
        .unwrap()
        .execute(
            "UPDATE lap_summary SET shape = 0, body = '{}' WHERE first_idx = 1",
            [],
        )
        .unwrap();
    let read = Store::open(&db.0, true).unwrap();
    assert!(lap_cache::summaries(&read).is_err());
    assert_eq!(
        inspection::summaries(&read).unwrap(),
        inspection::summaries_by_windows(&read).unwrap()
    );
    drop(read);
    drop(Store::open(&db.0, false).unwrap());
    cached(&db);
}

/// Todas las vueltas de la base, sin tope, con el cálculo canónico.
fn every_lap(chunks: &[SeriesChunk]) -> Vec<Value> {
    let mut analysis = SeriesAnalysis::new(2).unwrap();
    let mut laps = std::collections::BTreeMap::new();
    for chunk in chunks {
        analysis.consume(chunk).unwrap();
        for lap in analysis.recent().iter().chain(analysis.active()) {
            laps.insert(lap.first_chunk, inspection::lap(lap));
        }
    }
    let mut laps: Vec<_> = laps.into_values().collect();
    inspection::link(&mut laps, None);
    laps
}

#[test]
fn laps_beyond_the_summary_are_the_same_as_reading_every_block() {
    let holes = with_holes(4000, 307, 2);
    for chunks in [contiguous(4000), holes] {
        let db = with(&chunks);
        drop(Store::open(&db.0, false).unwrap());
        let store = Store::open(&db.0, true).unwrap();
        // Sin `summaries` antes nadie ha comprobado la huella.
        assert_eq!(
            lap_cache::older(&store, 5, 1).unwrap(),
            json!(["unsupported", "laps"])
        );
        let frame = inspection::summaries(&store).unwrap();
        let recent = frame[3].as_array().unwrap();
        let before = recent[0]["first_chunk"].as_u64().unwrap();
        let expected = every_lap(&chunks);
        let older = lap_cache::older(&store, before, 1300).unwrap();
        let mut all = older[2].as_array().unwrap().clone();
        assert!(all.len() > 256);
        assert_eq!(
            lap_cache::older(&store, before, 10).unwrap()[2],
            json!(all[all.len() - 10..])
        );
        all.extend(recent.iter().cloned());
        assert_eq!(all, expected);
        assert!(lap_cache::older(&store, 0, 1).is_err());
        assert!(lap_cache::older(&store, before, 0).is_err());
        assert!(lap_cache::older(&store, before, 1301).is_err());
    }
}

#[test]
fn laps_beyond_the_summary_are_refused_when_the_blocks_do_not_match_their_fingerprint() {
    let db = with(&contiguous(4000));
    drop(Store::open(&db.0, false).unwrap());
    let connection = Connection::open(&db.0).unwrap();
    connection
        .execute_batch("UPDATE series_chunks SET payload = payload || ' '::BLOB WHERE idx = 8")
        .unwrap();
    drop(connection);
    let store = Store::open(&db.0, true).unwrap();
    inspection::summaries(&store).unwrap();
    assert_eq!(
        lap_cache::older(&store, 3000, 1300).unwrap(),
        json!(["unsupported", "laps"])
    );
}
