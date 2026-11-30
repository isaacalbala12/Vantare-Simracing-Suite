use super::*;

#[test]
fn atomic_status_replacement_keeps_schema_limits_and_decimal_counters() {
    let dir = std::env::temp_dir().join(format!("series-status-{}", std::process::id()));
    fs::create_dir_all(&dir).unwrap();
    validate_volume(&dir).unwrap();
    let mut status = Status::new(&dir, 42, PruneReport::default());
    status.file = Some("series-42.duckdb".into());
    status.write();
    let path = dir.join("recording-status.json");
    let value: serde_json::Value = serde_json::from_slice(&fs::read(&path).unwrap()).unwrap();
    assert_eq!(value["schema"], "vantare.recording-status.v1");
    assert_eq!(value["state"], "recording");
    assert_eq!(value["startedAtMs"], 42);
    assert_eq!(value["limits"]["maxRecordings"], 200);
    assert_eq!(value["limits"]["maxBytes"], 5_u64 * 1024 * 1024 * 1024);
    status.state = "stopped";
    status.durable_watermark = Some(u64::MAX.to_string());
    status.attempted = Some(u64::MAX.to_string());
    status.write();
    let value: serde_json::Value = serde_json::from_slice(&fs::read(path).unwrap()).unwrap();
    assert_eq!(value["state"], "stopped");
    assert_eq!(value["durableWatermark"], u64::MAX.to_string());
    assert_eq!(fs::read_dir(&dir).unwrap().count(), 1);
    fs::remove_dir_all(dir).unwrap();
}

#[test]
fn cancelled_degradation_cannot_overwrite_finish_even_when_delayed() {
    let dir = std::env::temp_dir().join(format!("series-delayed-status-{}", std::process::id()));
    fs::create_dir_all(&dir).unwrap();
    let status = Status::new(&dir, 1, PruneReport::default());
    let gate = Arc::new(Mutex::new(false));
    let (started, start) = std::sync::mpsc::channel();
    let (release, released) = std::sync::mpsc::channel();
    let mut degraded = status.clone();
    degraded.state = "degraded";
    let worker_gate = gate.clone();
    let task = std::thread::spawn(move || {
        started.send(()).unwrap();
        released.recv().unwrap();
        degraded.persist(Some(&worker_gate)).unwrap();
    });
    start.recv_timeout(Duration::from_secs(5)).unwrap();
    *gate.lock().unwrap() = true;
    let mut stopped = status;
    stopped.state = "stopped";
    stopped.write();
    release.send(()).unwrap();
    task.join().unwrap();
    let value: serde_json::Value =
        serde_json::from_slice(&fs::read(dir.join("recording-status.json")).unwrap()).unwrap();
    assert_eq!(value["state"], "stopped");
    fs::remove_dir_all(dir).unwrap();
}

fn scratch(name: &str) -> PathBuf {
    let dir = std::env::temp_dir().join(format!("series-{name}-{}", std::process::id()));
    if dir.exists() {
        fs::remove_dir_all(&dir).unwrap();
    }
    fs::create_dir_all(&dir).unwrap();
    dir
}

fn on_disk(dir: &Path) -> serde_json::Value {
    serde_json::from_slice(&fs::read(dir.join("recording-status.json")).unwrap()).unwrap()
}

fn degraded(dir: &Path, cause: Option<&'static str>) -> Status {
    let mut status = Status::new(dir, 1, PruneReport::default());
    status.state = "degraded";
    status.cause = cause;
    status
}

#[test]
fn finish_leaves_a_late_writer_behind_and_stopped_wins_after_release() {
    let dir = scratch("status-timeout");
    let mut status = degraded(&dir, None);
    let (writer, release) = PendingStatus::held();
    let exited = writer.exit();
    writer.replace(status.clone());
    // La escritura no puede acabar hasta soltarla: finish deja de esperar.
    let gate = writer.finish();
    status.state = "stopped";
    assert!(status.write_with_gate(Some(&gate)));
    drop(release);
    exited();
    assert_eq!(on_disk(&dir)["state"], "stopped");
    assert_eq!(fs::read_dir(&dir).unwrap().count(), 1);
    fs::remove_dir_all(dir).unwrap();
}

