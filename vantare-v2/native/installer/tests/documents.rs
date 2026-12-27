//! Sustituir un documento (#3049): entero el anterior o entero el nuevo, con
//! quien lo tenga abierto y con el proceso muerto en cualquier momento.
#![cfg(windows)]
#![allow(unsafe_code)] // Leer el descriptor de seguridad de un archivo de QA.
use std::{
    fs,
    io::Read,
    os::windows::{ffi::OsStrExt, fs::OpenOptionsExt, process::CommandExt},
    path::{Path, PathBuf},
    process::{Child, Command, Stdio},
    time::{Duration, Instant},
};
use vantare_installer::engine::{context::qa_path, write_fs as disk};

const SHARE_READ: u32 = 1;
const SHARE_ALL: u32 = 7;
const NO_WINDOW: u32 = 0x0800_0000;

struct Folder(PathBuf);
impl Folder {
    fn new() -> Self {
        let parent = if std::env::var("CI").as_deref() == Ok("true") {
            PathBuf::from(std::env::var_os("RUNNER_TEMP").expect("CI isolated root"))
        } else {
            PathBuf::from("D:/VantareServer/qa/isa-3049-instalador")
        };
        let path = parent.join("documentos").join(disk::id().expect("ID"));
        qa_path(&path).expect("QA guard");
        fs::create_dir_all(&path).expect("owned folder");
        Self(path)
    }
    fn leftovers(&self) -> Vec<String> {
        fs::read_dir(&self.0)
            .expect("folder")
            .map(|entry| {
                entry
                    .expect("entry")
                    .file_name()
                    .to_string_lossy()
                    .into_owned()
            })
            .filter(|name| {
                Path::new(name)
                    .extension()
                    .is_some_and(|kind| kind.eq_ignore_ascii_case("tmp"))
            })
            .collect()
    }
}
impl Drop for Folder {
    fn drop(&mut self) {
        if !std::thread::panicking() {
            let _ = fs::remove_dir_all(&self.0);
        }
    }
}
struct Owned(Child);
impl Drop for Owned {
    fn drop(&mut self) {
        let _ = self.0.kill();
        let _ = self.0.wait();
    }
}
fn open(path: &Path, share: u32) -> fs::File {
    fs::OpenOptions::new()
        .read(true)
        .share_mode(share)
        .open(path)
        .expect("reader")
}

#[test]
fn a_reader_that_shares_everything_never_stops_a_replacement() {
    let folder = Folder::new();
    let target = folder.0.join("document.json");
    fs::write(&target, b"old").expect("original");
    let mut reader = open(&target, SHARE_ALL);
    disk::publish(&target, b"new").expect("replaced while read");
    let mut seen = Vec::new();
    reader.read_to_end(&mut seen).expect("old handle");
    assert_eq!(seen, b"old", "the reader keeps the document it opened");
    assert_eq!(fs::read(&target).expect("new"), b"new");
    assert_eq!(folder.leftovers(), Vec::<String>::new());
}

#[test]
fn a_reader_that_does_not_share_deletion_makes_it_busy_and_changes_nothing() {
    for share in [SHARE_READ, 0] {
        let folder = Folder::new();
        let target = folder.0.join("document.json");
        fs::write(&target, b"old").expect("original");
        let reader = open(&target, share);
        let error = disk::publish(&target, b"new").expect_err("held target");
        assert_eq!(error.code, 2, "share {share}: {error}");
        let error = disk::commit_raw(&folder.0, b"state", &mut |_| Ok(()));
        assert!(error.is_ok(), "another document is not affected");
        drop(reader);
        assert_eq!(fs::read(&target).expect("kept"), b"old", "share {share}");
        assert_eq!(folder.leftovers(), Vec::<String>::new(), "share {share}");
        disk::publish(&target, b"new").expect("free again");
    }
}

#[test]
fn a_reader_that_leaves_soon_is_waited_for() {
    let folder = Folder::new();
    let target = folder.0.join("document.json");
    fs::write(&target, b"old").expect("original");
    let reader = open(&target, 0);
    let release = std::thread::spawn(move || {
        std::thread::sleep(Duration::from_millis(300));
        drop(reader);
    });
    disk::publish(&target, b"new").expect("waited");
    release.join().expect("reader thread");
    assert_eq!(fs::read(&target).expect("new"), b"new");
}

/// Propietario, grupo y lista de control de acceso, en SDDL.
fn descriptor(path: &Path) -> String {
    use windows::{
        Win32::{
            Foundation::{HLOCAL, LocalFree},
            Security::{
                Authorization::{
                    ConvertSecurityDescriptorToStringSecurityDescriptorW, GetNamedSecurityInfoW,
                    SDDL_REVISION_1, SE_FILE_OBJECT,
                },
                DACL_SECURITY_INFORMATION, GROUP_SECURITY_INFORMATION, OWNER_SECURITY_INFORMATION,
                PSECURITY_DESCRIPTOR,
            },
        },
        core::{PCWSTR, PWSTR},
    };
    let name: Vec<u16> = path.as_os_str().encode_wide().chain(Some(0)).collect();
    let wanted =
        OWNER_SECURITY_INFORMATION | GROUP_SECURITY_INFORMATION | DACL_SECURITY_INFORMATION;
    let mut held = PSECURITY_DESCRIPTOR::default();
    let mut text = PWSTR::null();
    unsafe {
        GetNamedSecurityInfoW(
            PCWSTR(name.as_ptr()),
            SE_FILE_OBJECT,
            wanted,
            None,
            None,
            None,
            None,
            &raw mut held,
        )
        .ok()
        .expect("security of a QA file");
        ConvertSecurityDescriptorToStringSecurityDescriptorW(
            held,
            SDDL_REVISION_1,
            wanted,
            &raw mut text,
            None,
        )
        .expect("SDDL");
        let sddl = text.to_string().expect("UTF-16");
        LocalFree(Some(HLOCAL(text.0.cast())));
        LocalFree(Some(HLOCAL(held.0)));
        sddl
    }
}

