//! `vantare-relativo` (#3048): el Relative sobre el compositor propio, con las
//! fotos del núcleo por su tubería. Conducta de `vantare-overlays`: disposición
//! guardada, `--control-stdin`, `--start-hidden` y clics que atraviesan.

// Geometría y tiempos: conversiones entre enteros pequeños y coma flotante.
#![allow(
    clippy::cast_possible_truncation,
    clippy::cast_precision_loss,
    clippy::cast_sign_loss,
    // Un diseño declarativo se lee mejor entero que troceado.
    clippy::too_many_lines
)]

#[cfg(all(feature = "paquete", feature = "desarrollo-sin-derechos"))]
compile_error!("el paquete para usuarios no puede compilarse sin comprobación de derechos");

#[cfg(not(windows))]
fn main() {
    eprintln!("vantare-relativo requiere Windows");
}

#[cfg(windows)]
fn main() -> std::process::ExitCode {
    use vantare_compositor::datos::opciones;
    let opciones = match opciones::leer(std::env::args().skip(1)) {
        Ok(o) => o,
        Err(error) => {
            eprintln!("vantare-relativo: {error}\n{}", opciones::USO);
            return 2.into();
        }
    };
    if std::env::var_os("VANTARE_SIN_GRAFICOS").is_some() {
        eprintln!("vantare-relativo: VANTARE_SIN_GRAFICOS está activo; no se abre nada");
        return 3.into();
    }
    match programa::ejecutar(&opciones) {
        Ok(()) => std::process::ExitCode::SUCCESS,
        Err(error) => {
            eprintln!("vantare-relativo: {error}");
            std::process::ExitCode::FAILURE
        }
    }
}

#[cfg(windows)]
mod programa {
    use std::mem::size_of;
    use std::path::PathBuf;
    use std::sync::atomic::{AtomicBool, Ordering};
    use std::sync::{Arc, Mutex};
    use std::time::{Duration, Instant};

    use serde_json::{Value, json};
    use vantare_compositor::datos::demo::{self, Demo};
    use vantare_compositor::datos::diseno;
    use vantare_compositor::datos::disposicion::{self, Monitor, Sitio};
    use vantare_compositor::datos::fuente::Canal;
    use vantare_compositor::datos::modelo::{Ajustes, Memoria, modelo_de_texto};
    use vantare_compositor::datos::opciones::Opciones;
    use vantare_compositor::datos::recursos;
    use vantare_compositor::escena::Escena;
    use vantare_compositor::escena::capas::{Instante, Lote};
    use vantare_compositor::plataforma::{Bucle, Modo, Plataforma, Suceso};
    use vantare_domain::Snapshot;
    use vantare_domain::format::{Language, waiting_text};
    use vantare_domain::geometry::Geometry;
    use vantare_domain::widget_session::ShowIn;
    use vantare_domain::widget_settings::Settings;
    use vantare_domain::widget_settings::relative::Settings as RelativeSettings;
    use vantare_ipc::control::Feed;
    use vantare_ipc::layout::{Document, Instance, Layout, OffTrack, Presentation};
    use windows::Win32::Foundation::{COLORREF, LPARAM, RECT};
    use windows::Win32::Graphics::Gdi::{
        EnumDisplayMonitors, GetMonitorInfoW, HDC, HMONITOR, MONITORINFO,
    };
    use windows::Win32::UI::HiDpi::{
        DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2, GetDpiForMonitor, MDT_EFFECTIVE_DPI,
        SetProcessDpiAwarenessContext,
    };
    use windows::Win32::UI::WindowsAndMessaging::{LWA_ALPHA, SetLayeredWindowAttributes};
    use windows::core::BOOL;

    /// Cada cuánto se miran disposición, mostrar/ocultar y derechos.
    const REVISION: f64 = 0.25;

    type Buzon = Arc<Mutex<Option<Arc<Snapshot>>>>;

