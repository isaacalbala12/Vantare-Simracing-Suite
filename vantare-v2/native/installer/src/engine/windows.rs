//! Owned COM/registry handles for the Windows shell projection.
#![allow(unsafe_code)] // The safe shell module validates paths and ownership first.
use super::write_fs::{Result, WriteError, ensure};
use std::{
    ffi::OsStr,
    os::windows::ffi::OsStrExt,
    path::{Path, PathBuf},
};
use windows::Win32::{
    Storage::FileSystem::{
        CopyFileW, FILE_DISPOSITION_INFO, FILE_INFO_BY_HANDLE_CLASS, FILE_RENAME_INFO,
        FileDispositionInfo, FileRenameInfo, FileRenameInfoEx, GetDriveTypeW,
        GetFileVersionInfoSizeW, GetFileVersionInfoW, GetVolumeInformationW,
        MOVEFILE_REPLACE_EXISTING, MOVEFILE_WRITE_THROUGH, MoveFileExW, SetFileInformationByHandle,
        VS_FIXEDFILEINFO, VerQueryValueW,
    },
    System::Com::CoCreateGuid,
};
use windows::{
    Win32::{
        Foundation::{HANDLE, PROPERTYKEY, RPC_E_CHANGED_MODE},
        System::Com::{
            APTTYPE, APTTYPE_MTA, APTTYPEQUALIFIER, CLSCTX_INPROC_SERVER, COINIT_APARTMENTTHREADED,
            CoCreateInstance, CoGetApartmentType, CoInitializeEx, CoTaskMemFree, CoUninitialize,
            IPersistFile, STGM_READ, STGM_READWRITE, StructuredStorage::PROPVARIANT,
        },
        UI::Shell::{
            FOLDERID_Desktop, FOLDERID_LocalAppData, FOLDERID_Profile, FOLDERID_Programs,
            FOLDERID_Startup, IShellLinkW, KF_FLAG_DONT_VERIFY, PropertiesSystem::IPropertyStore,
            SHGetKnownFolderPath, ShellLink,
        },
    },
    core::{GUID, Interface, PCWSTR},
};

