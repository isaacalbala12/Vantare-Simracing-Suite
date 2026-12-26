//! Permisos del núcleo, por widget.
use std::path::PathBuf;
use std::time::{Duration, Instant};

use vantare_domain::widget_settings::Kind;
use vantare_ipc::control::{Feed, Policy};

/// Derechos del núcleo, como los demás overlays: sin política vigente que
/// lo permita no se ven datos. Solo se confía en un `vantare-core.exe`
/// indicado, vecino o instalado.
pub struct Derechos {
    tuberia: String,
    nucleos: Vec<PathBuf>,
    actual: usize,
    feed: Option<Feed>,
    desde: Instant,
    /// Algún widget de este programa tiene permiso.
    alguno: bool,
}

impl Derechos {
    /// Con `--nucleo` (obligatorio en `--producto`) no se busca ningún otro.
    pub fn nuevos(tuberia: &str, indicado: Option<PathBuf>) -> Self {
        let mut nucleos: Vec<PathBuf> = indicado.into_iter().collect();
        if nucleos.is_empty() {
            nucleos.extend(
                std::env::current_exe()
                    .ok()
                    .map(|e| e.with_file_name("vantare-core.exe"))
                    .filter(|p| p.is_file()),
            );
            nucleos.extend(instalados());
        }
        if nucleos.is_empty() {
            eprintln!("no encuentro vantare-core.exe; indícalo con --nucleo <ruta>");
        }
        Self {
            tuberia: tuberia.to_owned(),
            nucleos,
            actual: 0,
            feed: None,
            desde: Instant::now(),
            alguno: false,
        }
    }

    /// Mantiene la conexión y mira la política de ahora. Sin respuesta válida en 3 s prueba el
    /// siguiente núcleo conocido.
    pub fn revisar(&mut self, tipos: &[Kind]) {
        if self.feed.is_some()
            && !self.alguno
            && self.nucleos.len() > 1
            && self.desde.elapsed() > Duration::from_secs(3)
        {
            self.feed = None;
            self.actual = (self.actual + 1) % self.nucleos.len();
        }
        if self.feed.is_none()
            && let Some(nucleo) = self.nucleos.get(self.actual)
        {
            match Feed::connect(&self.tuberia, nucleo.clone()) {
                Ok(feed) => self.feed = Some(feed),
                Err(e) => eprintln!("derechos: {e}"),
            }
            self.desde = Instant::now();
        }
        self.alguno = tipos.iter().any(|t| self.permite(*t));
    }

    /// Hay política vigente que deja ver este widget.
    pub fn permite(&self, tipo: Kind) -> bool {
        self.politica().is_some_and(|p| permitido(&p.0, p.1, tipo))
    }

    /// La política vigente deja ver también lo de pago de este widget. Sin
    /// política conocida, no.
    pub fn completo(&self, tipo: Kind) -> bool {
        self.politica().is_some_and(|p| entero(&p.0, p.1, tipo))
    }

    fn politica(&self) -> Option<(Policy, u64)> {
        let politica = self.feed.as_ref()?.policy();
        Some((politica, vantare_ipc::control::wall_ms().ok()?))
    }
}

fn vigente(politica: &Policy, ahora: u64) -> bool {
    politica.current_at(ahora) && politica.state.permits_access()
}

fn permitido(politica: &Policy, ahora: u64, tipo: Kind) -> bool {
    vigente(politica, ahora) && politica.catalog.allows_widget(tipo.name())
}

fn entero(politica: &Policy, ahora: u64, tipo: Kind) -> bool {
    vigente(politica, ahora) && politica.catalog.allows_full_widget(tipo.name())
}

/// `%LOCALAPPDATA%\Programs\*\generations\*\bin\vantare-core.exe`, del más
/// reciente al más antiguo.
fn instalados() -> Vec<PathBuf> {
    let Some(local) = std::env::var_os("LOCALAPPDATA") else {
        return Vec::new();
    };
    let entradas = |dir: PathBuf| {
        std::fs::read_dir(dir)
            .into_iter()
            .flatten()
            .flatten()
            .map(|e| e.path())
            .collect::<Vec<_>>()
    };
    let mut nucleos: Vec<_> = entradas(PathBuf::from(local).join("Programs"))
        .into_iter()
        .flat_map(|raiz| entradas(raiz.join("generations")))
        .map(|generacion| generacion.join("bin/vantare-core.exe"))
        .filter_map(|p| Some((std::fs::metadata(&p).ok()?.modified().ok()?, p)))
        .collect();
    nucleos.sort_by_key(|n| std::cmp::Reverse(n.0));
    nucleos.into_iter().map(|(_, p)| p).collect()
}

#[cfg(test)]
mod pruebas {
    use super::*;
    use vantare_ipc::control::AccessState::{Active, Expired, Grace, Revoked};
    use vantare_ipc::control::CatalogAccess::{Founders, Free, LaunchV1, Pro};

    #[test]
    fn lo_de_pago_solo_con_un_derecho_vigente_de_pago() {
        let politica = |catalog, state| Policy {
            version: vantare_ipc::control::VERSION,
            epoch: 1,
            revision: 1,
            checked_at_ms: 10_000,
            signed_until_ms: Some(11_000),
            state,
            catalog,
            ..Policy::default()
        };
        let vista = |p: &Policy, ahora| {
            (
                permitido(p, ahora, Kind::FuelStrategy),
                entero(p, ahora, Kind::FuelStrategy),
            )
        };
        for (catalogo, estado, esperado) in [
            (Free, Active, (true, false)),
            (LaunchV1, Active, (true, false)),
            (Pro, Active, (true, true)),
            (Founders, Active, (true, true)),
            (Pro, Grace, (true, true)),
            (Pro, Expired, (false, false)),
            (Pro, Revoked, (false, false)),
        ] {
            let p = politica(catalogo, estado);
            assert_eq!(vista(&p, 10_000), esperado, "{catalogo:?} {estado:?}");
        }
        // Caducada, rancia o sin conocer: nada.
        let pro = politica(Pro, Active);
        assert_eq!(vista(&pro, 11_000), (false, false));
        assert_eq!(vista(&pro, 13_000), (false, false));
        assert_eq!(vista(&Policy::default(), 0), (false, false));
    }
}
