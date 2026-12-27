//! Lo que se pide y sus archivos. Todo lo que llega de fuera tiene tope.
use std::collections::BTreeMap;
use std::ffi::OsString;
use std::io::Read;
use std::path::{Component, Path, PathBuf};
use std::sync::Arc;

use serde_json::{Value, json};
use vantare_domain::Snapshot;
use vantare_domain::widget_settings::Kind;
use vantare_ipc::layout::{Instance, Layout, MAX_BYTES};

use super::{Fallo, segundos};

const MAX_MS: u64 = 60_000;
const MAX_FOTOS: usize = 256;
/// De cada foto y de todas juntas.
const MAX_FOTO: u64 = 8 * 1024 * 1024;
const MAX_TOTAL: u64 = 64 * 1024 * 1024;
/// La instancia que se inventa para `--widget`.
const SUELTA: &str = "capture";

const CLAVES: [&str; 12] = [
    "--layout",
    "--widget",
    "--settings",
    "--instance",
    "--snapshot",
    "--sequence",
    "--output",
    "--scale",
    "--at-ms",
    "--wall-ms",
    "--motion",
    "--completo",
];

/// De dónde salen los ajustes.
enum Origen {
    Disposicion {
        ruta: PathBuf,
        instancia: Option<String>,
    },
    Widget {
        tipo: Kind,
        ajustes: PathBuf,
    },
}

enum Datos {
    Foto(PathBuf),
    Secuencia(PathBuf),
    Ninguno,
}

pub struct Pedido {
    origen: Origen,
    datos: Datos,
    pub salida: PathBuf,
    pub escala: f32,
    hasta_ms: Option<u64>,
    /// Sin `--motion true`, lo que queda cuando todo se ha posado.
    pub reducido: bool,
    /// Con `--completo false`, sin lo de pago: como en pista sin derecho.
    pub completo: bool,
}

impl Pedido {
    pub fn leer(args: &[OsString]) -> Result<Self, Fallo> {
        let mut valores = BTreeMap::new();
        for par in args.chunks(2) {
            let [clave, valor] = par else {
                return Err(Fallo::entrada("falta un valor"));
            };
            let clave = clave
                .to_str()
                .filter(|c| CLAVES.contains(c) && !valor.is_empty())
                .ok_or_else(|| Fallo::entrada("argumento desconocido o vacío"))?;
            if valores.insert(clave, valor).is_some() {
                return Err(Fallo::entrada("argumento repetido"));
            }
        }
        let texto = |clave| -> Result<Option<&str>, Fallo> {
            valores
                .get(clave)
                .map(|v| {
                    v.to_str()
                        .ok_or_else(|| Fallo::entrada("valor que no es UTF-8"))
                })
                .transpose()
        };
        let numero = |clave| -> Result<Option<u64>, Fallo> {
            texto(clave)?
                .map(|v| v.parse().map_err(Fallo::entrada))
                .transpose()
        };
        let ruta = |clave| valores.get(clave).map(PathBuf::from);

        let tipo = texto("--widget")?
            .map(|v| {
                v.parse::<Kind>()
                    .map_err(|()| Fallo::entrada("no existe ese widget"))
            })
            .transpose()?;
        let instancia = texto("--instance")?.map(str::to_owned);
        let origen = match (ruta("--layout"), tipo, ruta("--settings"), instancia) {
            (Some(ruta), None, None, instancia) => Origen::Disposicion { ruta, instancia },
            (None, Some(tipo), Some(ajustes), None) => Origen::Widget { tipo, ajustes },
            _ => return Err(Fallo::entrada("orígenes incompatibles o incompletos")),
        };
        let datos = match (ruta("--snapshot"), ruta("--sequence")) {
            (Some(_), Some(_)) => return Err(Fallo::entrada("foto o secuencia, no las dos")),
            (Some(foto), None) => Datos::Foto(foto),
            (None, Some(secuencia)) => Datos::Secuencia(secuencia),
            (None, None) => Datos::Ninguno,
        };
        let escala = match texto("--scale")?.unwrap_or("1").parse::<f32>() {
            Ok(e) if [1.0, 1.25, 1.5].contains(&e) => e,
            _ => return Err(Fallo::entrada("escala: 1/1.25/1.5")),
        };
        let hasta_ms = numero("--at-ms")?;
        // Ningún widget del motor mira todavía la hora del día: solo se comprueba.
        let hora = numero("--wall-ms")?.unwrap_or(0);
        if hasta_ms.is_some_and(|ms| ms > MAX_MS) || hora.checked_add(MAX_MS).is_none() {
            return Err(Fallo::entrada("reloj fuera de tope"));
        }
        let reducido = match texto("--motion")?.unwrap_or("false") {
            "false" => true,
            "true" => false,
            _ => return Err(Fallo::entrada("motion: true/false")),
        };
        let completo = match texto("--completo")?.unwrap_or("true") {
            "true" => true,
            "false" => false,
            _ => return Err(Fallo::entrada("completo: true/false")),
        };
        let salida = ruta("--output")
            .filter(|s| s.extension().is_some_and(|e| e == "png"))
            .ok_or_else(|| Fallo::entrada("falta --output con un .png"))?;
        Ok(Self {
            origen,
            datos,
            salida,
            escala,
            hasta_ms,
            reducido,
            completo,
        })
    }

