//! Plataforma Windows: `DirectComposition` y Direct2D/DirectWrite sobre lotes de capas.
mod bucle;
mod captura;
pub use captura::CapturaSoftware;
#[cfg(test)]
pub(crate) mod dibujo;
mod dpi;
mod efecto;
mod figuras;
#[cfg(test)]
mod fugas;
mod glifos;
mod grafica;
#[cfg(test)]
mod varios;
pub use grafica::Grafica;
mod limites;
mod medicion;
mod ordenar;
pub use ordenar::MotivoOrden;
mod pintar;
mod recorte;
mod recuperar;
#[cfg(test)]
#[allow(clippy::many_single_char_names)] // Pruebas de la revisión independiente.
mod revision;
pub use bucle::{Avisador, Bucle, Suceso};
pub use medicion::{Distribucion, Medicion};
mod texto;
mod tiempo;
mod traza;
mod validar;
mod ventana;

use crate::escena::capas::{CapaId, Curva, Dibujo, Instante, Lote, Operacion, Propiedad, Rect};
use std::{
    collections::{BTreeMap, HashMap},
    rc::Rc,
    time::Instant,
};
pub use texto::{Fuentes, Texto};

/// Si un lote que parte de cero sería aceptado. Para las pruebas sin ventana.
#[cfg(test)]
pub(crate) fn validar_suelto(texto: &Texto, lote: &Lote) -> Resultado<()> {
    validar::lote(texto, BTreeMap::new(), lote)
}
/// Lo mismo sobre capas que ya existen.
#[cfg(test)]
pub(crate) fn validar_sobre(
    texto: &Texto,
    capas: BTreeMap<CapaId, (Option<CapaId>, Rect)>,
    lote: &Lote,
) -> Resultado<()> {
    validar::lote(texto, capas, lote)
}
use windows::{
    Win32::{
        Foundation::{HMODULE, HWND, POINT, RECT},
        Graphics::{
            Direct2D::{
                Common::D2D1_COLOR_F, D2D1_LAYER_PARAMETERS1, D2D1CreateDevice, ID2D1Device,
                ID2D1DeviceContext,
            },
            Direct3D::{D3D_DRIVER_TYPE_HARDWARE, D3D_DRIVER_TYPE_WARP},
            Direct3D11::{
                D3D11_CREATE_DEVICE_BGRA_SUPPORT,
                D3D11_CREATE_DEVICE_PREVENT_INTERNAL_THREADING_OPTIMIZATIONS, D3D11_SDK_VERSION,
                D3D11CreateDevice,
            },
            DirectComposition::{
                DCOMPOSITION_BITMAP_INTERPOLATION_MODE_LINEAR, DCOMPOSITION_OPACITY_MODE_LAYER,
                DCompositionCreateDevice3, IDCompositionDesktopDevice, IDCompositionRectangleClip,
                IDCompositionRotateTransform, IDCompositionScaleTransform, IDCompositionSurface,
                IDCompositionTarget, IDCompositionVisual, IDCompositionVisual2,
                IDCompositionVisual3,
            },
            Dxgi::{
                Common::{DXGI_ALPHA_MODE_PREMULTIPLIED, DXGI_FORMAT_B8G8R8A8_UNORM},
                IDXGIDevice,
            },
        },
        System::{
            Com::{COINIT_APARTMENTTHREADED, CoInitializeEx, CoUninitialize},
            Performance::{QueryPerformanceCounter, QueryPerformanceFrequency},
        },
    },
    core::Interface,
};

#[derive(Debug)]
pub enum Error {
    Windows(windows::core::Error),
    Archivo(std::io::Error),
    Json(serde_json::Error),
    Entrada(&'static str),
    PlataformaInvalida,
    DispositivoPerdido,
    CurvaInvalida,
    RectInvalido,
    PropiedadInvalida,
    TextoInvalido,
    CapaDuplicada(CapaId),
    Capa(CapaId),
    FuenteNoDisponible {
        familia: String,
        peso: u16,
    },
    OrdenInvalido {
        padre: Option<CapaId>,
        motivo: MotivoOrden,
    },
}
impl std::fmt::Display for Error {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        match self {
            Self::Windows(e) => write!(f, "Windows: {e}"),
            Self::Archivo(e) => write!(f, "Archivo: {e}"),
            Self::Json(e) => write!(f, "JSON: {e}"),
            Self::Entrada(e) => f.write_str(e),
            Self::PlataformaInvalida => {
                f.write_str("Plataforma invalidada: reconstruir tras el fallo nativo")
            }
            Self::DispositivoPerdido => {
                f.write_str("Dispositivo gráfico perdido: reconstruir la plataforma")
            }
            Self::CurvaInvalida => f.write_str("Curva o reloj QPC inválido"),
            Self::RectInvalido => f.write_str("Rectángulo no finito o fuera de límites"),
            Self::PropiedadInvalida => f.write_str("Propiedad no finita o fuera de límites"),
            Self::TextoInvalido => f.write_str("Parámetros de texto inválidos"),
            Self::CapaDuplicada(id) => write!(f, "Capa duplicada: {}", id.0),
            Self::OrdenInvalido { padre, motivo } => {
                write!(f, "Orden z inválido para {padre:?}: {motivo:?}")
            }
            Self::FuenteNoDisponible { familia, peso } => write!(
                f,
                "No existe la fuente «{familia}» con peso {peso} en los TTF configurados"
            ),
            Self::Capa(id) => write!(f, "Capa inexistente: {}", id.0),
        }
    }
}
impl std::error::Error for Error {}
impl From<windows::core::Error> for Error {
    fn from(e: windows::core::Error) -> Self {
        use windows::Win32::Foundation::D2DERR_RECREATE_TARGET;
        use windows::Win32::Graphics::Dxgi::{
            DXGI_ERROR_DEVICE_HUNG, DXGI_ERROR_DEVICE_REMOVED, DXGI_ERROR_DEVICE_RESET,
            DXGI_ERROR_DRIVER_INTERNAL_ERROR,
        };
        // `D3DDDIERR_DEVICEREMOVED` no está en el enlace de `windows`.
        let ddi = windows::core::HRESULT(0x8876_0870_u32.cast_signed());
        if [
            D2DERR_RECREATE_TARGET,
            DXGI_ERROR_DEVICE_REMOVED,
            DXGI_ERROR_DEVICE_RESET,
            DXGI_ERROR_DEVICE_HUNG,
            DXGI_ERROR_DRIVER_INTERNAL_ERROR,
            ddi,
        ]
        .contains(&e.code())
        {
            Self::DispositivoPerdido
        } else {
            Self::Windows(e)
        }
    }
}
impl From<std::io::Error> for Error {
    fn from(e: std::io::Error) -> Self {
        Self::Archivo(e)
    }
}
impl From<serde_json::Error> for Error {
    fn from(e: serde_json::Error) -> Self {
        Self::Json(e)
    }
}
pub type Resultado<T> = Result<T, Error>;