fn wide(value: impl AsRef<OsStr>) -> Result<Vec<u16>> {
    let mut buffer: Vec<_> = value.as_ref().encode_wide().collect();
    ensure(!buffer.contains(&0), "Ruta con NUL rechazada")?;
    buffer.push(0);
    Ok(buffer)
}
/// Una ruta de archivo para Windows. Sin el prefijo `\\?\` corta en 260
/// letras, y los datos de la persona pueden pasarse.
fn long(path: &Path) -> Result<Vec<u16>> {
    let full = std::path::absolute(path)?;
    let plain = full.as_os_str();
    if plain.len() < 240 || plain.to_string_lossy().starts_with(r"\\") {
        return wide(plain);
    }
    let mut verbatim = std::ffi::OsString::from(r"\\?\");
    verbatim.push(plain);
    wide(verbatim)
}
fn text(value: &[u16]) -> String {
    String::from_utf16_lossy(&value[..value.iter().position(|n| *n == 0).unwrap_or(value.len())])
}
fn error(value: &windows::core::Error) -> WriteError {
    // HRESULT de ERROR_SHARING_VIOLATION y ERROR_LOCK_VIOLATION.
    let busy = matches!(value.code().0.cast_unsigned(), 0x8007_0020 | 0x8007_0021);
    WriteError::new(if busy { 2 } else { 1 }, value.to_string())
}
/// `FILEVERSION` del recurso de un ejecutable, como `mayor.menor.revisión`.
pub fn file_version(path: &Path) -> Option<String> {
    let path = wide(path.as_os_str()).ok()?;
    let size = unsafe { GetFileVersionInfoSizeW(PCWSTR(path.as_ptr()), None) };
    let mut data = vec![0_u8; usize::try_from(size).ok().filter(|size| *size > 0)?];
    unsafe { GetFileVersionInfoW(PCWSTR(path.as_ptr()), None, size, data.as_mut_ptr().cast()) }
        .ok()?;
    let mut value = std::ptr::null_mut();
    let mut length = 0;
    let root: [u16; 2] = [u16::from(b'\\'), 0];
    let found = unsafe {
        VerQueryValueW(
            data.as_ptr().cast(),
            PCWSTR(root.as_ptr()),
            &raw mut value,
            &raw mut length,
        )
    };
    let wanted = u32::try_from(size_of::<VS_FIXEDFILEINFO>()).ok()?;
    if !found.as_bool() || value.is_null() || length < wanted {
        return None;
    }
    // `value` apunta dentro de `data`, sin alineación garantizada.
    let info = unsafe { value.cast::<VS_FIXEDFILEINFO>().read_unaligned() };
    Some(format!(
        "{}.{}.{}",
        info.dwFileVersionMS >> 16,
        info.dwFileVersionMS & 0xffff,
        info.dwFileVersionLS >> 16
    ))
}
pub struct Apartment(bool);
impl Apartment {
    pub fn new() -> Result<Self> {
        match unsafe { CoInitializeEx(None, COINIT_APARTMENTTHREADED).ok() } {
            Ok(()) => Ok(Self(true)),
            Err(cause) if cause.code() == RPC_E_CHANGED_MODE => {
                let mut kind = APTTYPE::default();
                let mut qualifier = APTTYPEQUALIFIER::default();
                unsafe { CoGetApartmentType(&raw mut kind, &raw mut qualifier) }
                    .map_err(|cause| error(&cause))?;
                if kind == APTTYPE_MTA {
                    Ok(Self(false))
                } else {
                    Err(error(&cause))
                }
            }
            Err(cause) => Err(error(&cause)),
        }
    }
}
impl Drop for Apartment {
    fn drop(&mut self) {
        if self.0 {
            unsafe {
                CoUninitialize();
            }
        }
    }
}

pub fn folder(name: &str) -> Result<PathBuf> {
    let id = match name {
        "Programs" => FOLDERID_Programs,
        "DesktopDirectory" => FOLDERID_Desktop,
        "Startup" => FOLDERID_Startup,
        _ => return Err(WriteError::new(1, "Carpeta Windows desconocida")),
    };
    known_folder(id)
}
/// Carpetas reales del usuario que el instalador puede tocar, leídas por API y no del
/// entorno: el guard QA de CI nunca acepta una raíz que las contenga o caiga dentro.
pub fn real_user_folders() -> Result<Vec<PathBuf>> {
    [
        FOLDERID_Profile,
        FOLDERID_LocalAppData,
        FOLDERID_Programs,
        FOLDERID_Desktop,
        FOLDERID_Startup,
    ]
    .into_iter()
    .map(known_folder)
    .collect()
}
/// Nombre corto 8.3 de una ruta existente, si el volumen lo genera: los tests del guard
/// construyen con él un alias del perfil real que como texto no se parece al largo.
#[cfg(test)]
pub fn short_path(path: &Path) -> Result<PathBuf> {
    use std::os::windows::ffi::OsStringExt;
    use windows::Win32::Storage::FileSystem::GetShortPathNameW;
    let wide: Vec<u16> = path.as_os_str().encode_wide().chain(Some(0)).collect();
    let mut buffer = vec![0_u16; 1024];
    let length = unsafe { GetShortPathNameW(PCWSTR(wide.as_ptr()), Some(&mut buffer[..])) };
    let length = usize::try_from(length).unwrap_or(0);
    ensure(
        length > 0 && length < buffer.len(),
        "Windows no da nombre corto",
    )?;
    Ok(PathBuf::from(std::ffi::OsString::from_wide(
        &buffer[..length],
    )))
}
fn known_folder(id: GUID) -> Result<PathBuf> {
    let value = unsafe { SHGetKnownFolderPath(&raw const id, KF_FLAG_DONT_VERIFY, None) }
        .map_err(|cause| error(&cause))?;
    let path = unsafe { value.to_string() }.map_err(|cause| WriteError::new(1, cause.to_string()));
    unsafe {
        CoTaskMemFree(Some(value.0.cast()));
    }
    Ok(PathBuf::from(path?))
}
#[derive(Debug, PartialEq, Eq)]
pub struct Link {
    pub target: PathBuf,
    pub arguments: String,
    pub icon: PathBuf,
}
fn create_link() -> Result<IShellLinkW> {
    unsafe { CoCreateInstance(&ShellLink, None, CLSCTX_INPROC_SERVER) }
        .map_err(|cause| error(&cause))
}
pub fn read_link(path: &Path) -> Result<Link> {
    super::reject_links(path).map_err(|cause| WriteError::new(1, cause))?;
    let link = create_link()?;
    let persist: IPersistFile = link.cast().map_err(|cause| error(&cause))?;
    let path = wide(path)?;
    unsafe { persist.Load(PCWSTR(path.as_ptr()), STGM_READ) }.map_err(|cause| error(&cause))?;
    let mut target = vec![0; 32768];
    let mut arguments = vec![0; 32768];
    let mut icon = vec![0; 32768];
    let mut index = 0;
    unsafe {
        link.GetPath(&mut target, std::ptr::null_mut(), 0)
            .map_err(|cause| error(&cause))?;
        link.GetArguments(&mut arguments)
            .map_err(|cause| error(&cause))?;
        link.GetIconLocation(&mut icon, &raw mut index)
            .map_err(|cause| error(&cause))?;
    }
    Ok(Link {
        target: PathBuf::from(text(&target)),
        arguments: text(&arguments),
        icon: PathBuf::from(text(&icon)),
    })
}
pub fn write_link(
    path: &Path,
    value: &Link,
    app_id: Option<&str>,
    warning: &mut dyn FnMut(&str),
) -> Result<()> {
    super::reject_links(path).map_err(|cause| WriteError::new(1, cause))?;
    let link = create_link()?;
    let target = wide(&value.target)?;
    let arguments = wide(&value.arguments)?;
    let icon = wide(&value.icon)?;
    let destination = wide(path)?;
    let persist: IPersistFile = link.cast().map_err(|cause| error(&cause))?;
    if path.try_exists()? {
        // Preserve fields outside the projection (description, hotkey, working directory).
        unsafe { persist.Load(PCWSTR(destination.as_ptr()), STGM_READWRITE) }
            .map_err(|cause| error(&cause))?;
    }
    unsafe {
        link.SetPath(PCWSTR(target.as_ptr()))
            .map_err(|cause| error(&cause))?;
        link.SetArguments(PCWSTR(arguments.as_ptr()))
            .map_err(|cause| error(&cause))?;
        if !value.icon.as_os_str().is_empty() {
            link.SetIconLocation(PCWSTR(icon.as_ptr()), 0)
                .map_err(|cause| error(&cause))?;
        }
        persist
            .Save(PCWSTR(destination.as_ptr()), true)
            .map_err(|cause| error(&cause))?;
        if let Some(app_id) = app_id {
            let brand = || -> windows::core::Result<()> {
                let store: IPropertyStore = link.cast()?;
                let key = PROPERTYKEY {
                    fmtid: GUID::from_u128(0x9f4c2855_9f79_4b39_a8d0_e1d42de1d5f3),
                    pid: 5,
                };
                let value = PROPVARIANT::from(app_id);
                store.SetValue(&raw const key, &raw const value)?;
                store.Commit()?;
                persist.Save(PCWSTR(destination.as_ptr()), true)
            };
            if let Err(cause) = brand() {
                warning(&format!("No se pudo guardar AppUserModelID: {cause}"));
            }
        }
    }
    Ok(())
}
fn registry_path(prefix: &str, path: &str) -> String {
    if prefix.is_empty() {
        path.to_owned()
    } else {
        format!("{prefix}\\{path}")
    }
}
pub fn set(prefix: &str, path: &str, name: &str, value: &str) -> Result<()> {
    windows_registry::CURRENT_USER
        .create(registry_path(prefix, path))
        .map_err(|cause| error(&cause))?
        .set_string(name, value)
        .map_err(|cause| error(&cause))
}
pub fn dword(prefix: &str, path: &str, name: &str, value: u32) -> Result<()> {
    windows_registry::CURRENT_USER
        .create(registry_path(prefix, path))
        .map_err(|cause| error(&cause))?
        .set_u32(name, value)
        .map_err(|cause| error(&cause))
}
pub fn delete_value(prefix: &str, path: &str, name: &str) -> Result<()> {
    windows_registry::CURRENT_USER
        .options()
        .write()
        .open(registry_path(prefix, path))
        .map_err(|cause| error(&cause))?
        .remove_value(name)
        .map_err(|cause| error(&cause))
}
pub fn delete_key(prefix: &str, path: &str) -> Result<()> {
    match windows_registry::CURRENT_USER.remove_tree(registry_path(prefix, path)) {
        Err(cause) if cause.code() == windows::core::HRESULT::from_win32(2) => Ok(()),
        result => result.map_err(|cause| error(&cause)),
    }
}

pub fn paths_equal(left: &Path, right: &Path) -> Result<bool> {
    use windows::Win32::Globalization::{CSTR_EQUAL, CompareStringOrdinal};
    let left = wide(left.as_os_str())?;
    let right = wide(right.as_os_str())?;
    ensure(
        i32::try_from(left.len()).is_ok() && i32::try_from(right.len()).is_ok(),
        "Ruta Windows demasiado larga",
    )?;
    let result =
        unsafe { CompareStringOrdinal(&left[..left.len() - 1], &right[..right.len() - 1], true) };
    ensure(result.0 != 0, "No se pudieron comparar las rutas Windows")?;
    Ok(result == CSTR_EQUAL)
}
/// PID de un proceso vivo cuya imagen es exactamente `image`: por ruta canónica
/// (nombres 8.3 y mayúsculas incluidos), nunca por nombre. Un PID reutilizado por
/// otro programa tiene otra imagen y no cuenta (#2829). Un proceso que no se deja
/// consultar (otro usuario, protegido) se salta: quien llama cierra ese hueco
/// abriendo el archivo en exclusiva.
pub fn running_image(image: &Path) -> Result<Option<u32>> {
    use std::os::windows::io::{FromRawHandle, OwnedHandle};
    use windows::Win32::{
        Foundation::ERROR_NO_MORE_FILES,
        System::Diagnostics::ToolHelp::{
            CreateToolhelp32Snapshot, PROCESSENTRY32W, Process32FirstW, Process32NextW,
            TH32CS_SNAPPROCESS,
        },
    };
    let target = std::fs::canonicalize(image)?;
    let snapshot = unsafe { CreateToolhelp32Snapshot(TH32CS_SNAPPROCESS, 0) }
        .map_err(|cause| error(&cause))?;
    // SAFETY: handle válido recién devuelto; se posee una sola vez y se cierra al salir.
    let _owned = unsafe { OwnedHandle::from_raw_handle(snapshot.0) };
    let mut entry = PROCESSENTRY32W {
        dwSize: u32::try_from(size_of::<PROCESSENTRY32W>()).unwrap_or(0),
        ..Default::default()
    };
    let mut next = unsafe { Process32FirstW(snapshot, &raw mut entry) };
    loop {
        match next {
            Ok(()) => {}
            Err(cause) if cause.code() == ERROR_NO_MORE_FILES.to_hresult() => return Ok(None),
            Err(cause) => return Err(error(&cause)),
        }
        let pid = entry.th32ProcessID;
        if let Some(path) = process_image(pid)
            && let Ok(path) = std::fs::canonicalize(path)
            && paths_equal(&path, &target)?
        {
            return Ok(Some(pid));
        }
        next = unsafe { Process32NextW(snapshot, &raw mut entry) };
    }
}
/// Image of the process that started this one, as Windows reports it.
pub fn parent_image() -> Option<PathBuf> {
    use windows::Win32::{
        Foundation::CloseHandle,
        System::Diagnostics::ToolHelp::{
            CreateToolhelp32Snapshot, PROCESSENTRY32W, Process32FirstW, Process32NextW,
            TH32CS_SNAPPROCESS,
        },
    };
    let snapshot = unsafe { CreateToolhelp32Snapshot(TH32CS_SNAPPROCESS, 0) }.ok()?;
    let mut entry = PROCESSENTRY32W {
        dwSize: u32::try_from(std::mem::size_of::<PROCESSENTRY32W>()).ok()?,
        ..Default::default()
    };
    let mut parent = None;
    let mut next = unsafe { Process32FirstW(snapshot, &raw mut entry) };
    while next.is_ok() {
        if entry.th32ProcessID == std::process::id() {
            parent = Some(entry.th32ParentProcessID);
            break;
        }
        next = unsafe { Process32NextW(snapshot, &raw mut entry) };
    }
    let _ = unsafe { CloseHandle(snapshot) };
    process_image(parent?)
}

fn process_image(pid: u32) -> Option<PathBuf> {
    use std::os::windows::{
        ffi::OsStringExt,
        io::{FromRawHandle, OwnedHandle},
    };
    use windows::{
        Win32::System::Threading::{
            OpenProcess, PROCESS_NAME_WIN32, PROCESS_QUERY_LIMITED_INFORMATION,
            QueryFullProcessImageNameW,
        },
        core::PWSTR,
    };
    let process = unsafe { OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION, false, pid) }.ok()?;
    // SAFETY: handle válido recién devuelto; se posee una sola vez y se cierra al salir.
    let _owned = unsafe { OwnedHandle::from_raw_handle(process.0) };
    let mut buffer = vec![0_u16; 32768];
    let mut length = u32::try_from(buffer.len()).ok()?;
    unsafe {
        QueryFullProcessImageNameW(
            process,
            PROCESS_NAME_WIN32,
            PWSTR(buffer.as_mut_ptr()),
            &raw mut length,
        )
    }
    .ok()?;
    let length = usize::try_from(length).ok()?;
    Some(PathBuf::from(std::ffi::OsString::from_wide(
        buffer.get(..length)?,
    )))
}
pub fn new_id() -> Result<String> {
    Ok(format!(
        "{:032x}",
        unsafe { CoCreateGuid() }
            .map_err(|cause| error(&cause))?
            .to_u128()
    ))
}
pub fn local_volume(drive: u8, require_ntfs: bool) -> Result<()> {
    let volume = [u16::from(drive), 58, 92, 0];
    ensure(
        unsafe { GetDriveTypeW(PCWSTR(volume.as_ptr())) } != 4,
        "No se permiten unidades de red",
    )?;
    if require_ntfs {
        let mut name = [0; 32];
        unsafe {
            GetVolumeInformationW(
                PCWSTR(volume.as_ptr()),
                None,
                None,
                None,
                None,
                Some(&mut name),
            )
        }
        .map_err(|cause| error(&cause))?;
        ensure(
            text(&name) == "NTFS",
            "Se requiere NTFS para el commit atómico",
        )?;
    }
    Ok(())
}
/// `REPLACE_IF_EXISTS`, `POSIX_SEMANTICS` e `IGNORE_READONLY_ATTRIBUTE`.
const OVER: u32 = 0x1 | 0x2 | 0x40;
fn win32(error: &windows::core::Error, codes: &[u32]) -> bool {
    codes
        .iter()
        .any(|code| error.code() == windows::core::HRESULT::from_win32(*code))
}
fn failed(code: u32) -> windows::core::Error {
    windows::core::Error::from_hresult(windows::core::HRESULT::from_win32(code))
}
/// Lo que responde un Windows o un filtro que no tiene la semántica POSIX.
fn unsupported(error: &windows::core::Error) -> bool {
    win32(error, &[1, 50, 87])
}
/// Sustituye `target` por el archivo de `file`, abierto en `source` con
/// `DELETE`, en un solo renombrado: en `target` está el anterior o el nuevo,
/// también si el proceso muere, y con lectores que comparten el borrado.
/// Con `patient`, un fallo se repite un momento.
pub fn swap(file: std::fs::File, source: &Path, target: &Path, patient: bool) -> Result<()> {
    swap_with(file, source, target, patient, |file, target| {
        rename(file, target, FileRenameInfoEx, OVER)
    })
}
fn swap_with(
    file: std::fs::File,
    source: &Path,
    target: &Path,
    patient: bool,
    posix: impl Fn(&std::fs::File, &Path) -> windows::core::Result<()>,
) -> Result<()> {
    let renamed = super::installation::insist(
        |cause: &windows::core::Error| patient && !unsupported(cause),
        || {
            posix(&file, target).or_else(|cause| {
                // Sin la marca que ignora el solo lectura, se quita a mano.
                if win32(&cause, &[87]) && clear_read_only(target) {
                    posix(&file, target)
                } else {
                    Err(cause)
                }
            })
        },
    );
    let renamed = match renamed {
        Err(cause) if unsupported(&cause) => {
            drop(file);
            super::installation::insist(|_| patient, || move_over(source, target))
        }
        other => other,
    };
    // El temporal ya se creó en esa carpeta: hay permiso. Un 5, 32 o 33 aquí es
    // que otro tiene el destino.
    renamed.map_err(|cause| {
        let code = if win32(&cause, &[5, 32, 33]) { 2 } else { 1 };
        WriteError::new(code, cause.to_string())
    })
}
#[allow(clippy::permissions_set_readonly_false)] // Solo Windows: es el atributo.
fn clear_read_only(path: &Path) -> bool {
    let Ok(metadata) = std::fs::metadata(path) else {
        return false;
    };
    let mut permissions = metadata.permissions();
    if !permissions.readonly() {
        return false;
    }
    permissions.set_readonly(false);
    std::fs::set_permissions(path, permissions).is_ok()
}
fn move_over(source: &Path, target: &Path) -> windows::core::Result<()> {
    let source = long(source).map_err(|_| failed(123))?;
    let target = long(target).map_err(|_| failed(123))?;
    unsafe {
        MoveFileExW(
            PCWSTR(source.as_ptr()),
            PCWSTR(target.as_ptr()),
            MOVEFILE_REPLACE_EXISTING | MOVEFILE_WRITE_THROUGH,
        )
    }
}
/// `SetFileInformationByHandle` con un `FILE_RENAME_INFO`: la clase decide si
/// `flags` son marcas o el booleano de sustituir.
fn rename(
    file: &std::fs::File,
    target: &Path,
    class: FILE_INFO_BY_HANDLE_CLASS,
    flags: u32,
) -> windows::core::Result<()> {
    use std::os::windows::io::AsRawHandle;
    let name = long(target).map_err(|_| failed(123))?;
    // The structure ends in its name: one zeroed buffer, aligned for the header.
    let size = std::mem::offset_of!(FILE_RENAME_INFO, FileName) + size_of_val(name.as_slice());
    let mut buffer = vec![0_u64; size.div_ceil(size_of::<u64>())];
    let info = buffer.as_mut_ptr().cast::<FILE_RENAME_INFO>();
    let length = |bytes: usize| u32::try_from(bytes).map_err(|_| failed(123));
    unsafe {
        (*info).Anonymous.Flags = flags;
        (*info).FileNameLength = length(size_of_val(name.as_slice()) - size_of::<u16>())?;
        std::ptr::copy_nonoverlapping(
            name.as_ptr(),
            (&raw mut (*info).FileName).cast::<u16>(),
            name.len(),
        );
        SetFileInformationByHandle(
            HANDLE(file.as_raw_handle()),
            class,
            info.cast(),
            length(size)?,
        )
    }
}
/// Renames the file behind this handle inside its volume, whatever its path
/// holds by then. It never replaces a file and never becomes a copy: across
/// volumes it fails. The handle must have been opened with `DELETE` access.
pub fn rename_open(file: &std::fs::File, target: &Path) -> std::io::Result<()> {
    rename(file, target, FileRenameInfo, 0).map_err(Into::into)
}
/// Removes the file behind this handle, whatever its path holds by then. The
/// handle must have been opened with `DELETE` access.
pub fn delete_open(file: &std::fs::File) -> Result<()> {
    use std::os::windows::io::AsRawHandle;
    let info = FILE_DISPOSITION_INFO { DeleteFile: true };
    unsafe {
        SetFileInformationByHandle(
            HANDLE(file.as_raw_handle()),
            FileDispositionInfo,
            (&raw const info).cast(),
            u32::try_from(size_of::<FILE_DISPOSITION_INFO>()).expect("one flag"),
        )
    }
    .map_err(|cause| error(&cause))
}
pub fn copy_new(source: &Path, target: &Path) -> Result<()> {
    let (from, to) = (long(source)?, long(target)?);
    unsafe { CopyFileW(PCWSTR(from.as_ptr()), PCWSTR(to.as_ptr()), true) }.map_err(|cause| {
        let cause = error(&cause);
        let message = format!("{}: {cause}", source.display());
        WriteError::new(cause.code, message)
    })
}
pub fn registry_string(
    prefix: &str,
    path: &str,
    name: &str,
    allow_dword: bool,
) -> Result<Option<String>> {
    let Ok(key) = windows_registry::CURRENT_USER.open(registry_path(prefix, path)) else {
        return Ok(None);
    };
    let Ok(value) = key.get_value(name) else {
        return Ok(None);
    };
    ensure(value.len() <= 65536, "Valor de registro demasiado grande")?;
    // Never resolve environment variables into a different installation root.
    ensure(
        value.ty() != windows_registry::Type::ExpandString,
        "REG_EXPAND_SZ no compatible; no se modifica la instalación",
    )?;
    Ok(
        if allow_dword && value.ty() == windows_registry::Type::U32 {
            u32::try_from(value).ok().map(|value| value.to_string())
        } else {
            String::try_from(value).ok()
        },
    )
}
/// El valor existe, sea del tipo que sea: `registry_string` devuelve `None`
/// también para uno que no es texto (#2817).
pub fn registry_value_exists(prefix: &str, path: &str, name: &str) -> bool {
    windows_registry::CURRENT_USER
        .open(registry_path(prefix, path))
        .is_ok_and(|key| key.get_value(name).is_ok())
}
pub fn registry_exists(prefix: &str, path: &str) -> bool {
    windows_registry::CURRENT_USER
        .open(registry_path(prefix, path))
        .is_ok()
}