    /// Los ajustes pasan siempre por el lector de la disposición: valen los que
    /// guardaría Studio y ninguno más.
    pub fn disposicion(&self) -> Result<Layout, Fallo> {
        let (tipo, ajustes) = match &self.origen {
            Origen::Disposicion { ruta, .. } => {
                return Layout::from_json(&leer(ruta, MAX_BYTES)?).map_err(Fallo::entrada);
            }
            Origen::Widget { tipo, ajustes } => (tipo, leer(ajustes, MAX_BYTES)?),
        };
        let mut ajustes: Value = serde_json::from_slice(&ajustes).map_err(Fallo::entrada)?;
        let campos = ajustes
            .as_object_mut()
            .ok_or_else(|| Fallo::entrada("los ajustes tienen que ser un objeto"))?;
        // Con su `kind`, como en la disposición, o sin él.
        if *campos.entry("kind").or_insert_with(|| tipo.name().into()) != tipo.name() {
            return Err(Fallo::entrada("los ajustes son de otro widget"));
        }
        let documento = json!({
            "version": 1,
            "instances": [{ "id": SUELTA, "x": 0, "y": 0, "settings": ajustes }],
        });
        Layout::from_json(documento.to_string().as_bytes()).map_err(Fallo::entrada)
    }

    pub fn instancia<'a>(&self, disposicion: &'a Layout) -> Result<&'a Instance, Fallo> {
        let elegida = match &self.origen {
            Origen::Disposicion { instancia, .. } => instancia.as_deref(),
            Origen::Widget { .. } => Some(SUELTA),
        };
        match (elegida, disposicion.instances.as_slice()) {
            (Some(id), todas) => todas.iter().find(|i| i.id == id),
            (None, [una]) => Some(una),
            (None, _) => None,
        }
        .ok_or_else(|| Fallo::entrada("elige una instancia que exista"))
    }

    /// Sin datos no se inventa nada: el Hub decide de dónde salen.
    pub fn fotos(&self) -> Result<Vec<(u64, Arc<Snapshot>)>, Fallo> {
        let entradas = match &self.datos {
            Datos::Foto(ruta) => vec![(0, ruta.clone())],
            Datos::Secuencia(ruta) => {
                let filas = String::from_utf8(leer(ruta, MAX_BYTES)?).map_err(Fallo::entrada)?;
                secuencia(&filas, ruta.parent().unwrap_or(Path::new(".")))?
            }
            Datos::Ninguno => return Err(Fallo::nuevo(3, "NO_DEMO", "falta una foto")),
        };
        let mut queda = MAX_TOTAL;
        entradas
            .into_iter()
            .map(|(ms, ruta)| {
                let bytes = leer(&ruta, MAX_FOTO.min(queda))?;
                queda -= bytes.len() as u64;
                let texto = std::str::from_utf8(&bytes).map_err(Fallo::entrada)?;
                let foto = vantare_ipc::snapshot_from_saved_json(texto).map_err(Fallo::entrada)?;
                Ok((ms, Arc::new(foto)))
            })
            .collect()
    }

    /// En qué segundo se mira: el pedido o el de la última foto.
    pub fn instante(&self, fotos: &[(u64, Arc<Snapshot>)]) -> Result<f64, Fallo> {
        let ultima = fotos.last().map_or(0, |(ms, _)| *ms);
        match self.hasta_ms.unwrap_or(ultima) {
            ms if ms >= ultima => Ok(segundos(ms)),
            _ => Err(Fallo::entrada("--at-ms es anterior a la última foto")),
        }
    }
}

/// Filas `milisegundos<TAB>archivo`, en orden. Los archivos, junto a la lista o
/// en sus subcarpetas: una lista no puede hacer leer nada de fuera.
fn secuencia(filas: &str, raiz: &Path) -> Result<Vec<(u64, PathBuf)>, Fallo> {
    let mut entradas: Vec<(u64, PathBuf)> = Vec::new();
    for fila in filas.lines() {
        let (ms, archivo) = fila
            .split_once('\t')
            .ok_or_else(|| Fallo::entrada("fila sin tabulador"))?;
        let ms: u64 = ms.parse().map_err(Fallo::entrada)?;
        let dentro = Path::new(archivo)
            .components()
            .all(|c| matches!(c, Component::Normal(_)));
        if ms > MAX_MS
            || entradas.last().is_some_and(|(antes, _)| *antes > ms)
            || entradas.len() == MAX_FOTOS
            || archivo.is_empty()
            || archivo.contains(['\t', ':'])
            || !dentro
        {
            return Err(Fallo::entrada(
                "secuencia fuera de tope, de orden o de sitio",
            ));
        }
        entradas.push((ms, raiz.join(archivo)));
    }
    if entradas.is_empty() {
        return Err(Fallo::entrada("secuencia vacía"));
    }
    Ok(entradas)
}

fn leer(ruta: &Path, tope: u64) -> Result<Vec<u8>, Fallo> {
    let archivo = std::fs::File::open(ruta).map_err(Fallo::entrada)?;
    if !archivo.metadata().map_err(Fallo::entrada)?.is_file() {
        return Err(Fallo::entrada("no es un archivo"));
    }
    let mut bytes = Vec::new();
    archivo
        .take(tope + 1)
        .read_to_end(&mut bytes)
        .map_err(Fallo::entrada)?;
    if bytes.len() as u64 > tope {
        return Err(Fallo::entrada("archivo demasiado grande"));
    }
    Ok(bytes)
}