#[derive(serde::Serialize)]
pub struct TrabajoLote {
    indice: usize,
    operaciones: Vec<String>,
    duracion_ms: f64,
    repintados: u64,
    superficies_nuevas: u64,
}

/// Opciones de diagnóstico (parada de seguridad del 2026-11-10, ver
/// `evidence/isa-2022/estabilidad`): permiten aislar el controlador gráfico.
#[derive(Clone, Copy, Debug, Default, PartialEq)]
pub struct Opciones {
    /// Dispositivo D3D11 por software (WARP) en lugar de la GPU.
    pub warp: bool,
    /// Segundos adicionales de repetición. Por defecto, un segundo.
    /// Todas las animaciones terminan en su valor de reposo.
    pub repeticion_finita: Option<f64>,
    /// Las ventanas nacen escondidas; ver [`Plataforma::ensenar`].
    pub oculta: bool,
}

impl Opciones {
    fn programar(self, curva: &Curva, frecuencia: i64) -> Resultado<tiempo::Programa> {
        let programa = tiempo::programar(curva, frecuencia)?;
        tiempo::desenrollar(
            programa,
            curva,
            self.repeticion_finita
                .unwrap_or(crate::escena::capas::REPETICION_ADICIONAL),
        )
    }

    fn curva_finita(self, curva: &Curva, frecuencia: i64) -> Resultado<(tiempo::Programa, Curva)> {
        let programa = self.programar(curva, frecuencia)?;
        let (fin, final_) = programa.fin.ok_or(Error::CurvaInvalida)?;
        let efectiva = Curva {
            inicio: curva.inicio,
            tramos: programa
                .cubicos
                .iter()
                .map(|&(desde, [a, b, c, d])| crate::escena::capas::Tramo { desde, a, b, c, d })
                .collect(),
            fin,
            final_,
            repetir: None,
        };
        Ok((programa, efectiva))
    }
}

