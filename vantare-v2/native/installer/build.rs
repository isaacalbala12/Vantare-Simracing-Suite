use std::{env, fs, path::PathBuf};

fn main() -> Result<(), Box<dyn std::error::Error>> {
    if env::var_os("CARGO_FEATURE_WRITE_ENGINE").is_some()
        && matches!(env::var("CARGO_CFG_TARGET_OS").as_deref(), Ok("windows"))
    {
        // Static imports resolve before entry(), including /S. Both installer
        // binaries only import OS DLLs: do not search the download/current dir.
        println!("cargo:rustc-link-arg-bins=/DEPENDENTLOADFLAG:0x800");
        // The engine orders run with the rights of whoever asks: never elevate.
        // With `ui`, gpui already links its own manifest and two do not fit.
        if env::var_os("CARGO_FEATURE_UI").is_none() {
            println!("cargo:rustc-link-arg-bin=vantare-motor=/MANIFEST:EMBED");
            println!("cargo:rustc-link-arg-bin=vantare-motor=/MANIFESTUAC:level='asInvoker'");
        }
    }
    println!("cargo:rerun-if-env-changed=VANTARE_VERSION");
    let version = env::var("VANTARE_VERSION").unwrap_or_else(|_| "0.0.0".into());
    println!("cargo:rustc-env=VANTARE_INSTALLER_VERSION={version}");
    // Canal del paquete (#2812): el mismo que estampa sus binarios y su manifiesto.
    // Vacío en builds de desarrollo, que no tienen producto que instalar.
    println!("cargo:rerun-if-env-changed=VANTARE_BUILD_CHANNEL");
    let channel = env::var("VANTARE_BUILD_CHANNEL").unwrap_or_default();
    println!("cargo:rustc-env=VANTARE_INSTALLER_CHANNEL={channel}");
    println!("cargo:rerun-if-env-changed=VANTARE_INSTALLER_QA_OWNER_SID");
    let sid = env::var("VANTARE_INSTALLER_QA_OWNER_SID").unwrap_or_default();
    if !sid.is_empty()
        && (!sid.starts_with("S-1-")
            || !sid
                .bytes()
                .all(|b| b == b'S' || b == b'-' || b.is_ascii_digit()))
    {
        return Err("SID de origen QA inválido".into());
    }
    println!("cargo:rustc-env=VANTARE_INSTALLER_QA_OWNER_SID={sid}");
    let out = PathBuf::from(env::var_os("OUT_DIR").ok_or("OUT_DIR ausente")?);
    if env::var_os("CARGO_FEATURE_WRITE_ENGINE").is_none() {
        return Ok(());
    }
    vantare_build_support::embed_installer(&version)?;
    let mut source = String::from(
        "pub const ARCHIVE: &[u8] = &[];\npub const UNINSTALLER: &[u8] = &[];\npub const PACKAGE_SHA: &str = \"\";\n",
    );
    if env::var_os("CARGO_FEATURE_SETUP_PAYLOAD").is_some() {
        let mut paths = Vec::new();
        for name in ["VANTARE_INSTALLER_ARCHIVE", "VANTARE_INSTALLER_UNINSTALLER"] {
            println!("cargo:rerun-if-env-changed={name}");
            let path =
                PathBuf::from(env::var_os(name).ok_or(format!("falta {name}"))?).canonicalize()?;
            println!("cargo:rerun-if-changed={}", path.display());
            paths.push(path);
        }
        println!("cargo:rerun-if-env-changed=VANTARE_INSTALLER_SHA256");
        let sha = env::var("VANTARE_INSTALLER_SHA256")?;
        if sha.len() != 64
            || !sha
                .bytes()
                .all(|b| b.is_ascii_digit() || (b'a'..=b'f').contains(&b))
        {
            return Err("SHA-256 de payload inválido".into());
        }
        // Debug emits an escaped Rust string literal, including Windows backslashes.
        let include_macro = concat!("include_", "bytes!");
        #[allow(clippy::unnecessary_debug_formatting)]
        let embedded = format!(
            "pub const ARCHIVE: &[u8] = {include_macro}({:?});\npub const UNINSTALLER: &[u8] = {include_macro}({:?});\npub const PACKAGE_SHA: &str = {sha:?};\n",
            paths[0], paths[1]
        );
        source = embedded;
    }
    fs::write(out.join("payload.rs"), source)?;
    Ok(())
}