    pub fn ejecutar(o: &Opciones) -> Result<(), String> {
        // SAFETY: antes de crear ventanas o consultar monitores; si ya estaba fijado, se ignora.
        let _ya_fijado =
            unsafe { SetProcessDpiAwarenessContext(DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2) };
        let fuentes = std::env::temp_dir().join("vantare-relativo-fuentes");
        recursos::volcar_fuentes(&fuentes).map_err(|e| format!("fuentes: {e}"))?;

        // La demostración no lee la disposición del usuario salvo que se le dé.
        let ruta = match (&o.layout, o.demo) {
            (Some(ruta), _) => Some(ruta.clone()),
            (None, true) => None,
            (None, false) => Some(vantare_ipc::layout::default_path().map_err(|e| e.to_string())?),
        };
        let mut documento = ruta
            .clone()
            .map(Document::open)
            .transpose()
            .map_err(|e| format!("disposición: {e}"))?;
        let mut presentacion = ruta
            .as_deref()
            .map(Presentation::watch)
            .transpose()
            .map_err(|e| format!("disposición: {e}"))?;

        let bucle = Bucle::nuevo().map_err(|e| e.to_string())?;
        let cerrar = Arc::new(AtomicBool::new(false));
        if o.control_stdin {
            let (cerrar, aviso) = (cerrar.clone(), bucle.avisador());
            // EOF del supervisor. El hilo muere con el proceso.
            std::thread::spawn(move || {
                match std::io::copy(&mut std::io::stdin().lock(), &mut std::io::sink()) {
                    Ok(_) => {
                        cerrar.store(true, Ordering::Relaxed);
                        if let Err(e) = aviso.avisar() {
                            eprintln!("aviso de cierre: {e}");
                        }
                    }
                    Err(e) => eprintln!("stdin falló: {e}"),
                }
            });
        }

        let mut monitores = monitores();
        let mut layout = disposicion_actual(documento.as_ref(), &monitores);
        let demanda = Arc::new(Mutex::new(None));
        let buzon: Buzon = Arc::default();
        let demo = o.demo.then(Demo::nueva).transpose()?;
        let mut derechos = None;
        let lector = if o.demo {
            None
        } else {
            let nombre = match &o.tuberia {
                Some(nombre) => nombre.clone(),
                None => vantare_ipc::default_pipe_name().map_err(|e| e.to_string())?,
            };
            if cfg!(feature = "desarrollo-sin-derechos") {
                println!("COMPILACIÓN DE DESARROLLO: sin comprobación de derechos");
            } else {
                derechos = Some(Derechos::nuevos(&nombre, o.nucleo.clone()));
            }
            let mut canal = Canal::abrir(Some(&nombre))?;
            canal.pedir(layout.demand())?;
            let (buzon, cerrar, demanda, aviso) = (
                buzon.clone(),
                cerrar.clone(),
                demanda.clone(),
                bucle.avisador(),
            );
            Some(std::thread::spawn(move || {
                let mut avisado = false;
                while !cerrar.load(Ordering::Relaxed) {
                    if !avisado && canal.incompatible() {
                        eprintln!(
                            "Componentes incompatibles. Reinstala la misma versión de Vantare"
                        );
                        avisado = true;
                    }
                    if let Some(nueva) = demanda.lock().ok().and_then(|mut d| d.take())
                        && let Err(e) = canal.pedir(nueva)
                    {
                        eprintln!("demanda: {e}");
                    }
                    if let Some(foto) = canal.siguiente(Duration::from_millis(100)) {
                        if let Ok(mut b) = buzon.lock() {
                            *b = Some(foto);
                        }
                        if let Err(e) = aviso.avisar() {
                            eprintln!("aviso del lector: {e}");
                            return;
                        }
                    }
                }
            }))
        };

        let mut ajustes = disposicion::ajustes(&layout);
        let (mut sitio, mut instancia_visible) = colocar(&layout, &ajustes, &monitores);
        ajustes.zoom = sitio.zoom;
        let mut lienzo = Lienzo::nuevo(sitio, &ajustes, &fuentes)?;
        lienzo.opacidad(&layout)?;
        let mut oculto = o.start_hidden;
        let mut foto: Option<Arc<Snapshot>> = None;
        let mut memoria = Memoria::default();
        let mut tabla: Option<Value> = None;
        let mut indice = 0_u32;
        let mut siguiente_demo = 0.0;
        let mut siguiente_revision = 0.0;
        let mut pendiente = true;
        let mut ultimo_estado = String::new();

        while !cerrar.load(Ordering::Relaxed) {
            let ahora = lienzo.ahora()?;
            if let Some(demo) = demo.as_ref().filter(|_| ahora >= siguiente_demo) {
                let t = f64::from(indice) * demo::PASO_S;
                // Al volver a empezar no hay adelantamientos que destellar.
                if t >= demo::DURACION_S {
                    indice = 0;
                    memoria = Memoria::default();
                }
                let nueva = demo.foto(f64::from(indice) * demo::PASO_S);
                indice += 1;
                siguiente_demo = ahora + demo::PASO_S;
                tabla = Some(memoria.pintar(&nueva, &ajustes, ahora));
                foto = Some(Arc::new(nueva));
                pendiente = true;
            }
            if ahora >= siguiente_revision {
                siguiente_revision = ahora + REVISION;
                if let Some(d) = &mut documento {
                    match d.poll() {
                        Ok(true) => {
                            layout = disposicion_actual(Some(d), &monitores);
                            let anteriores = ajustes.clone();
                            ajustes = disposicion::ajustes(&layout);
                            if let Ok(mut pedida) = demanda.lock() {
                                *pedida = Some(layout.demand());
                            }
                            let nuevo = colocar(&layout, &ajustes, &monitores);
                            instancia_visible = nuevo.1;
                            ajustes.zoom = nuevo.0.zoom;
                            if nuevo.0 != sitio || ajustes != anteriores {
                                sitio = nuevo.0;
                                let antes = lienzo.ahora()?;
                                lienzo = Lienzo::nuevo(sitio, &ajustes, &fuentes)?;
                                siguiente_demo -= antes - lienzo.ahora()?;
                            }
                            tabla = foto.as_deref().map(|f| memoria.pintar(f, &ajustes, ahora));
                            lienzo.opacidad(&layout)?;
                            pendiente = true;
                        }
                        Ok(false) => {}
                        Err(e) => eprintln!("disposición no válida; se conserva la anterior: {e}"),
                    }
                }
                if let Some(p) = &mut presentacion {
                    match p.poll() {
                        Ok(Some(mostrar)) => {
                            oculto = !mostrar;
                            pendiente = true;
                        }
                        Ok(None) => {}
                        Err(e) => eprintln!("mostrar/ocultar: {e}"),
                    }
                }
                if derechos.as_mut().is_some_and(Derechos::revisar) {
                    pendiente = true;
                }
                // Destellos y pulso caducan sin foto nueva.
                if memoria.activa() {
                    tabla = foto.as_deref().map(|f| memoria.pintar(f, &ajustes, ahora));
                    pendiente = true;
                }
            }
            if pendiente {
                pendiente = false;
                let idioma = layout.preferences.language;
                let permitido = derechos.as_ref().is_none_or(|d| d.permitido);
                let mut m = if permitido {
                    tabla
                        .clone()
                        .unwrap_or_else(|| modelo_de_texto(waiting_text(idioma, false), &ajustes))
                } else {
                    modelo_de_texto(sin_acceso(idioma), &ajustes)
                };
                let visible =
                    !oculto && instancia_visible && disposicion::visible(&layout, foto.as_deref());
                m["en_garaje"] = json!(!visible);
                let estado = match (visible, permitido) {
                    (false, _) => "oculto (disposición, sesión, fuera de pista o sin mostrar)",
                    (true, false) => "sin acceso: abre Vantare e inicia sesión",
                    (true, true) if foto.is_none() => "esperando al núcleo de Vantare",
                    (true, true) => "mostrando",
                };
                if estado != ultimo_estado {
                    println!("{estado}");
                    estado.clone_into(&mut ultimo_estado);
                }
                if let Err(e) = lienzo.pintar(&m) {
                    eprintln!("{e}; se reconstruye la ventana");
                    lienzo = Lienzo::nuevo(sitio, &ajustes, &fuentes)?;
                    lienzo.pintar(&m)?;
                }
            }
            let mut limite = siguiente_revision;
            if demo.is_some() {
                limite = limite.min(siguiente_demo);
            }
            match lienzo.esperar(&bucle, limite)? {
                Suceso::Cerrar => break,
                Suceso::ModeloNuevo => {
                    if let Some(nueva) = buzon.lock().ok().and_then(|mut b| b.take()) {
                        tabla = Some(memoria.pintar(&nueva, &ajustes, lienzo.ahora()?));
                        foto = Some(nueva);
                        pendiente = true;
                    }
                }
                Suceso::Fotograma(t) => lienzo.avanzar(t)?,
                Suceso::PantallasCambiadas => {
                    monitores = self::monitores();
                    layout = disposicion_actual(documento.as_ref(), &monitores);
                    (sitio, instancia_visible) = colocar(&layout, &ajustes, &monitores);
                    ajustes.zoom = sitio.zoom;
                    let antes = lienzo.ahora()?;
                    lienzo = Lienzo::nuevo(sitio, &ajustes, &fuentes)?;
                    siguiente_demo -= antes - lienzo.ahora()?;
                    lienzo.opacidad(&layout)?;
                    pendiente = true;
                }
                Suceso::FicheroCambiado(_) => {}
            }
        }
        cerrar.store(true, Ordering::Relaxed);
        if let Some(hilo) = lector
            && hilo.join().is_err()
        {
            eprintln!("el lector de la tubería terminó con pánico");
        }
        Ok(())
    }