#[cfg(test)]
#[test]
fn nunca_programa_una_repeticion_infinita() {
    use crate::escena::capas::Tramo;
    let curva = Curva {
        inicio: Instante(0.0),
        tramos: vec![Tramo {
            desde: 0.0,
            a: 0.2,
            b: 0.0,
            c: 0.0,
            d: 0.0,
        }],
        repetir: Some((0.0, 0.5)),
        fin: 0.5,
        final_: 0.0,
    };
    let programa = Opciones::default().programar(&curva, 10_000_000).unwrap();
    assert!(programa.repetir.is_none());
    assert_eq!(programa.fin, Some((1.5, 0.2)));
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Modo {
    Monitor,
    PorOverlay,
}

const MARGEN_PREDETERMINADO: f32 = 0.0;

struct Capa {
    padre: Option<CapaId>,
    orden: u32,
    rect: Rect,
    dibujos: Vec<Dibujo>,
    efecto_en: Option<Instante>,
    posicion: IDCompositionVisual2,
    visual: IDCompositionVisual3,
    contenido: IDCompositionVisual2,
    escala: IDCompositionScaleTransform,
    giro: IDCompositionRotateTransform,
    valores: HashMap<Propiedad, f32>,
    curvas: HashMap<Propiedad, Curva>,
    superficie: Option<(IDCompositionSurface, (u32, u32))>,
    cinta: Option<traza::Cinta>,
    /// Las esquinas con que se recorta la capa entera.
    recorte: Option<[f32; 4]>,
    clip: Option<IDCompositionRectangleClip>,
    /// El estirado de una barra.
    estira: Option<IDCompositionScaleTransform>,
}
struct Salida {
    ventana: ventana::Ventana,
    _target: IDCompositionTarget,
    raiz: IDCompositionVisual2,
    origen: (f32, f32),
    region: RECT,
}
struct Com;
impl Drop for Com {
    fn drop(&mut self) {
        unsafe {
            CoUninitialize();
        }
    }
}

/// Las ventanas de una escena. El dispositivo y el texto son de [`Grafica`] y
/// pueden ser los mismos para varias plataformas: cada una lleva sus propias
/// capas, así que sus números no chocan. No es Send ni Sync (COM STA).
pub struct Plataforma {
    capas: BTreeMap<CapaId, Capa>,
    salidas: BTreeMap<Option<CapaId>, Salida>,
    dispositivo: IDCompositionDesktopDevice,
    d2d: ID2D1Device,
    pub texto: Rc<Texto>,
    grafica: Grafica,
    /// Versión de la gráfica a la que pertenecen `dispositivo` y `d2d`.
    version: u64,
    _plaza: grafica::Plaza,
    modo: Modo,
    region: RECT,
    margen: f32,
    trabajos_ms: Vec<f64>,
    trabajos_detalle: Vec<TrabajoLote>,
    midiendo: bool,
    invalida: bool,
    pintados: u64,
    superficies_creadas: u64,
    animaciones_programadas: u64,
    _hilo: std::marker::PhantomData<std::rc::Rc<()>>,
    #[cfg(test)]
    repintados: std::cell::Cell<usize>,
    opciones: Opciones,
    _com: Com,
    _dpi: ventana::ContextoDpi,
}

/// El reloj del compositor (QPC): no depende de la gráfica.
pub fn reloj() -> Resultado<Instante> {
    let mut contador = 0;
    let mut frecuencia = 0;
    // SAFETY: QPC es independiente del estado del dispositivo.
    unsafe {
        QueryPerformanceCounter(&raw mut contador)?;
        QueryPerformanceFrequency(&raw mut frecuencia)?;
    }
    Ok(Instante(tiempo_qpc(contador, frecuencia)?))
}

fn aplicar_si_hay_trabajo(lote: &Lote, aplicar: impl FnOnce() -> Resultado<()>) -> Resultado<()> {
    if lote.operaciones.is_empty() {
        return Ok(());
    }
    aplicar()
}

#[cfg(test)]
#[test]
fn reposo_no_envia_ningun_commit() -> Resultado<()> {
    let mut commits = 0;
    for _ in 0..120 {
        aplicar_si_hay_trabajo(&Lote::default(), || {
            commits += 1;
            Ok(())
        })?;
    }
    assert_eq!(commits, 0);
    aplicar_si_hay_trabajo(
        &Lote {
            operaciones: vec![Operacion::Quitar { id: CapaId(1) }],
        },
        || {
            commits += 1;
            Ok(())
        },
    )?;
    assert_eq!(commits, 1);
    Ok(())
}

impl Plataforma {
    pub fn nueva<'a>(modo: Modo, region: RECT, fuentes: impl Into<Fuentes<'a>>) -> Resultado<Self> {
        Self::nueva_con(modo, region, fuentes, Opciones::default())
    }

    pub fn nueva_con<'a>(
        modo: Modo,
        region: RECT,
        fuentes: impl Into<Fuentes<'a>>,
        opciones: Opciones,
    ) -> Resultado<Self> {
        let grafica = Grafica::nueva(fuentes, opciones.warp)?;
        Self::en(&grafica, modo, region, opciones)
    }

    /// Otra ventana sobre una gráfica que ya existe.
    pub fn en(grafica: &Grafica, modo: Modo, region: RECT, opciones: Opciones) -> Resultado<Self> {
        if opciones
            .repeticion_finita
            .is_some_and(|s| !s.is_finite() || !(0.0..=3600.0).contains(&s))
        {
            return Err(Error::Entrada("Repetición finita fuera de 0..3600 s"));
        }
        let dpi = ventana::ContextoDpi::nuevo()?;
        // SAFETY: COM STA se inicializa en el hilo creador; Com lo equilibra al cerrar.
        unsafe {
            CoInitializeEx(None, COINIT_APARTMENTTHREADED).ok()?;
        }
        let com = Com;
        let ((d2d, dispositivo), version) = grafica.vigente()?;
        let mut plataforma = Self {
            capas: BTreeMap::new(),
            salidas: BTreeMap::new(),
            dispositivo,
            d2d,
            texto: grafica.texto(),
            grafica: grafica.clone(),
            version,
            _plaza: grafica.ocupar(),
            modo,
            region,
            margen: MARGEN_PREDETERMINADO,
            trabajos_ms: Vec::new(),
            trabajos_detalle: Vec::new(),
            midiendo: false,
            invalida: false,
            pintados: 0,
            superficies_creadas: 0,
            animaciones_programadas: 0,
            opciones,
            _hilo: std::marker::PhantomData,
            #[cfg(test)]
            repintados: std::cell::Cell::new(0),
            _com: com,
            _dpi: dpi,
        };
        if modo == Modo::Monitor {
            plataforma.salida(None, region)?;
        }
        Ok(plataforma)
    }

    fn salida(&mut self, id: Option<CapaId>, region: RECT) -> Resultado<()> {
        let ventana = ventana::Ventana::nueva(
            region.left,
            region.top,
            region.right - region.left,
            region.bottom - region.top,
            !self.opciones.oculta,
        )?;
        // SAFETY: HWND vivo, visuales y dispositivo pertenecen al hilo creador.
        let (target, raiz) = unsafe {
            let target = self.dispositivo.CreateTargetForHwnd(ventana.hwnd, true)?;
            let raiz = self.dispositivo.CreateVisual()?;
            let escala = self.dispositivo.CreateScaleTransform()?;
            escala.SetScaleX2(ventana.dpi / 96.0)?;
            escala.SetScaleY2(ventana.dpi / 96.0)?;
            raiz.SetTransform(&escala)?;
            target.SetRoot(&raiz)?;
            (target, raiz)
        };
        self.salidas.insert(
            id,
            Salida {
                ventana,
                _target: target,
                raiz,
                origen: (0.0, 0.0),
                region,
            },
        );
        Ok(())
    }

    /// Configura el margen DIP antes de crear las capas raíz.
    pub fn margen_animacion(&mut self, margen: u16) -> Resultado<()> {
        if !self.capas.is_empty() {
            return Err(Error::Entrada("Configura el margen antes de crear capas"));
        }
        self.margen = f32::from(margen);
        Ok(())
    }
    pub fn ahora(&self) -> Resultado<Instante> {
        reloj()
    }
    /// Si las ventanas se ven. Se recuerda: las que se rehacen tras perder la
    /// gráfica nacen igual que estaban.
    pub fn ensenar(&mut self, a_la_vista: bool) -> Resultado<()> {
        self.opciones.oculta = !a_la_vista;
        for salida in self.salidas.values() {
            salida.ventana.ensenar(a_la_vista)?;
        }
        Ok(())
    }
    /// Un fallo nativo dejó la plataforma inservible: hay que crear otra.
    pub fn invalida(&self) -> bool {
        self.invalida
    }
    pub fn proximo_fotograma(&self) -> Resultado<Instante> {
        // SAFETY: dispositivo COM vivo en este mismo hilo.
        let s = unsafe { self.dispositivo.GetFrameStatistics()? };
        Ok(Instante(tiempo_qpc(
            s.nextEstimatedFrameTime,
            s.timeFrequency,
        )?))
    }
    pub fn ventanas(&self) -> Vec<HWND> {
        self.salidas.values().map(|s| s.ventana.hwnd).collect()
    }
    pub fn iniciar_medicion(&mut self) {
        self.trabajos_ms.clear();
        self.trabajos_detalle.clear();
        self.midiendo = true;
    }
    pub fn trabajos_ms(&self) -> &[f64] {
        &self.trabajos_ms
    }

    /// La validación no modifica el árbol. Un fallo nativo invalida la instancia.
    pub fn aplicar(&mut self, lote: &Lote) -> Resultado<()> {
        if self.invalida {
            return Err(Error::PlataformaInvalida);
        }
        if let Some(error) = self.texto.tomar_error_medicion() {
            return Err(error);
        }
        self.validar_lote(lote)?;
        let comienzo = Instant::now();
        let antes = self.diagnostico();
        let resultado = aplicar_si_hay_trabajo(lote, || {
            self.ejecutar_recuperable(|p| {
                // Solo mirar: una consulta, sin `Commit`.
                if lote.operaciones.iter().all(|o| *o == Operacion::Comprobar) {
                    p.comprobar_dispositivo()
                } else {
                    p.aplicar_preparado(lote)
                }
            })
        });
        if self.midiendo {
            let duracion_ms = comienzo.elapsed().as_secs_f64() * 1000.0;
            self.trabajos_ms.push(duracion_ms);
            self.trabajos_detalle.push(TrabajoLote {
                indice: self.trabajos_detalle.len(),
                operaciones: lote
                    .operaciones
                    .iter()
                    .map(|op| match op {
                        Operacion::Comprobar => "Comprobar".into(),
                        Operacion::Crear { id, .. } => format!("Crear {}", id.0),
                        Operacion::Colocar { id, .. } => format!("Colocar {}", id.0),
                        Operacion::Pintar { id, .. } => format!("Pintar {}", id.0),
                        Operacion::Recortar { id, .. } => format!("Recortar {}", id.0),
                        Operacion::Fijar { id, .. } => format!("Fijar {}", id.0),
                        Operacion::Animar { id, .. } => format!("Animar {}", id.0),
                        Operacion::Quitar { id } => format!("Quitar {}", id.0),
                        Operacion::Ordenar { padre, .. } => format!("Ordenar {padre:?}"),
                    })
                    .collect(),
                duracion_ms,
                repintados: self.pintados - antes.0,
                superficies_nuevas: self.superficies_creadas - antes.1,
            });
        }
        self.finalizar_lote(resultado)
    }
    fn finalizar_lote(&mut self, resultado: Resultado<()>) -> Resultado<()> {
        if resultado.is_err() {
            self.invalida = true;
        }
        resultado
    }
    fn aplicar_preparado(&mut self, lote: &Lote) -> Resultado<()> {
        self.comprobar_dispositivo()?;
        let ahora = self.ahora()?;
        for c in self.capas.values_mut() {
            c.curvas.retain(|p, curva| {
                let viva = ahora.0 < curva.inicio.0 + curva.fin;
                if !viva {
                    c.valores.insert(*p, curva.final_);
                }
                viva
            });
        }
        self.sincronizar_dpi()?;
        for op in &lote.operaciones {
            self.operacion(op)?;
        }
        let salidas = self.preparar_salidas()?;
        self.ajustar_salidas(salidas)?;
        self.confirmar()
    }
    fn confirmar(&self) -> Resultado<()> {
        // SAFETY: dispositivo y árbol pertenecen al hilo COM creador.
        unsafe {
            self.dispositivo.Commit()?;
        }
        vaciar_cola(&self.d2d)?;
        self.comprobar_dispositivo()
    }
    fn comprobar_dispositivo(&self) -> Resultado<()> {
        if !grafica::responde(&self.dispositivo)? {
            return Err(Error::DispositivoPerdido);
        }
        Ok(())
    }
    pub fn diagnostico(&self) -> (u64, u64, u64) {
        (
            self.pintados,
            self.superficies_creadas,
            self.animaciones_programadas,
        )
    }

    fn capa(&self, id: CapaId) -> Resultado<&Capa> {
        self.capas.get(&id).ok_or(Error::Capa(id))
    }

    fn insertar_orden(&mut self, padre: Option<CapaId>, orden: u32) -> Resultado<u32> {
        let hermanas = u32::try_from(self.capas.values().filter(|c| c.padre == padre).count())
            .map_err(|_| Error::Entrada("Demasiadas capas hermanas"))?;
        let orden = orden.min(hermanas);
        for capa in self
            .capas
            .values_mut()
            .filter(|c| c.padre == padre && c.orden >= orden)
        {
            capa.orden = capa
                .orden
                .checked_add(1)
                .ok_or(Error::Entrada("Orden de capa fuera de rango"))?;
        }
        Ok(orden)
    }
    fn ordenar_ventana(&self, id: CapaId, orden: u32) -> Resultado<()> {
        use windows::Win32::UI::WindowsAndMessaging::{
            SWP_NOACTIVATE, SWP_NOMOVE, SWP_NOSIZE, SetWindowPos,
        };
        let superior = self
            .capas
            .iter()
            .filter(|(_, c)| c.padre.is_none() && c.orden > orden)
            .min_by_key(|(_, c)| c.orden);
        if let Some((superior, _)) = superior {
            let ventana = self
                .salidas
                .get(&Some(id))
                .ok_or(Error::Entrada("Salida nueva ausente"))?;
            let encima = self
                .salidas
                .get(&Some(*superior))
                .ok_or(Error::Entrada("Salida superior ausente"))?;
            // SAFETY: ventanas vivas de las salidas del mismo hilo; sin activación ni cambio de tamaño.
            unsafe {
                SetWindowPos(
                    ventana.ventana.hwnd,
                    Some(encima.ventana.hwnd),
                    0,
                    0,
                    0,
                    0,
                    SWP_NOMOVE | SWP_NOSIZE | SWP_NOACTIVATE,
                )?;
            }
        }
        Ok(())
    }
    fn crear(&mut self, id: CapaId, padre: Option<CapaId>, orden: u32) -> Resultado<()> {
        if self.capas.contains_key(&id) {
            return Err(Error::CapaDuplicada(id));
        }
        if let Some(padre) = padre {
            self.capa(padre)?;
        }
        let orden = self.insertar_orden(padre, orden)?;
        // SAFETY: el dispositivo COM pertenece al hilo creador; referencias vivas.
        let (posicion, visual, contenido, escala, giro) = unsafe {
            let posicion = self.dispositivo.CreateVisual()?;
            let visual: IDCompositionVisual3 = self.dispositivo.CreateVisual()?.cast()?;
            let contenido = self.dispositivo.CreateVisual()?;
            visual.AddVisual(&contenido, false, None)?;
            let escala = self.dispositivo.CreateScaleTransform()?;
            escala.SetScaleX2(1.0)?;
            escala.SetScaleY2(1.0)?;
            let giro = self.dispositivo.CreateRotateTransform()?;
            visual.SetOpacityMode(DCOMPOSITION_OPACITY_MODE_LAYER)?;
            visual.cast::<IDCompositionVisual>()?.SetTransform(
                &self
                    .dispositivo
                    .CreateTransformGroup(&[Some(escala.cast()?), Some(giro.cast()?)])?,
            )?;
            posicion.AddVisual(&visual, false, None)?;
            (posicion, visual, contenido, escala, giro)
        };
        if padre.is_none() && self.modo == Modo::PorOverlay {
            self.salida(
                Some(id),
                RECT {
                    left: self.region.left,
                    top: self.region.top,
                    right: self.region.left + 1,
                    bottom: self.region.top + 1,
                },
            )?;
        }
        let contenedor: IDCompositionVisual = if let Some(padre) = padre {
            self.capa(padre)?.visual.cast()?
        } else {
            self.salidas
                .get(&if self.modo == Modo::Monitor {
                    None
                } else {
                    Some(id)
                })
                .ok_or(Error::Entrada("Salida no creada"))?
                .raiz
                .cast()?
        };
        let anterior = self
            .capas
            .values()
            .filter(|c| {
                c.padre == padre
                    && c.orden < orden
                    && (padre.is_some() || self.modo == Modo::Monitor)
            })
            .max_by_key(|c| c.orden);
        let mut referencia = anterior
            .map(|c| c.posicion.cast::<IDCompositionVisual>())
            .transpose()?;
        if referencia.is_none()
            && let Some(padre) = padre
        {
            referencia = Some(self.capa(padre)?.contenido.cast()?);
        }
        // SAFETY: contenedor, visual y referencia son del mismo dispositivo.
        unsafe {
            contenedor.AddVisual(&posicion, true, referencia.as_ref())?;
        }
        if padre.is_none() && self.modo == Modo::PorOverlay {
            self.ordenar_ventana(id, orden)?;
        }
        self.capas.insert(
            id,
            Capa {
                padre,
                orden,
                rect: Rect {
                    x: 0.0,
                    y: 0.0,
                    ancho: 1.0,
                    alto: 1.0,
                },
                dibujos: Vec::new(),
                efecto_en: None,
                posicion,
                visual,
                contenido,
                escala,
                giro,
                valores: HashMap::new(),
                curvas: HashMap::new(),
                superficie: None,
                cinta: None,
                recorte: None,
                clip: None,
                estira: None,
            },
        );
        Ok(())
    }
    fn operacion(&mut self, op: &Operacion) -> Resultado<()> {
        match op {
            Operacion::Comprobar => {}
            Operacion::Ordenar { padre, hijos } => self.ordenar(*padre, hijos)?,
            Operacion::Crear { id, padre, orden } => self.crear(*id, *padre, *orden)?,
            Operacion::Colocar { id, rect } => {
                if ![rect.x, rect.y, rect.ancho, rect.alto]
                    .iter()
                    .all(|n| n.is_finite())
                    || rect.ancho < 0.0
                    || rect.alto < 0.0
                    || rect.ancho > 16384.0
                    || rect.alto > 16384.0
                {
                    return Err(Error::Entrada("Rectángulo de capa inválido"));
                }
                let c = self.capas.get_mut(id).ok_or(Error::Capa(*id))?;
                // El tamaño DIP exacto decide si cambia la superficie; moverla
                // conserva su contenido y solo actualiza el visual de posición.
                let cambia_tamano = c.rect.ancho.to_bits() != rect.ancho.to_bits()
                    || c.rect.alto.to_bits() != rect.alto.to_bits();
                c.rect = *rect;
                // SAFETY: visuales y transforms vivos de la capa, en su hilo creador.
                unsafe {
                    c.posicion.SetOffsetX2(rect.x)?;
                    c.posicion.SetOffsetY2(rect.y)?;
                    c.escala.SetCenterX2(rect.ancho / 2.0)?;
                    c.escala.SetCenterY2(rect.alto / 2.0)?;
                    c.giro.SetCenterX2(rect.ancho / 2.0)?;
                    c.giro.SetCenterY2(rect.alto / 2.0)?;
                }
                if cambia_tamano {
                    if let Some(radios) = c.recorte {
                        self.recortar(*id, radios)?;
                    }
                    self.repintar(*id)?;
                }
            }
            Operacion::Recortar { id, radios } => self.recortar(*id, *radios)?,
            Operacion::Pintar { id, dibujos } => {
                self.capas
                    .get_mut(id)
                    .ok_or(Error::Capa(*id))?
                    .dibujos
                    .clone_from(dibujos);
                self.repintar(*id)?;
            }
            Operacion::Fijar {
                id,
                propiedad,
                valor,
            } => self.fijar(*id, *propiedad, *valor)?,
            Operacion::Animar {
                id,
                propiedad,
                curva,
            } => self.animar(*id, *propiedad, curva)?,
            Operacion::Quitar { id } => self.quitar(*id)?,
        }
        Ok(())
    }

    fn repintar(&mut self, id: CapaId) -> Resultado<()> {
        self.repintar_en(id, self.ahora()?)
    }

    fn repintar_en(&mut self, id: CapaId, instante: Instante) -> Resultado<()> {
        let mut dpi = self.dpi_capa(id)?;
        let c = self.capa(id)?;
        let vacia = c.dibujos.is_empty() || c.rect.ancho <= 0.0 || c.rect.alto <= 0.0;
        if vacia || traza::sola(&c.dibujos).is_none() {
            self.soltar_traza(id)?;
        } else if self.repintar_traza(id, dpi)? {
            return Ok(());
        }
        let c = self.capa(id)?;
        // Una imagen guarda todos sus píxeles: se reduce y gira al componer, como hoy.
        if !vacia && let [Dibujo::Imagen { rect, imagen }] = &c.dibujos[..] {
            dpi = 96.0 * imagen.densidad(*rect);
            // SAFETY: visual vivo del mismo hilo.
            unsafe {
                c.contenido
                    .SetBitmapInterpolationMode(DCOMPOSITION_BITMAP_INTERPOLATION_MODE_LINEAR)?;
            }
        }
        if c.dibujos.is_empty() || c.rect.ancho <= 0.0 || c.rect.alto <= 0.0 {
            // Capa vacía o plegada: sin superficie (contrato de capas.rs).
            // SAFETY: visual de contenido vivo del mismo dispositivo y del mismo hilo.
            unsafe { c.contenido.SetContent(None)? };
            self.capas.get_mut(&id).ok_or(Error::Capa(id))?.superficie = None;
            return Ok(());
        }
        let mut tinta = limites::tinta(c.rect, &c.dibujos)?;
        // El origen del atlas debe corresponder a un píxel físico entero.
        tinta.izquierda = (tinta.izquierda * dpi / 96.0).floor() * 96.0 / dpi;
        tinta.arriba = (tinta.arriba * dpi / 96.0).floor() * 96.0 / dpi;
        let tamano = (
            u32::try_from(entero((tinta.ancho() * dpi / 96.0).ceil())?)
                .map_err(|_| Error::RectInvalido)?,
            u32::try_from(entero((tinta.alto() * dpi / 96.0).ceil())?)
                .map_err(|_| Error::RectInvalido)?,
        );
        // Una superficie que ya alcanza se reutiliza (lo que sobra queda
        // transparente) y si no, crece: cambiar de tamaño fuga en DirectComposition.
        let actual = c.superficie.as_ref().map(|(_, t)| *t);
        let nueva = actual.is_none_or(|t| t.0 < tamano.0 || t.1 < tamano.1);
        let tamano = actual.map_or(tamano, |t| (tamano.0.max(t.0), tamano.1.max(t.1)));
        let superficie = if let Some((superficie, _)) = c.superficie.as_ref().filter(|_| !nueva) {
            superficie.clone()
        } else {
            // SAFETY: dimensiones validadas y dispositivo COM vivo.
            unsafe {
                self.dispositivo.CreateSurface(
                    tamano.0,
                    tamano.1,
                    DXGI_FORMAT_B8G8R8A8_UNORM,
                    DXGI_ALPHA_MODE_PREMULTIPLIED,
                )?
            }
        };
        let mut offset = POINT::default();
        // SAFETY: superficie viva, parámetro offset válido; EndDraw se ejecuta debajo.
        let ctx: ID2D1DeviceContext = unsafe { superficie.BeginDraw(None, &raw mut offset)? };
        let dibujo = (|| {
            let mut transform = D2D1_LAYER_PARAMETERS1::default().maskTransform;
            transform.M11 = 1.0;
            transform.M22 = 1.0;
            transform.M31 = -tinta.izquierda
                + f32::from(u16::try_from(offset.x).map_err(|_| Error::Entrada("Offset D2D X"))?)
                    * 96.0
                    / dpi;
            transform.M32 = -tinta.arriba
                + f32::from(u16::try_from(offset.y).map_err(|_| Error::Entrada("Offset D2D Y"))?)
                    * 96.0
                    / dpi;
            // SAFETY: contexto en BeginDraw y parámetros locales vivos.
            unsafe {
                ctx.SetDpi(dpi, dpi);
                ctx.SetTransform(&raw const transform);
                ctx.Clear(Some(&D2D1_COLOR_F::default()));
            }
            pintar::dibujar(&ctx, &self.texto, &c.dibujos, instante)
        })();
        // SAFETY: cierra el BeginDraw anterior aun si dibujar devolvió error.
        let fin = unsafe { superficie.EndDraw() };
        dibujo?;
        fin?;
        let barra = matches!(c.dibujos[..], [Dibujo::Barra { .. }]);
        let estira = match &c.estira {
            Some(e) => Some(e.clone()),
            None if barra => Some(recorte::escala(&self.dispositivo)?),
            None => None,
        };
        // DComp interpreta la superficie en píxeles. La raíz ya convierte DIP
        // a píxeles: compensar aquí evita escalar dos veces el contenido D2D.
        // SAFETY: interfaces de contenido del mismo dispositivo y del mismo hilo.
        unsafe {
            let escala_contenido = self.dispositivo.CreateScaleTransform()?;
            escala_contenido.SetScaleX2(96.0 / dpi)?;
            escala_contenido.SetScaleY2(96.0 / dpi)?;
            if let Some(estira) = &estira {
                c.contenido
                    .SetTransform(&self.dispositivo.CreateTransformGroup(&[
                        Some(escala_contenido.cast()?),
                        Some(estira.cast()?),
                    ])?)?;
            } else {
                c.contenido.SetTransform(&escala_contenido)?;
            }
            c.contenido.SetOffsetX2(tinta.izquierda)?;
            c.contenido.SetOffsetY2(tinta.arriba)?;
            c.contenido.SetContent(&superficie)?;
        }
        let capa = self.capas.get_mut(&id).ok_or(Error::Capa(id))?;
        capa.superficie = Some((superficie, tamano));
        capa.estira = estira;
        capa.efecto_en = capa
            .dibujos
            .iter()
            .any(|d| matches!(d, Dibujo::CapaD3d11 { .. }))
            .then_some(instante);
        self.poner_largo(id)?;
        self.pintados += 1;
        self.superficies_creadas += u64::from(nueva);
        #[cfg(test)]
        self.repintados.set(self.repintados.get().saturating_add(1));
        Ok(())
    }

    fn fijar(&mut self, id: CapaId, p: Propiedad, v: f32) -> Resultado<()> {
        if !v.is_finite() {
            return Err(Error::Entrada("Propiedad no finita"));
        }
        let c = self.capas.get_mut(&id).ok_or(Error::Capa(id))?;
        c.curvas.remove(&p);
        c.valores.insert(p, v);
        if p == Propiedad::Largo {
            return self.poner_largo(id);
        }
        // SAFETY: la capa posee sus visuales/transforms vivos en el hilo COM creador.
        unsafe {
            match p {
                Propiedad::X => c.visual.SetOffsetX2(v)?,
                Propiedad::Y => c.visual.SetOffsetY2(v)?,
                Propiedad::Opacidad => c.visual.SetOpacity2(v)?,
                Propiedad::Escala => {
                    c.escala.SetScaleX2(v)?;
                    c.escala.SetScaleY2(v)?;
                }
                Propiedad::Giro => c.giro.SetAngle2(v)?,
                Propiedad::Largo => {}
            }
        }
        Ok(())
    }

    fn animar(&mut self, id: CapaId, p: Propiedad, curva: &Curva) -> Resultado<()> {
        // SAFETY: estadísticas del dispositivo vivo, frecuencia QPC del mismo reloj.
        let frecuencia = unsafe { self.dispositivo.GetFrameStatistics()? }.timeFrequency;
        let (programa, efectiva) = self.opciones.curva_finita(curva, frecuencia)?;
        self.animaciones_programadas += 1;
        let c = self.capas.get_mut(&id).ok_or(Error::Capa(id))?;
        c.curvas.insert(p, efectiva);
        if p == Propiedad::Largo {
            return self.poner_largo(id);
        }
        let animacion = recorte::animacion(&self.dispositivo, &programa, (1.0, 0.0))?;
        // SAFETY: las interfaces son del mismo dispositivo.
        unsafe {
            match p {
                Propiedad::X => c.visual.SetOffsetX(&animacion)?,
                Propiedad::Y => c.visual.SetOffsetY(&animacion)?,
                Propiedad::Opacidad => c.visual.SetOpacity(&animacion)?,
                Propiedad::Escala => {
                    c.escala.SetScaleX(&animacion)?;
                    c.escala.SetScaleY(&animacion)?;
                }
                Propiedad::Giro => c.giro.SetAngle(&animacion)?,
                Propiedad::Largo => {}
            }
        }
        Ok(())
    }

    fn quitar(&mut self, id: CapaId) -> Resultado<()> {
        let hijos: Vec<_> = self
            .capas
            .iter()
            .filter_map(|(id_hijo, c)| (c.padre == Some(id)).then_some(*id_hijo))
            .collect();
        for hijo in hijos {
            self.quitar(hijo)?;
        }
        let c = self.capa(id)?;
        let padre = c.padre;
        let orden = c.orden;
        // SAFETY: el árbol conserva padre, visual y salida hasta terminar la desconexión.
        unsafe {
            if let Some(padre) = c.padre {
                self.capa(padre)?.visual.RemoveVisual(&c.posicion)?;
            } else if self.modo == Modo::Monitor {
                self.salidas
                    .get(&None)
                    .ok_or(Error::Entrada("Sin salida monitor"))?
                    .raiz
                    .RemoveVisual(&c.posicion)?;
            } else {
                self.salidas.remove(&Some(id));
            }
        }
        self.capas.remove(&id);
        for hermana in self
            .capas
            .values_mut()
            .filter(|c| c.padre == padre && c.orden > orden)
        {
            hermana.orden -= 1;
        }
        Ok(())
    }
}

