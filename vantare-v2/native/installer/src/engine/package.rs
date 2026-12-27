//! Authenticated, closed ZIP extraction. The same handle binds hash and bytes.
use super::write_fs::{self, Result, ensure};
use sha2::{Digest, Sha256};
use std::{
    collections::HashSet,
    fs,
    io::{self, Read, Seek, SeekFrom},
    path::Path,
};

const MIB: u64 = 1024 * 1024;
// Topes de `expand`, que comparten Setup y `stage` del feed Hub (#2863). Se
// comprueban con los tamaños declarados del directorio central antes de crear
// nada en disco; la extracción además corta cada miembro en su tamaño declarado
// y rechaza si el real difiere, así que un tamaño mentiroso (ZIP-bomb) no puede
// escribir más de lo que estos topes ya autorizaron.
/// Descarga y lectura completa para el SHA-256: acota red, tiempo y disco del ZIP.
pub const COMPRESSED_LIMIT: u64 = 256 * MIB;
/// Un solo archivo extraído. El EXE de Electron (bajo `hub-ui/`) ya pesa
/// 238 MiB y crece con cada versión; con 256 MiB quedaba un 7 % de margen y una
/// subida normal habría bloqueado las actualizaciones beta. 384 MiB sigue siendo
/// seguro: la extracción va en streaming (no se carga en memoria), el disco total
/// lo acota `EXPANDED_LIMIT`, que no cambia, y el ratio de una bomba lo acota el
/// corte por tamaño declarado. El gate de empaquetado avisa al 90 % de cada tope.
pub const MEMBER_LIMIT: u64 = 384 * MIB;
/// Suma de todos los miembros: acota el disco de staging y el tiempo de hash.
pub const EXPANDED_LIMIT: u64 = 768 * MIB;

fn compressed_capacity(bytes: u64) -> Result<()> {
    ensure(bytes <= COMPRESSED_LIMIT, "ZIP comprimido supera el límite")
}

fn expanded_capacity(member: u64, total: u64) -> Result<()> {
    ensure(
        member <= MEMBER_LIMIT && total <= EXPANDED_LIMIT,
        "ZIP supera el límite de extracción",
    )
}

/// Medidas que `expand` compara con sus topes, leídas igual que allí (longitud
/// del archivo y tamaños declarados del directorio central), sin autenticar ni
/// extraer. Solo informa: la verificación completa sigue siendo `expand`.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub struct Capacity {
    pub compressed: u64,
    pub expanded: u64,
    pub largest: u64,
}

impl Capacity {
    pub fn read(zip_path: &Path) -> Result<Self> {
        write_fs::path(zip_path)?;
        let input = fs::File::open(zip_path)?;
        let compressed = input.metadata()?.len();
        let mut archive = zip::ZipArchive::new(input)?;
        let (mut expanded, mut largest) = (0_u64, 0_u64);
        for index in 0..archive.len() {
            let size = archive.by_index_raw(index)?.size();
            expanded = expanded
                .checked_add(size)
                .ok_or_else(|| super::WriteError::new(1, "Tamaño ZIP fuera de rango"))?;
            largest = largest.max(size);
        }
        Ok(Self {
            compressed,
            expanded,
            largest,
        })
    }

    /// El mismo veredicto que `expand` antes de extraer.
    pub fn check(&self) -> Result<()> {
        compressed_capacity(self.compressed)?;
        expanded_capacity(self.largest, self.expanded)
    }
}

// The directory size must be the one the authenticated manifest signs, checked
// before anything is written (#2863). manifest.json has its own 64 KiB bound.
fn signed_size(manifest: &super::Manifest, name: &str, size: u64) -> bool {
    name == "manifest.json"
        || manifest
            .files
            .iter()
            .any(|file| file.path == name && file.size == size)
}

