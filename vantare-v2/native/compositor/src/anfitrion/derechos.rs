//! Permisos del núcleo, por widget.
use std::path::PathBuf;
use std::time::{Duration, Instant};

use vantare_domain::widget_settings::Kind;
use vantare_ipc::control::Feed;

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
        self.feed.as_ref().is_some_and(|f| {
            let politica = f.policy();
            vantare_ipc::control::wall_ms().is_ok_and(|ahora| {
                politica.current_at(ahora)
                    && politica.state.permits_access()
                    && politica.catalog.allows_widget(tipo.name())
            })
        })
    }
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
