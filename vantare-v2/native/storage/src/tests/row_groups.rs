//! Grupos de 2048 filas: el parón del punto de control deja de crecer con la
//! grabación. El tamaño no queda en el archivo, así que se comprueba en cada
//! forma de abrirlo, junto a las protecciones que ya tenía la apertura directa.

use super::resume_scan::{block, contiguous, with};
use super::*;

/// Apertura directa, como la hacen los ejecutables anteriores a este cambio.
fn previous_program(path: &Path) -> Connection {
    Connection::open_with_flags(path, configuration(false).unwrap()).unwrap()
}

/// Filas de cada grupo de `series_chunks`, en orden, leídas del archivo.
fn groups(path: &Path) -> Vec<u64> {
    let connection = Connection::open_with_flags(path, configuration(true).unwrap()).unwrap();
    let mut statement = connection
        .prepare("SELECT sum(count)::UBIGINT FROM pragma_storage_info('series_chunks') WHERE column_name = 'idx' AND segment_type <> 'VALIDITY' GROUP BY row_group_id ORDER BY row_group_id")
        .unwrap();
    let rows = statement.query_map([], |row| row.get(0)).unwrap();
    rows.map(std::result::Result::unwrap).collect()
}

/// Añade bloques en una transacción, como `with`, sobre la conexión dada.
fn bulk(connection: &mut Connection, chunks: &[SeriesChunk]) {
    let tx = connection.transaction().unwrap();
    for value in chunks {
        tx.prepare_cached("INSERT INTO series_chunks VALUES (?, ?)")
            .unwrap()
            .execute(params![value.index, value.to_bytes().unwrap()])
            .unwrap();
    }
    tx.execute(
        "UPDATE series_meta SET watermark = ?, lap_state = NULL",
        [chunks.last().unwrap().index],
    )
    .unwrap();
    tx.commit().unwrap();
}

/// Lo guardado es exactamente `chunks` y las dos formas de resumirlo coinciden.
fn same_content(path: &Path, chunks: &[SeriesChunk]) {
    let store = Store::open(path, true).unwrap();
    let mut seen = Vec::new();
    scan_windows(&store.connection, store.watermark, |batch| {
        for chunk in batch {
            seen.push(chunk.to_bytes()?);
        }
        Ok(())
    })
    .unwrap();
    let expected: Vec<_> = chunks.iter().map(|c| c.to_bytes().unwrap()).collect();
    assert!(seen == expected, "bloques distintos: {}", seen.len());
    assert_eq!(
        inspection::summaries(&store).unwrap(),
        inspection::summaries_by_windows(&store).unwrap()
    );
}

#[test]
fn creating_and_resuming_write_groups_of_2048_rows() {
    let db = Database::new();
    let chunks = contiguous(6300);
    create_database(&db.0).unwrap();
    let mut store = Store::open_with_creation(&db.0, false, false).unwrap();
    bulk(&mut store.connection, &chunks[..4200]);
    drop(store);
    assert_eq!(groups(&db.0), [2048, 2048, 104]);
    same_content(&db.0, &chunks[..4200]);

    // El archivo no recuerda el tamaño: continuar tiene que volver a pedirlo.
    let mut store = Store::open_with_creation(&db.0, false, false).unwrap();
    for value in &chunks[4200..4210] {
        store.append(value, None).unwrap();
    }
    bulk(&mut store.connection, &chunks[4210..]);
    drop(store);
    let written = groups(&db.0);
    assert!(written.iter().all(|&rows| rows <= 2048), "{written:?}");
    assert_eq!(written.iter().sum::<u64>(), 6300);
    same_content(&db.0, &chunks);
}

#[test]
fn a_recording_from_the_previous_program_keeps_its_group_and_grows_in_small_ones() {
    let chunks = contiguous(9000);
    let db = with(&chunks[..4200]);
    assert_eq!(groups(&db.0), [4200]);
    let mut store = Store::open_with_creation(&db.0, false, false).unwrap();
    for value in &chunks[4200..4210] {
        store.append(value, None).unwrap();
    }
    bulk(&mut store.connection, &chunks[4210..]);
    drop(store);
    let written = groups(&db.0);
    assert_eq!(written[0], 4200, "{written:?}");
    assert!(written[1..].iter().all(|&rows| rows <= 2048), "{written:?}");
    assert_eq!(written.iter().sum::<u64>(), 9000);
    same_content(&db.0, &chunks);
}

#[test]
fn the_previous_program_reads_and_continues_a_recording_with_small_groups() {
    let chunks = contiguous(6300);
    let db = Database::new();
    let mut store = Store::open(&db.0, false).unwrap();
    bulk(&mut store.connection, &chunks[..4200]);
    drop(store);
    assert_eq!(groups(&db.0), [2048, 2048, 104]);
    let mut old = previous_program(&db.0);
    bulk(&mut old, &chunks[4200..]);
    drop(old);
    same_content(&db.0, &chunks);
    // Y de vuelta al programa nuevo.
    let mut store = Store::open_with_creation(&db.0, false, false).unwrap();
    store.append(&block(6300, 6301, 0), None).unwrap();
    drop(store);
    same_content(&db.0, &contiguous(6301));
}

