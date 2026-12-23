//! El documento acompaña a cada orden sin decidir todavía (#3049): manda el
//! código de siempre. En las compilaciones de prueba cada orden compara lo que
//! dice `install.json` con lo que deduce ese código.
use super::{store, write_fs as disk};
use std::path::Path;

/// Pone `install.json` al día al acabar una orden. Nunca la hace fallar.
pub(super) fn keep(root: &Path) {
    #[cfg(feature = "test-installer")]
    let before = match store::read(root) {
        Ok(store::Stored::Ours(doc)) => Some(*doc),
        _ => None,
    };
    match store::sync(root) {
        Ok(Some(doc)) => {
            #[cfg(feature = "test-installer")]
            compare::report(root, before.as_ref(), &doc);
            #[cfg(not(feature = "test-installer"))]
            let _ = doc;
        }
        Ok(None) => {}
        Err(error) => disk::log(
            root,
            &format!("No se pudo actualizar install.json: {error}"),
        ),
    }
}

#[cfg(feature = "test-installer")]
mod compare {
    use super::super::{
        Installation, ReadError,
        ledger::{Doc, Status, Version},
        operations,
    };
    use std::{io::Write, path::Path};

    pub(super) fn report(root: &Path, before: Option<&Doc>, doc: &Doc) {
        let differences = differences(root, before, doc);
        if differences.is_empty() {
            return;
        }
        let test = std::thread::current().name().unwrap_or("?").to_owned();
        let line = format!("{test} | {}", differences.join(" | "));
        // Con la variable, se apuntan todas; sin ella, la primera detiene.
        let Some(path) = std::env::var_os("VANTARE_LEDGER_DIFFS") else {
            panic!("install.json no coincide con lo que deduce el motor: {line}");
        };
        let mut file = std::fs::OpenOptions::new()
            .append(true)
            .create(true)
            .open(path)
            .expect("diffs file");
        file.write_all(format!("{line}\n").as_bytes())
            .expect("diffs line");
    }

    /// Hay tres diferencias que no son un fallo: el documento recuerda algo que
    /// el código viejo ya no puede saber (solo si ya lo decía antes de esta
    /// orden), o una anterior ocupada, de la que no se puede saber nada.
    fn differences(root: &Path, before: Option<&Doc>, doc: &Doc) -> Vec<String> {
        let knew_confirmed = |id: Option<&String>| {
            id.zip(before)
                .is_some_and(|(id, before)| before.status(id) == Some(Status::Confirmed))
        };
        let mut found = Vec::new();
        let mut differ = |what: &str, ledger: String, engine: String| {
            if ledger != engine {
                found.push(format!("{what}: documento {ledger}, motor {engine}"));
            }
        };
        let Ok(view) = Installation::read_tolerant(root) else {
            return found;
        };
        let Some(state) = &view.state else {
            differ("activa", format!("{:?}", doc.active), "None".into());
            return found;
        };
        let active = Some(&state.active.generation);
        differ(
            "activa",
            format!("{:?}", doc.active.as_ref()),
            format!("{active:?}"),
        );
        let marker = std::fs::read(root.join("boot-pending.json"))
            .ok()
            .and_then(|raw| operations::parse_marker(&raw));
        let trial = marker.is_some_and(|marker| operations::on_trial(&marker, state, &view));
        // Confirmada antes y con un marcador que la nombra: ya abrió.
        if !(trial && knew_confirmed(active)) {
            differ(
                "a prueba",
                doc.trial().is_some().to_string(),
                trial.to_string(),
            );
        }
        let reserve = view
            .usable_previous()
            .filter(|previous| previous.generation != state.active.generation)
            .filter(|_| !operations::previous_failed(root, &view).unwrap_or(true))
            .map(|previous| &previous.generation);
        let busy = view.previous_error.as_ref().is_some_and(ReadError::is_busy);
        // Una confirmada más nueva que la activa: el código viejo la da por
        // fallida por el número.
        let newer = |id: &String| {
            doc.generations.get(id).and_then(|entry| entry.version) > doc.active_version()
        };
        let remembered = reserve.is_none()
            && knew_confirmed(doc.fallback.as_ref())
            && doc.fallback.as_ref().is_some_and(newer);
        if !busy && !remembered {
            differ(
                "reserva",
                format!("{:?}", doc.fallback.as_ref()),
                format!("{reserve:?}"),
            );
        }
        let installed = view
            .installed_version()
            .and_then(|version| Version::try_from(version.to_owned()).ok());
        // Un suelo heredado puede estar por encima de la instalada.
        let inherited = before.is_some_and(|before| before.floor == doc.floor)
            && installed.is_some_and(|installed| doc.floor > Some(installed));
        if installed.is_some() && !inherited {
            differ(
                "suelo",
                format!("{:?}", doc.floor.max(doc.active_version())),
                format!("{installed:?}"),
            );
        }
        found
    }
}