#[test]
fn the_replacement_has_the_security_descriptor_of_the_original() {
    let folder = Folder::new();
    let target = folder.0.join("document.json");
    fs::write(&target, b"old").expect("original");
    let before = descriptor(&target);
    assert!(before.starts_with("O:"), "{before}");
    disk::publish(&target, b"new").expect("replaced");
    assert_eq!(descriptor(&target), before);
}

#[test]
fn a_read_only_target_is_replaced() {
    let folder = Folder::new();
    let target = folder.0.join("document.json");
    fs::write(&target, b"old").expect("original");
    let mut permissions = fs::metadata(&target).expect("metadata").permissions();
    permissions.set_readonly(true);
    fs::set_permissions(&target, permissions).expect("read only");
    disk::publish(&target, b"new").expect("replaced");
    assert_eq!(fs::read(&target).expect("new"), b"new");
    assert_eq!(folder.leftovers(), Vec::<String>::new());
}

fn document(byte: u8) -> Vec<u8> {
    vec![byte; 4096]
}

/// Muere en mitad de una sustitución, una y otra vez: el destino nunca falta ni
/// queda a medias. `VANTARE_DOCUMENT_KILLS` alarga el bucle.
#[test]
fn killing_the_writer_never_leaves_the_document_missing_or_torn() {
    let folder = Folder::new();
    let target = folder.0.join("document.json");
    fs::write(&target, document(b'a')).expect("original");
    let rounds: u64 = std::env::var("VANTARE_DOCUMENT_KILLS")
        .ok()
        .and_then(|value| value.parse().ok())
        .unwrap_or(150);
    let mut published = 0;
    for round in 0..rounds {
        let before = fs::metadata(&target)
            .and_then(|file| file.modified())
            .expect("stamp");
        let mut child = Owned(
            Command::new(std::env::current_exe().expect("libtest child"))
                .args(["--exact", "document_writer_worker", "--ignored"])
                .env("VANTARE_DOCUMENT_TARGET", &target)
                .creation_flags(NO_WINDOW)
                .stdout(Stdio::null())
                .stderr(Stdio::null())
                .spawn()
                .expect("owned writer"),
        );
        let started = Instant::now();
        while fs::metadata(&target).and_then(|file| file.modified()).ok() == Some(before)
            && started.elapsed() < Duration::from_secs(30)
        {
            std::thread::sleep(Duration::from_millis(1));
        }
        published += u64::from(started.elapsed() < Duration::from_secs(30));
        std::thread::sleep(Duration::from_micros(round % 37 * 400));
        drop(child.0.kill());
        child.0.wait().expect("killed writer");
        let seen = fs::read(&target).expect("the document is always there");
        assert!(
            seen == document(b'a') || seen == document(b'b'),
            "round {round}: {} bytes",
            seen.len()
        );
    }
    assert_eq!(published, rounds, "every writer replaced before dying");
}

#[test]
#[ignore = "subprocess of killing_the_writer_never_leaves_the_document_missing_or_torn"]
fn document_writer_worker() {
    let target = PathBuf::from(std::env::var_os("VANTARE_DOCUMENT_TARGET").expect("target"));
    qa_path(&target).expect("guarded target");
    let started = Instant::now();
    while started.elapsed() < Duration::from_secs(60) {
        for byte in *b"ba" {
            let _ = disk::publish(&target, &document(byte));
        }
    }
}

/// `Vantare.exe` en marcha (apartado 5 del diseño, sin usar todavía): qué deja
/// hacer NTFS con su nombre, sin y con un enlace duro al archivo en uso.
#[test]
fn a_running_image_can_only_be_replaced_while_another_name_holds_it() {
    let folder = Folder::new();
    let system =
        PathBuf::from(std::env::var_os("WINDIR").expect("Windows")).join("System32/cmd.exe");
    for linked in [false, true] {
        let target = folder.0.join(format!("Vantare-{linked}.exe"));
        fs::copy(&system, &target).expect("fixture image");
        let child = Owned(
            Command::new(&target)
                .args(["/D", "/C", "ping -n 20 127.0.0.1 >NUL"])
                .creation_flags(NO_WINDOW)
                .spawn()
                .expect("running image"),
        );
        let old = folder.0.join(format!("Vantare-{linked}.old.exe"));
        if linked {
            fs::hard_link(&target, &old).expect("hard link");
        }
        let next = folder.0.join(format!("next-{linked}.tmp"));
        fs::write(&next, b"next launcher").expect("next");
        let replaced = disk::replace(&next, &target);
        eprintln!("enlace duro: {linked}; sustituir: {replaced:?}");
        assert!(target.exists(), "the name is never missing");
        if linked {
            replaced.expect("replaced with a second name");
            assert_eq!(fs::read(&target).expect("new"), b"next launcher");
            assert_eq!(
                fs::metadata(&old).expect("old name").len(),
                fs::metadata(&system).expect("image").len()
            );
        } else {
            assert_eq!(replaced.expect_err("loaded image").code, 2);
        }
        drop(child);
    }
}