#[test]
fn the_writer_keeps_the_limits_and_the_format_of_a_direct_open() {
    const LIMITS: &str = "SELECT concat_ws('|', current_setting('threads'), current_setting('memory_limit'), current_setting('enable_external_access'), current_setting('autoload_known_extensions'), current_setting('autoinstall_known_extensions'), current_setting('access_mode'), current_setting('checkpoint_threshold'))";
    let text = |connection: &Connection, sql: &str| -> String {
        connection.query_row(sql, [], |row| row.get(0)).unwrap()
    };
    let (new, old) = (Database::new(), Database::new());
    drop(Store::open(&new.0, false).unwrap());
    previous_program(&old.0)
        .execute_batch("CREATE TABLE t (i INTEGER)")
        .unwrap();
    // Versión de formato en la cabecera: la que ya leen los programas anteriores.
    let header = |path: &Path| std::fs::read(path).unwrap()[8..20].to_vec();
    assert_eq!(header(&new.0), header(&old.0));

    let writer = open_writer(&new.0).unwrap();
    let limits = text(&writer, LIMITS);
    let temporary = text(&writer, "SELECT current_setting('temp_directory')");
    drop(writer);
    let direct = previous_program(&new.0);
    assert_eq!(limits, text(&direct, LIMITS));
    assert!(limits.starts_with("2|"), "{limits}");
    assert!(limits.contains("|false|false|false|"), "{limits}");
    assert_eq!(
        temporary,
        text(&direct, "SELECT current_setting('temp_directory')")
    );
}

#[test]
fn the_writer_cannot_reach_any_other_file_nor_reopen_the_access() {
    let db = Database::new();
    let folder = db.0.parent().unwrap().to_owned();
    let secret = folder.join("ajeno.csv");
    std::fs::write(&secret, "a\n1\n").unwrap();
    let foreign = folder.join("ajena.duckdb");
    Connection::open(&foreign)
        .unwrap()
        .execute_batch("CREATE TABLE t (i INTEGER)")
        .unwrap();
    let store = Store::open(&db.0, false).unwrap();
    let before = std::fs::read_dir(&folder).unwrap().count();
    let at = |path: &Path| path.to_str().unwrap().to_owned();
    for sql in [
        format!("SELECT * FROM read_csv('{}')", at(&secret)),
        format!("SELECT * FROM read_blob('{}')", at(&foreign)),
        format!(
            "COPY (SELECT 1) TO '{}' (FORMAT csv)",
            at(&folder.join("nuevo.csv"))
        ),
        format!("ATTACH '{}' AS otra", at(&foreign)),
        format!("ATTACH '{}' AS otra", at(&folder.join("nueva.duckdb"))),
        format!("LOAD '{}'", at(&folder.join("x.duckdb_extension"))),
        "INSTALL httpfs".to_owned(),
        "SET enable_external_access = true".to_owned(),
        format!("SET allowed_paths = ['{}']", at(&secret)),
        format!("SET allowed_directories = ['{}']", at(&folder)),
        "RESET allowed_paths".to_owned(),
    ] {
        let error = store.connection.execute_batch(&sql).unwrap_err();
        let error = error.to_string();
        assert!(
            error.contains("disabled") || error.contains("Cannot"),
            "{sql}: {error}"
        );
    }
    assert_eq!(std::fs::read_dir(&folder).unwrap().count(), before);
    assert_eq!(std::fs::read(&secret).unwrap(), b"a\n1\n");
}

#[test]
fn paths_with_quotes_spaces_accents_and_long_prefix_are_created_and_resumed() {
    let db = Database::new();
    let folder = db.0.parent().unwrap();
    let mut paths = vec![
        folder.join("d'Isla ''y'' otra; DROP.duckdb"),
        folder.join("grabación ñandú 日本.duckdb"),
        folder.join("memory.duckdb"),
        folder.join("100% [a] {b} #1.duckdb"),
    ];
    let nested = folder.join("carpeta d'élite");
    std::fs::create_dir(&nested).unwrap();
    paths.push(nested.join("una.duckdb"));
    if cfg!(windows) {
        paths.push(PathBuf::from(format!(
            r"\\?\{}",
            nested.join("larga d'ñ.duckdb").display()
        )));
        paths.push(PathBuf::from(
            nested
                .join("barras.duckdb")
                .to_str()
                .unwrap()
                .replace('\\', "/"),
        ));
    }
    let chunks = contiguous(2100);
    for path in &paths {
        create_database(path).unwrap();
        let mut store = Store::open_with_creation(path, false, false).unwrap();
        bulk(&mut store.connection, &chunks[..2099]);
        // Con el WAL vivo: también tiene que poder crearse y leerse ahí.
        drop(store);
        let mut store = Store::open_with_creation(path, false, false).unwrap();
        store.append(&chunks[2099], None).unwrap();
        assert!(wal_path(path).exists(), "{}", path.display());
        store.connection.execute_batch("CHECKPOINT").unwrap();
        drop(store);
        assert!(!wal_path(path).exists(), "{}", path.display());
        assert_eq!(groups(path)[0], 2048, "{}", path.display());
        same_content(path, &chunks);
    }
}