/// Suelta lo que Direct2D guarda sin usar y envía la cola de `Direct3D`. Sin `Present` nadie la vacía y los mapas de bits
/// ya liberados (uno por glifo) se acumulan sin destruirse.
fn vaciar_cola(d2d: &ID2D1Device) -> Resultado<()> {
    use windows::Win32::Graphics::{Direct2D::ID2D1Device2, Direct3D11::ID3D11Device};
    // SAFETY: dispositivo vivo y contexto inmediato usado solo en su hilo.
    unsafe {
        let d3d: ID3D11Device = d2d.cast::<ID2D1Device2>()?.GetDxgiDevice()?.cast()?;
        d2d.ClearResources(1000);
        d3d.GetImmediateContext()?.Flush();
    }
    Ok(())
}

fn crear_dispositivos(warp: bool) -> Resultado<(ID2D1Device, IDCompositionDesktopDevice)> {
    let dxgi = crear_dxgi(warp)?;
    // SAFETY: dispositivos vivos en el mismo hilo COM.
    unsafe {
        let d2d = D2D1CreateDevice(&dxgi, None)?;
        let dispositivo = DCompositionCreateDevice3(&d2d)?;
        Ok((d2d, dispositivo))
    }
}

fn crear_dxgi(warp: bool) -> Resultado<IDXGIDevice> {
    let mut d3d = None;
    // SAFETY: el puntero de salida vive durante D3D11CreateDevice.
    unsafe {
        D3D11CreateDevice(
            None,
            if warp {
                D3D_DRIVER_TYPE_WARP
            } else {
                D3D_DRIVER_TYPE_HARDWARE
            },
            HMODULE::default(),
            // Un overlay pinta poco: sin hilos internos del controlador.
            D3D11_CREATE_DEVICE_BGRA_SUPPORT
                | D3D11_CREATE_DEVICE_PREVENT_INTERNAL_THREADING_OPTIMIZATIONS,
            None,
            D3D11_SDK_VERSION,
            Some(&raw mut d3d),
            None,
            None,
        )?;
    }
    Ok(d3d
        .ok_or(Error::Entrada("D3D11 no devolvió dispositivo"))?
        .cast()?)
}