    fn sin_acceso(idioma: Language) -> &'static str {
        match idioma {
            Language::Es => "Inicia sesión en Vantare para ver tus overlays",
            Language::En => "Sign in to Vantare to see your overlays",
        }
    }

    /// La disposición guardada o, si no hay fichero, el Relative arriba a la
    /// derecha del primer monitor (no se escribe nada en disco).
    fn disposicion_actual(documento: Option<&Document>, monitores: &[Monitor]) -> Layout {
        if let Some(d) = documento.filter(|d| d.exists()) {
            return d.layout().clone();
        }
        let ancho = diseno::ancho(&disposicion::ajustes(&Layout::default()));
        let (x, y) = monitores.first().map_or((0.0, 0.0), |m| {
            (
                (m.x + m.ancho) as f32 / m.escala - ancho - 24.0,
                m.y as f32 / m.escala + 24.0,
            )
        });
        let mut layout = Layout::default();
        layout.instances.push(Instance {
            id: "relative".into(),
            x,
            y,
            visible: true,
            show_in: ShowIn::default(),
            opacity: 1.0,
            geometry: Geometry::default(),
            settings: Settings::Relative(RelativeSettings::default()),
            off_track: OffTrack::default(),
        });
        layout
    }

    /// Sitio de la ventana y si la instancia cae en algún monitor.
    fn colocar(layout: &Layout, ajustes: &Ajustes, monitores: &[Monitor]) -> (Sitio, bool) {
        let sitio = disposicion::relative(layout)
            .and_then(|(i, _)| disposicion::sitio(i, ajustes, monitores));
        (
            sitio.unwrap_or(Sitio {
                x: 0,
                y: 0,
                ancho: 1,
                alto: 1,
                zoom: 1.0,
            }),
            sitio.is_some(),
        )
    }

    fn monitores() -> Vec<Monitor> {
        unsafe extern "system" fn anotar(m: HMONITOR, _: HDC, _: *mut RECT, lista: LPARAM) -> BOOL {
            // SAFETY: `lista` es el Vec vivo que pasa `monitores` a la enumeración síncrona.
            let lista = unsafe { &mut *(lista.0 as *mut Vec<(bool, Monitor)>) };
            let mut info = MONITORINFO {
                cbSize: size_of::<MONITORINFO>() as u32,
                ..Default::default()
            };
            let (mut dpi, mut dpi_y) = (96, 96);
            // SAFETY: monitor de la enumeración y punteros locales válidos.
            unsafe {
                if GetMonitorInfoW(m, &raw mut info).as_bool()
                    && GetDpiForMonitor(m, MDT_EFFECTIVE_DPI, &raw mut dpi, &raw mut dpi_y).is_ok()
                {
                    let r = info.rcMonitor;
                    lista.push((
                        info.dwFlags & 1 != 0,
                        Monitor {
                            x: r.left,
                            y: r.top,
                            ancho: r.right - r.left,
                            alto: r.bottom - r.top,
                            escala: dpi as f32 / 96.0,
                        },
                    ));
                }
            }
            true.into()
        }
        let mut lista: Vec<(bool, Monitor)> = Vec::new();
        // SAFETY: enumeración síncrona; el puntero no sobrevive a la llamada.
        let bien = unsafe {
            EnumDisplayMonitors(None, None, Some(anotar), LPARAM((&raw mut lista) as isize))
        };
        if !bien.as_bool() {
            eprintln!("no se pudieron enumerar los monitores");
        }
        lista.sort_by_key(|(principal, _)| !principal);
        lista.into_iter().map(|(_, m)| m).collect()
    }

    /// Ventana y escena con la receta de los ajustes, ya a su tamaño.
    struct Lienzo {
        plataforma: Plataforma,
        escena: Escena,
    }

    impl Lienzo {
        fn nuevo(
            sitio: Sitio,
            ajustes: &Ajustes,
            fuentes: &std::path::Path,
        ) -> Result<Self, String> {
            let region = RECT {
                left: sitio.x,
                top: sitio.y,
                right: sitio.x + sitio.ancho,
                bottom: sitio.y + sitio.alto,
            };
            Ok(Self {
                plataforma: Plataforma::nueva(Modo::Monitor, region, fuentes)
                    .map_err(|e| e.to_string())?,
                escena: Escena::nueva(recursos::receta_de(ajustes, sitio.zoom)?.receta),
            })
        }

        fn ahora(&self) -> Result<f64, String> {
            Ok(self.plataforma.ahora().map_err(|e| e.to_string())?.0)
        }

        fn opacidad(&self, layout: &Layout) -> Result<(), String> {
            let opacidad = disposicion::relative(layout).map_or(1.0, |(i, _)| i.opacity);
            for hwnd in self.plataforma.ventanas() {
                // SAFETY: ventanas vivas de este hilo, ya creadas como `WS_EX_LAYERED`.
                unsafe {
                    SetLayeredWindowAttributes(
                        hwnd,
                        COLORREF(0),
                        (opacidad.clamp(0.0, 1.0) * 255.0) as u8,
                        LWA_ALPHA,
                    )
                }
                .map_err(|e| e.to_string())?;
            }
            Ok(())
        }

        fn pintar(&mut self, modelo: &Value) -> Result<(), String> {
            let ahora = self.plataforma.ahora().map_err(|e| e.to_string())?;
            let lote = self
                .escena
                .actualizar(modelo, ahora, &self.plataforma.texto)
                .map_err(|e| e.to_string())?;
            self.aplicar(&lote)
        }

        fn avanzar(&mut self, t: Instante) -> Result<(), String> {
            let lote = self.escena.avanzar(t).map_err(|e| e.to_string())?;
            self.aplicar(&lote)
        }

        fn aplicar(&mut self, lote: &Lote) -> Result<(), String> {
            if !lote.operaciones.is_empty() {
                self.plataforma.aplicar(lote).map_err(|e| e.to_string())?;
            }
            Ok(())
        }

        fn esperar(&self, bucle: &Bucle, limite: f64) -> Result<Suceso, String> {
            bucle
                .esperar_hasta(
                    &self.plataforma,
                    self.escena.requiere_refresco(),
                    Some(Instante(limite)),
                )
                .map_err(|e| e.to_string())
        }
    }

    /// Derechos del núcleo, como los demás overlays: sin política vigente que
    /// lo permita no se ven datos. Solo se confía en un `vantare-core.exe`
    /// indicado, vecino o instalado.
    struct Derechos {
        tuberia: String,
        nucleos: Vec<PathBuf>,
        actual: usize,
        feed: Option<Feed>,
        desde: Instant,
        permitido: bool,
    }

    impl Derechos {
        fn nuevos(tuberia: &str, indicado: Option<PathBuf>) -> Self {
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
                permitido: false,
            }
        }

        /// Devuelve si cambió el permiso. Sin respuesta válida en 3 s prueba el
        /// siguiente núcleo conocido.
        fn revisar(&mut self) -> bool {
            if self.feed.is_some()
                && !self.permitido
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
            let permitido = self.feed.as_ref().is_some_and(|f| {
                let politica = f.policy();
                vantare_ipc::control::wall_ms().is_ok_and(|ahora| {
                    politica.current_at(ahora)
                        && politica.state.permits_access()
                        && politica.catalog.allows_widget("relative")
                })
            });
            std::mem::replace(&mut self.permitido, permitido) != permitido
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
}