#[test]
fn a_degradation_that_misses_the_close_deadline_is_still_published() {
    // #2916: el plazo solo evita retener al Core; nunca tira lo pendiente.
    let dir = scratch("status-late");
    Status::new(&dir, 1, PruneReport::default()).write();
    let (writer, release) = PendingStatus::held();
    let exited = writer.exit();
    writer.replace(degraded(&dir, Some("writer caído")));
    drop(writer.finish()); // Vencido; nadie escribe `stopped`.
    assert_eq!(on_disk(&dir)["state"], "recording");
    drop(release);
    exited();
    assert_eq!(on_disk(&dir)["state"], "degraded");
    assert_eq!(on_disk(&dir)["cause"], "writer caído");
    fs::remove_dir_all(dir).unwrap();
}

#[test]
fn a_status_that_cannot_be_written_is_kept_until_it_lands_or_a_newer_one_replaces_it() {
    let dir = Path::new(".");
    let latest = ArcSwapOption::from_pointee(degraded(dir, None));
    let phase = AtomicU8::new(OPEN);
    let mut tried = Vec::new();
    let mut waits = Vec::new();
    publish_latest(
        &latest,
        &phase,
        |status| {
            tried.push(status.cause);
            if tried.len() < 5 {
                Err(io::Error::other("disco ocupado"))
            } else {
                Ok(())
            }
        },
        |retry| {
            waits.push(retry);
            match waits.len() {
                // Llega uno más nuevo mientras el anterior sigue sin escribir.
                2 => latest.store(Some(Arc::new(degraded(dir, Some("writer caído"))))),
                // El cierre no da por perdido lo pendiente.
                3 => phase.store(FINISHING, Ordering::Release),
                count => assert!(count < 10, "el hilo no termina"),
            }
        },
    );
    let down = Some("writer caído");
    assert_eq!(tried, [None, None, down, down, down]);
    assert_eq!(waits, [true; 4]);
}

#[test]
fn a_change_that_arrives_while_writing_is_handled_without_waiting_for_a_wake_up() {
    // `write` puede tragarse el aviso: dormir ahí dejaría el hilo parado.
    let dir = Path::new(".");
    let latest = ArcSwapOption::from_pointee(degraded(dir, None));
    let phase = AtomicU8::new(OPEN);
    let mut tried = Vec::new();
    publish_latest(
        &latest,
        &phase,
        |status| {
            tried.push(status.cause);
            if tried.len() == 1 {
                latest.store(Some(Arc::new(degraded(dir, Some("writer caído")))));
            } else {
                phase.store(FINISHING, Ordering::Release);
            }
            Ok(())
        },
        |_| panic!("se dormiría con un cambio ya entregado"),
    );
    assert_eq!(tried, [None, Some("writer caído")]);
}

#[test]
fn a_writer_dropped_without_closing_tries_once_and_leaves() {
    let latest = ArcSwapOption::from_pointee(degraded(Path::new("."), None));
    let mut tried = 0;
    publish_latest(
        &latest,
        &AtomicU8::new(DROPPED),
        |_| {
            tried += 1;
            Err(io::Error::other("disco ocupado"))
        },
        |_| panic!("no hay nada que esperar"),
    );
    assert_eq!(tried, 1);
}

#[test]
fn the_status_thread_retries_by_itself_without_a_new_status_or_a_close() {
    let (tried, attempts) = std::sync::mpsc::channel();
    // Dos fallos: un aviso atrasado del hilo daría como mucho uno de gratis.
    let mut failures = 2_u8;
    let writer = PendingStatus::spawn_with(move |_, _| {
        let failed = failures > 0;
        failures = failures.saturating_sub(1);
        tried.send(failed).unwrap();
        if failed {
            Err(io::Error::other("disco ocupado"))
        } else {
            Ok(())
        }
    })
    .unwrap();
    writer.replace(degraded(Path::new("."), None));
    // El límite solo corta un hilo que nunca reintenta; reintenta tras `RETRY`.
    let next = || attempts.recv_timeout(Duration::from_secs(30));
    assert_eq!(next(), Ok(true));
    assert_eq!(next(), Ok(true), "sin segundo intento");
    assert_eq!(next(), Ok(false), "sin tercer intento");
    writer.join();
}