pub fn expand(
    zip_path: &Path,
    expected_sha: &str,
    destination: &Path,
    channel: &str,
) -> Result<super::Manifest> {
    write_fs::path(zip_path)?;
    write_fs::path(destination)?;
    ensure(
        super::validation::hex(expected_sha, 64),
        "SHA-256 externo obligatorio",
    )?;
    let mut options = fs::OpenOptions::new();
    options.read(true);
    #[cfg(windows)]
    {
        use std::os::windows::fs::OpenOptionsExt;
        options.share_mode(1);
    }
    let mut input = options.open(zip_path)?;
    compressed_capacity(input.metadata()?.len())?;
    let mut hash = Sha256::new();
    io::copy(&mut input, &mut hash)?;
    ensure(
        format!("{:x}", hash.finalize()) == expected_sha,
        "SHA-256 externo incorrecto",
    )?;
    input.rewind()?;
    let mut archive = zip::ZipArchive::new(input)?;
    // The external digest authenticates this archive before its manifest can
    // authorize names. Keep the same non-writable handle through extraction.
    let manifest = {
        let member = archive.by_name("manifest.json")?;
        ensure(member.size() <= 65536, "Manifiesto demasiado grande")?;
        let mut raw = Vec::new();
        member.take(65537).read_to_end(&mut raw)?;
        ensure(raw.len() <= 65536, "Manifiesto demasiado grande")?;
        super::Manifest::decode(&raw)?
    };
    ensure(
        manifest.channel == channel,
        "Canal del paquete incompatible",
    )?;
    let mut allowed: Vec<_> = manifest
        .files
        .iter()
        .map(|file| file.path.as_str())
        .collect();
    allowed.push("manifest.json");
    // Inspect raw records before an indexed archive can hide a duplicate or
    // reject its count for a different reason.
    let central = archive.central_directory_start();
    let mut input = archive.into_inner();
    validate_central(&mut input, central, &allowed)?;
    input.rewind()?;
    let mut archive = zip::ZipArchive::new(input)?;
    ensure(
        archive.len() == allowed.len(),
        "Número de miembros ZIP incorrecto",
    )?;
    let mut seen = HashSet::new();
    let mut total = 0_u64;
    for index in 0..archive.len() {
        // Inspect metadata before zip tries to construct an unsupported decoder.
        let member = archive.by_index_raw(index)?;
        ensure(
            allowed.contains(&member.name()) && seen.insert(member.name().to_owned()),
            "Miembro ZIP no autorizado o duplicado",
        )?;
        total = total
            .checked_add(member.size())
            .ok_or_else(|| super::WriteError::new(1, "Tamaño ZIP fuera de rango"))?;
        expanded_capacity(member.size(), total)?;
        ensure(
            signed_size(&manifest, member.name(), member.size()),
            "Tamaño ZIP distinto del manifiesto",
        )?;
        // Exact names forbid traversal, ADS, directory entries and .env.
        let mode = member.unix_mode().unwrap_or_default();
        ensure(
            mode & 0xf000 != 0xa000 && !member.is_symlink(),
            "Enlace ZIP rechazado",
        )?;
        ensure(
            matches!(
                member.compression(),
                zip::CompressionMethod::Stored | zip::CompressionMethod::Deflated
            ),
            "Compresión ZIP no compatible",
        )?;
    }
    write_fs::make_folder(destination)?;
    for index in 0..archive.len() {
        let mut member = archive.by_index(index)?;
        let target = destination.join(member.name());
        write_fs::path(&target)?;
        if let Some(parent) = target.parent() {
            write_fs::make_folder(parent)?;
        }
        let mut output = fs::OpenOptions::new()
            .write(true)
            .create_new(true)
            .open(&target)?;
        // The backend bounds compressed input, not Deflate output. Never trust
        // a forged directory size enough to write the entire expanded stream.
        let declared = member.size();
        let copied = io::copy(&mut member.by_ref().take(declared + 1), &mut output)?;
        ensure(copied == declared, "Tamaño ZIP extraído incorrecto")?;
        output.sync_all()?;
    }
    // Binary integrity is checked once, against the authenticated inventory.
    manifest.installed(destination, true)?;
    Ok(manifest)
}

// ZipArchive indexes names; validate raw directory records as well so duplicate
// records cannot disappear in that index. Preserve the PS check of both Unix
// symlinks and the raw Windows reparse bit, irrespective of the creator OS.
fn validate_central(input: &mut fs::File, offset: u64, allowed: &[&str]) -> Result<()> {
    input.seek(SeekFrom::Start(offset))?;
    let mut seen = HashSet::new();
    loop {
        let mut signature = [0; 4];
        input.read_exact(&mut signature)?;
        if signature != *b"PK\x01\x02" {
            break;
        }
        let mut header = [0; 42];
        input.read_exact(&mut header)?;
        let attrs = u32::from_le_bytes(
            header[34..38]
                .try_into()
                .map_err(|_| super::WriteError::new(1, "Cabecera ZIP inválida"))?,
        );
        ensure(
            attrs & 0x400 == 0 && (attrs >> 16) & 0xf000 != 0xa000,
            "Enlace ZIP rechazado",
        )?;
        let length = usize::from(u16::from_le_bytes([header[24], header[25]]));
        let extra = u16::from_le_bytes([header[26], header[27]]);
        let comment = u16::from_le_bytes([header[28], header[29]]);
        let mut name = vec![0; length];
        input.read_exact(&mut name)?;
        let name = String::from_utf8(name)
            .map_err(|_| super::WriteError::new(1, "Nombre ZIP inválido"))?;
        ensure(
            allowed.contains(&name.as_str()) && seen.insert(name),
            "Miembro ZIP no autorizado o duplicado",
        )?;
        input.seek(SeekFrom::Current(i64::from(extra) + i64::from(comment)))?;
    }
    ensure(seen.len() == allowed.len(), "ZIP incompleto")
}