// Conversión explícita de coordenadas después de comprobar el rango de ventanas Win32.
fn entero(valor: f32) -> Resultado<i32> {
    if !valor.is_finite() || !(-1_000_000.0..=1_000_000.0).contains(&valor) {
        return Err(Error::Entrada("Coordenada fuera de rango Win32"));
    }
    // Rango comprobado; la conversión intermedia saturada está dentro de i32.
    #[expect(
        clippy::cast_possible_truncation,
        reason = "Rango finito comprobado antes de redondear a coordenadas Win32"
    )]
    let entero = valor.round() as i64;
    i32::try_from(entero).map_err(|_| Error::RectInvalido)
}
fn tiempo_qpc(ticks: i64, frecuencia: i64) -> Resultado<f64> {
    let ticks = u64::try_from(ticks).map_err(|_| Error::Entrada("QPC negativo"))?;
    let frecuencia =
        u64::try_from(frecuencia).map_err(|_| Error::Entrada("Frecuencia QPC negativa"))?;
    if frecuencia == 0 {
        return Err(Error::Entrada("Frecuencia QPC nula"));
    }
    let nanosegundos =
        u32::try_from(u128::from(ticks % frecuencia) * 1_000_000_000 / u128::from(frecuencia))
            .map_err(|_| Error::Entrada("Resto QPC"))?;
    Ok(std::time::Duration::new(ticks / frecuencia, nanosegundos).as_secs_f64())
}