#[test]
fn a_stopped_status_that_cannot_be_written_does_not_cancel_the_pending_one() {
    let dir = scratch("status-blocked-stop");
    let path = dir.join("recording-status.json");
    let gate = Mutex::new(false);
    let mut stopped = Status::new(&dir, 1, PruneReport::default());
    stopped.state = "stopped";
    // Una carpeta en el sitio del estado: sustituirlo falla.
    fs::create_dir(&path).unwrap();
    assert!(!stopped.write_with_gate(Some(&gate)));
    assert!(!*gate.lock().unwrap());
    fs::remove_dir(&path).unwrap();
    degraded(&dir, None).persist(Some(&gate)).unwrap();
    assert_eq!(on_disk(&dir)["state"], "degraded");
    // Ya escrito, sí cancela lo atrasado.
    assert!(stopped.write_with_gate(Some(&gate)));
    degraded(&dir, None).persist(Some(&gate)).unwrap();
    assert_eq!(on_disk(&dir)["state"], "stopped");
    assert_eq!(fs::read_dir(&dir).unwrap().count(), 1);
    fs::remove_dir_all(dir).unwrap();
}

#[cfg(windows)]
#[test]
fn failed_atomic_replace_keeps_previous_document_and_cleans_temporary() {
    use std::os::windows::fs::OpenOptionsExt;
    let dir = std::env::temp_dir().join(format!("series-atomic-failure-{}", std::process::id()));
    fs::create_dir_all(&dir).unwrap();
    let mut status = Status::new(&dir, 1, PruneReport::default());
    status.write();
    let path = dir.join("recording-status.json");
    let old = fs::read(&path).unwrap();
    let held = OpenOptions::new()
        .read(true)
        .share_mode(0)
        .open(&path)
        .unwrap();
    status.state = "stopped";
    assert!(status.persist(None).is_err());
    drop(held);
    assert_eq!(fs::read(path).unwrap(), old);
    assert_eq!(fs::read_dir(&dir).unwrap().count(), 1);
    fs::remove_dir_all(dir).unwrap();
}

#[test]
#[cfg(windows)]
fn stale_temporary_cleanup_is_anchored_and_recent_files_survive() {
    let dir = std::env::temp_dir().join(format!("series-clean-status-{}", std::process::id()));
    fs::create_dir_all(&dir).unwrap();
    for name in [
        "recording-status.12-34.tmp",
        "recording-volume.12-35.tmp",
        "recording-volume.12-35.link",
        "recording-status.usuario.tmp",
        "recording-status.12-x.tmp",
        "notas.tmp",
    ] {
        let path = dir.join(name);
        fs::write(&path, b"data").unwrap();
        fs::OpenOptions::new()
            .write(true)
            .open(path)
            .unwrap()
            .set_modified(std::time::UNIX_EPOCH)
            .unwrap();
    }
    fs::write(dir.join("recording-status.98-76.tmp"), b"actual").unwrap();
    clean_temporary(&dir);
    assert_eq!(fs::read_dir(&dir).unwrap().count(), 4);
    assert!(dir.join("recording-status.98-76.tmp").exists());
    assert!(dir.join("recording-status.usuario.tmp").exists());
    fs::remove_dir_all(dir).unwrap();
}

#[test]
#[cfg(windows)]
fn share_delete_reader_does_not_prevent_atomic_status_replacement() {
    use std::os::windows::fs::OpenOptionsExt;
    let dir = std::env::temp_dir().join(format!("series-share-delete-{}", std::process::id()));
    fs::create_dir_all(&dir).unwrap();
    let mut status = Status::new(&dir, 1, PruneReport::default());
    status.persist(None).unwrap();
    let path = dir.join("recording-status.json");
    let reader = OpenOptions::new()
        .read(true)
        .share_mode(1 | 2 | 4)
        .open(&path)
        .unwrap();
    status.state = "stopped";
    status.persist(None).unwrap();
    let value: serde_json::Value = serde_json::from_slice(&fs::read(path).unwrap()).unwrap();
    assert_eq!(value["state"], "stopped");
    drop(reader);
    fs::remove_dir_all(dir).unwrap();
}