#[cfg(all(test, windows, feature = "write-engine"))]
mod central_tests {
    use std::{
        fs,
        io::{Seek, Write},
        path::PathBuf,
    };

    #[test]
    fn duplicate_is_rejected_by_the_raw_central_directory_validator() {
        let parent = if std::env::var("CI").as_deref() == Ok("true") {
            PathBuf::from(std::env::var_os("RUNNER_TEMP").expect("CI root"))
        } else {
            PathBuf::from("D:/VantareServer/qa/isa-1840")
        };
        let root = parent
            .join("p4-central-tests")
            .join(crate::engine::write_fs::id().expect("ID"));
        crate::engine::context::qa_path(&root).expect("QA guard");
        fs::create_dir_all(&root).expect("owned root");
        let mut file = fs::OpenOptions::new()
            .read(true)
            .write(true)
            .create_new(true)
            .open(root.join("duplicate.central"))
            .expect("fixture");
        let name = b"bin/a.exe";
        let mut header = [0_u8; 42];
        header[24..26].copy_from_slice(
            &u16::try_from(name.len())
                .expect("name length")
                .to_le_bytes(),
        );
        for _ in 0..2 {
            file.write_all(b"PK\x01\x02").expect("signature");
            file.write_all(&header).expect("header");
            file.write_all(name).expect("name");
        }
        file.write_all(b"PK\x05\x06").expect("end");
        assert!(super::validate_central(&mut file, 0, &["bin/a.exe", "bin/b.exe"]).is_err());
        // The second name was consumed: this failed in validate_central, not
        // in ZipArchive indexing/count validation or an incomplete catalogue.
        assert_eq!(
            file.stream_position().expect("cursor"),
            u64::try_from(2 * (46 + name.len())).expect("position")
        );
    }
}

#[cfg(all(test, windows, feature = "write-engine"))]
mod capacity_tests {
    const MIB: u64 = 1024 * 1024;

    // Literal policy on purpose: changing a limit must also change this test,
    // the README and the review note of #2863.
    #[test]
    fn published_limits_are_256_384_768_mib() {
        assert_eq!(super::COMPRESSED_LIMIT, 256 * MIB);
        assert_eq!(super::MEMBER_LIMIT, 384 * MIB);
        assert_eq!(super::EXPANDED_LIMIT, 768 * MIB);
    }

    #[test]
    fn compressed_limit_accepts_256_mib_and_rejects_one_more_byte() {
        assert!(super::compressed_capacity(256 * MIB).is_ok());
        assert!(super::compressed_capacity(256 * MIB + 1).is_err());
    }

    #[test]
    fn member_limit_accepts_384_mib_and_rejects_one_more_byte() {
        assert!(super::expanded_capacity(384 * MIB, 768 * MIB).is_ok());
        assert!(super::expanded_capacity(384 * MIB + 1, 768 * MIB).is_err());
    }

    #[test]
    fn expanded_limit_accepts_768_mib_and_rejects_one_more_byte() {
        assert!(super::expanded_capacity(1, 768 * MIB).is_ok());
        assert!(super::expanded_capacity(1, 768 * MIB + 1).is_err());
    }

    #[test]
    fn capacity_verdict_is_the_extraction_verdict() {
        let at = |compressed, expanded, largest| super::Capacity {
            compressed,
            expanded,
            largest,
        };
        assert!(at(256 * MIB, 768 * MIB, 384 * MIB).check().is_ok());
        assert!(at(256 * MIB + 1, 1, 1).check().is_err());
        assert!(at(1, 768 * MIB + 1, 1).check().is_err());
        assert!(at(1, 384 * MIB + 1, 384 * MIB + 1).check().is_err());
    }
}