#[cfg(test)]
mod tests {
    use super::*;
    // A passing test leaves nothing in the shared QA root; a failed one keeps its tree.
    struct Cleanup(PathBuf);
    impl Drop for Cleanup {
        fn drop(&mut self) {
            if !std::thread::panicking() {
                let _ = std::fs::remove_dir_all(&self.0);
            }
        }
    }
    /// Un dato de la persona puede tener una ruta de más de 260 letras: las
    /// licencias apartadas (`binding-….corrupto`) la tienen.
    #[test]
    fn a_path_beyond_max_path_is_copied_moved_and_renamed() {
        use std::os::windows::fs::OpenOptionsExt;
        let root = std::env::temp_dir().join(format!("vantare-larga-{}", std::process::id()));
        let folder = root.join("a".repeat(120)).join("b".repeat(120));
        std::fs::create_dir_all(&folder).expect("folder");
        let _cleanup = Cleanup(root);
        let at = |name: &str| folder.join(format!("{name}{}", "c".repeat(60)));
        std::fs::write(at("origen"), b"dato").expect("source");
        assert!(at("origen").as_os_str().len() > 300);
        copy_new(&at("origen"), &at("copia")).expect("copy");
        assert!(copy_new(&at("origen"), &at("copia")).is_err(), "no replace");
        move_over(&at("copia"), &at("movida")).expect("move");
        let file = std::fs::OpenOptions::new()
            .access_mode(0x0001_0000)
            .open(at("movida"))
            .expect("open");
        rename_open(&file, &at("final")).expect("rename");
        drop(file);
        assert_eq!(std::fs::read(at("final")).expect("read"), b"dato");
        let missing = copy_new(&folder.join("no-esta"), &at("x")).expect_err("missing");
        assert!(missing.to_string().contains("no-esta"), "{missing}");
    }
    #[test]
    fn environment_shortcut_target_is_expanded_instead_of_returning_raw_path() {
        // The queue points TEMP outside the QA guard, so local runs use the shared QA root.
        let (variable, parent) = if std::env::var("CI").as_deref() == Ok("true") {
            (
                "RUNNER_TEMP",
                PathBuf::from(std::env::var_os("RUNNER_TEMP").expect("CI root")),
            )
        } else {
            if !Path::new("D:/VantareServer/qa").is_dir() {
                eprintln!(
                    "omitido: no existe la raíz QA D:/VantareServer/qa; este test solo corre en el servidor o en CI"
                );
                return;
            }
            let variable = "VANTARE_QA_SHORTCUT_ROOT";
            let parent = PathBuf::from("D:/VantareServer/qa/isa-1840");
            std::fs::create_dir_all(&parent).expect("QA parent");
            // SAFETY: the name is exclusive to this test and only this test reads it
            // (through the shell expansion below). On Windows `set_var` calls
            // SetEnvironmentVariableW, which is thread-safe at system level, and the
            // queue and CI run nextest (one process per test).
            unsafe { std::env::set_var(variable, &parent) };
            (variable, parent)
        };
        let name = format!(
            "Vantare link env {}",
            super::super::write_fs::id().expect("ID")
        );
        let root = parent.join(&name);
        super::super::context::qa_path(&root).expect("QA guard");
        let _cleanup = Cleanup(root.clone());
        std::fs::create_dir_all(&root).expect("owned root");
        let target = root.join("fixture.exe");
        std::fs::write(&target, b"inert fixture").expect("owned target");
        let path = root.join("environment.lnk");
        let _apartment = Apartment::new().expect("COM");
        let link = create_link().expect("link");
        let environment =
            wide(format!("%{variable}%\\{name}\\fixture.exe")).expect("UTF-16 fixture");
        let destination = wide(&path).expect("UTF-16 fixture");
        unsafe {
            link.SetPath(PCWSTR(environment.as_ptr()))
                .expect("environment target");
            link.cast::<IPersistFile>()
                .expect("persist")
                .Save(PCWSTR(destination.as_ptr()), true)
                .expect("save fixture");
        }
        let loaded = create_link().expect("load raw link");
        unsafe {
            loaded
                .cast::<IPersistFile>()
                .expect("persist")
                .Load(PCWSTR(destination.as_ptr()), STGM_READ)
                .expect("load fixture");
            let mut raw = vec![0; 32768];
            loaded
                .GetPath(&mut raw, std::ptr::null_mut(), 4)
                .expect("raw path");
            assert!(
                text(&raw).contains(&format!("%{variable}%")),
                "fixture must exercise environment expansion"
            );
        }
        let actual = read_link(&path).expect("expanded target");
        assert!(super::super::context::same_path(&actual.target, &target).expect("same target"));
    }
    #[test]
    fn a_rename_through_the_handle_never_replaces_and_never_leaves_the_volume() {
        let parent = if std::env::var("CI").as_deref() == Ok("true") {
            PathBuf::from(std::env::var_os("RUNNER_TEMP").expect("CI root"))
        } else {
            PathBuf::from("D:/VantareServer/qa/isa-1840")
        };
        let id = super::super::write_fs::id().expect("ID");
        let root = parent.join(format!("rename-open-{id}"));
        super::super::context::qa_path(&root).expect("QA guard");
        let _cleanup = Cleanup(root.clone());
        std::fs::create_dir_all(&root).expect("owned root");
        let [from, taken, fresh] = ["a.bin", "b.bin", "c.bin"].map(|name| root.join(name));
        std::fs::write(&from, b"moved").expect("source");
        std::fs::write(&taken, b"kept").expect("existing target");
        let file = super::super::write_fs::open_recording(&from, true).expect("owned handle");
        assert!(rename_open(&file, &taken).is_err(), "never replaces");
        // Another volume would need a copy: the rename refuses (ERROR_NOT_SAME_DEVICE).
        let own = root.to_string_lossy().as_bytes()[0].to_ascii_uppercase();
        let other = (*b"CD")
            .into_iter()
            .filter(|drive| *drive != own)
            .map(|drive| PathBuf::from(format!("{}:\\", char::from(drive))))
            .find(|volume| volume.is_dir());
        if let Some(volume) = &other {
            let outside = volume.join(format!("vantare-rename-open-{id}.bin"));
            let error = rename_open(&file, &outside).expect_err("another volume");
            let not_same_device = windows::core::HRESULT::from_win32(17).0;
            assert_eq!(error.raw_os_error(), Some(not_same_device));
            assert!(!outside.exists(), "never a copy");
        } else {
            eprintln!("omitido: este equipo no tiene un segundo volumen C: o D:");
        }
        rename_open(&file, &fresh).expect("a new name in the same volume");
        drop(file);
        assert!(!from.exists());
        assert_eq!(std::fs::read(&fresh).expect("renamed"), b"moved");
        assert_eq!(std::fs::read(&taken).expect("untouched"), b"kept");
    }
    #[test]
    fn without_posix_semantics_the_replacement_falls_back_to_one_move() {
        let parent = if std::env::var("CI").as_deref() == Ok("true") {
            PathBuf::from(std::env::var_os("RUNNER_TEMP").expect("CI root"))
        } else {
            PathBuf::from("D:/VantareServer/qa/isa-1840")
        };
        let root = parent.join(format!(
            "swap-{}",
            super::super::write_fs::id().expect("ID")
        ));
        super::super::context::qa_path(&root).expect("QA guard");
        let _cleanup = Cleanup(root.clone());
        std::fs::create_dir_all(&root).expect("owned root");
        let [source, target] = ["new.tmp", "document.json"].map(|name| root.join(name));
        for code in [1, 50, 87] {
            std::fs::write(&target, b"old").expect("target");
            let file = super::super::write_fs::create_staged(&source, b"new").expect("temporary");
            swap_with(file, &source, &target, true, |_, _| Err(failed(code))).expect("fallback");
            assert_eq!(std::fs::read(&target).expect("replaced"), b"new", "{code}");
            assert!(!source.exists(), "{code}");
        }
    }
    #[test]
    fn existing_mta_remains_initialized_after_shell_apartment_is_dropped() {
        std::thread::spawn(|| {
            use windows::Win32::System::Com::COINIT_MULTITHREADED;
            unsafe { CoInitializeEx(None, COINIT_MULTITHREADED).ok() }.expect("own MTA");
            let owner = Apartment(true);
            let borrowed = Apartment::new().expect("reuse existing MTA");
            let link = create_link().expect("shell COM works in MTA");
            drop(borrowed);
            let mut kind = APTTYPE::default();
            let mut qualifier = APTTYPEQUALIFIER::default();
            unsafe { CoGetApartmentType(&raw mut kind, &raw mut qualifier) }
                .expect("caller MTA still initialized");
            assert_eq!(kind, APTTYPE_MTA);
            drop(link);
            drop(owner);
        })
        .join()
        .expect("MTA thread");
    }
    #[test]
    fn native_shortcut_roundtrip_preserves_brand_and_repeated_projection() {
        let parent = if std::env::var("CI").as_deref() == Ok("true") {
            PathBuf::from(std::env::var_os("RUNNER_TEMP").expect("CI root"))
        } else {
            PathBuf::from("D:/VantareServer/qa/isa-1840")
        };
        let root = parent
            .join("p5-shortcut-tests")
            .join(super::super::write_fs::id().expect("ID"));
        super::super::context::qa_path(&root).expect("QA guard");
        std::fs::create_dir_all(&root).expect("owned folder");
        let _apartment = Apartment::new().expect("COM");
        let path = root.join("Vantare.lnk");
        let target = root.join("vantare.exe");
        std::fs::write(&target, b"inert fixture").expect("owned target");
        let value = Link {
            target: target.clone(),
            arguments: "--beta -Root \"fixture\" --background".into(),
            icon: target,
        };
        let initial = create_link().expect("initial link");
        let initial_target = wide(&value.target).expect("UTF-16 fixture");
        let description = wide("description outside projection").expect("UTF-16 fixture");
        let destination = wide(&path).expect("UTF-16 fixture");
        unsafe {
            initial
                .SetPath(PCWSTR(initial_target.as_ptr()))
                .expect("initial target");
            initial
                .SetDescription(PCWSTR(description.as_ptr()))
                .expect("description");
            initial
                .cast::<IPersistFile>()
                .expect("persist")
                .Save(PCWSTR(destination.as_ptr()), true)
                .expect("initial save");
        }
        for _ in 0..2 {
            let mut warnings = Vec::new();
            write_link(
                &path,
                &value,
                Some("Vantare.SimracingSuite"),
                &mut |message| {
                    warnings.push(message.to_owned());
                },
            )
            .expect("save");
            assert!(warnings.is_empty(), "{warnings:?}");
            let actual = read_link(&path).expect("read");
            assert!(
                super::super::context::same_path(&actual.target, &value.target).expect("target")
            );
            assert!(super::super::context::same_path(&actual.icon, &value.icon).expect("icon"));
            assert_eq!(actual.arguments, value.arguments);
            let link = create_link().expect("link");
            let persist: IPersistFile = link.cast().expect("persist");
            let file = wide(&path).expect("UTF-16 fixture");
            unsafe {
                persist
                    .Load(PCWSTR(file.as_ptr()), STGM_READ)
                    .expect("load brand");
                let mut description = [0; 128];
                link.GetDescription(&mut description)
                    .expect("retained description");
                assert_eq!(text(&description), "description outside projection");
                let store: IPropertyStore = link.cast().expect("store");
                let key = PROPERTYKEY {
                    fmtid: GUID::from_u128(0x9f4c2855_9f79_4b39_a8d0_e1d42de1d5f3),
                    pid: 5,
                };
                let variant = store.GetValue(&raw const key).expect("brand");
                let value = windows::core::BSTR::try_from(&variant).expect("brand string");
                assert_eq!(value.to_string(), "Vantare.SimracingSuite");
            }
        }
        assert_eq!(std::fs::read_dir(&root).expect("folder").count(), 2);
    }
}
