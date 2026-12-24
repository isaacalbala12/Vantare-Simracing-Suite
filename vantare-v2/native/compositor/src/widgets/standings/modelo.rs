//! Modelo Vantare (contrato `clasificacion/1`): los textos que hoy produce
//! `native/ui/src/standings/vantare.rs` a partir del tablero del dominio.
use std::collections::{HashMap, HashSet};

use serde_json::{Value, json};
use vantare_domain::format::{PLACEHOLDER, lap_time, waiting_text};
use vantare_domain::standings::{Banner, Board, Mark, Pit, Row, driver_name};
use vantare_domain::widget_settings::columns::{ColumnSetting, MAX_CHARS_LIMIT};
use vantare_domain::widget_settings::look::{Accent, Tone};
use vantare_domain::widget_settings::standings::{Settings, vantare_template};
use vantare_domain::{SourceState, TyreCompound};

use super::diseno;

/// Cuánto se mantiene un destello; la transición de color sube y baja en otro tanto.
const DESTELLO_S: f64 = 0.7;
/// Franjas de clase que caben en el alto del widget (`fixed_height`).
pub const FRANJAS: usize = 3;

/// Qué coches se enseñan.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Modo {
    /// La clase del jugador (o la del líder sin jugador).
    SuClase,
    /// Todas, en orden de la general.
    Todas,
    /// Todas agrupadas, con su franja.
    Multiclase,
}

/// Columna colocable; la posición va siempre primera y el coche acompaña al piloto.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Columna {
    Ganadas,
    Dorsal,
    Piloto,
    Compuesto,
    Boxes,
    Vueltas,
    Sectores,
    Ultima,
    Mejor,
    Intervalo,
    Gap,
}

impl Columna {
    fn de(metrica: &str) -> Option<Self> {
        Some(match metrica {
            "positionsGained" => Self::Ganadas,
            "driverNumber" | "carNumber" => Self::Dorsal,
            "driverName" => Self::Piloto,
            "tireCompound" => Self::Compuesto,
            "pit" => Self::Boxes,
            "currentLap" => Self::Vueltas,
            "sectors" => Self::Sectores,
            "lastLap" => Self::Ultima,
            "bestLap" => Self::Mejor,
            "interval" => Self::Intervalo,
            "gap" => Self::Gap,
            _ => return None,
        })
    }
}

/// `widthPreset` de la columna del piloto.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum AnchoPiloto {
    Minimo,
    Corto,
    Normal,
    Largo,
}

/// Ajustes de una sesión ya resueltos (`Options` del pintor actual).
#[derive(Clone, Debug, PartialEq)]
pub struct Ajustes {
    pub tono: Tone,
    pub acento: Accent,
    pub modo: Modo,
    /// De izquierda a derecha.
    pub columnas: Vec<Columna>,
    pub coche: bool,
    pub piloto: AnchoPiloto,
    pub filas: usize,
    pub marca: bool,
    nombre_modo: String,
    nombre_max: usize,
}

impl Ajustes {
    pub fn de(ajustes: &Settings) -> Self {
        let columnas = ajustes
            .columns
            .clone()
            .unwrap_or_else(|| vantare_template("standard"));
        let piloto = columnas.iter().find(|c| c.metric_id == "driverName");
        Self {
            tono: ajustes.style,
            acento: ajustes.accent,
            modo: if ajustes.classification_mode == "multiclass" {
                Modo::Multiclase
            } else if ajustes.class_scope == "all-classes" {
                Modo::Todas
            } else {
                Modo::SuClase
            },
            columnas: orden(&columnas),
            coche: columnas
                .iter()
                .any(|c| c.enabled && c.metric_id == "vehicle"),
            piloto: match piloto.map(|c| c.width_preset.as_str()) {
                Some("xs") => AnchoPiloto::Minimo,
                Some("sm") => AnchoPiloto::Corto,
                Some("lg") => AnchoPiloto::Largo,
                _ => AnchoPiloto::Normal,
            },
            filas: ajustes.row_count.max(1),
            marca: ajustes.brand_visible == Some(true),
            nombre_modo: piloto.map_or_else(String::new, |c| c.format.mode.clone()),
            nombre_max: piloto
                .and_then(|c| c.format.max_chars)
                .unwrap_or(16)
                .min(MAX_CHARS_LIMIT),
        }
    }

    pub fn tiene(&self, columna: Columna) -> bool {
        self.columnas.contains(&columna)
    }

    /// Sectores en cifras: con la mejor vuelta y sin la última.
    pub fn sectores_en_cifras(&self) -> bool {
        self.tiene(Columna::Sectores) && self.tiene(Columna::Mejor) && !self.tiene(Columna::Ultima)
    }

    pub fn con_rotulos(&self) -> bool {
        self.tiene(Columna::Ultima) || self.tiene(Columna::Vueltas) || self.tiene(Columna::Sectores)
    }
}

/// Las activas sin repetir. El piloto siempre se ve: si falta, tras el dorsal o
/// al principio.
fn orden(columnas: &[ColumnSetting]) -> Vec<Columna> {
    let mut orden: Vec<Columna> = Vec::new();
    for c in columnas {
        if let Some(columna) = Columna::de(&c.metric_id)
            && (c.enabled || columna == Columna::Piloto)
            && !orden.contains(&columna)
        {
            orden.push(columna);
        }
    }
    if !orden.contains(&Columna::Piloto) {
        let i = orden
            .iter()
            .position(|c| *c == Columna::Dorsal)
            .map_or(0, |i| i + 1);
        orden.insert(i, Columna::Piloto);
    }
    orden
}

/// La clase del jugador o, sin jugador, la primera (la del líder).
fn su_grupo(b: &Board) -> Option<usize> {
    b.groups
        .iter()
        .position(|g| g.rows.iter().any(|r| r.is_player))
        .or_else(|| (!b.groups.is_empty()).then_some(0))
}

/// Filas visibles `(grupo, fila)`, como mucho `limite`. Si el jugador queda
/// fuera, las tres últimas son su entorno.
fn elegidas(b: &Board, modo: Modo, limite: usize) -> Vec<(usize, usize)> {
    let mut todas: Vec<(usize, usize)> = match modo {
        Modo::SuClase => su_grupo(b).map_or_else(Vec::new, |g| {
            (0..b.groups[g].rows.len()).map(|r| (g, r)).collect()
        }),
        Modo::Todas | Modo::Multiclase => b
            .groups
            .iter()
            .enumerate()
            .flat_map(|(g, grupo)| (0..grupo.rows.len()).map(move |r| (g, r)))
            .collect(),
    };
    if modo == Modo::Todas {
        todas.sort_by_key(|&(g, r)| {
            let puesto = b.groups[g].rows[r].position.parse::<u32>();
            puesto.unwrap_or(u32::MAX)
        });
    }
    let jugador = todas
        .iter()
        .position(|&(g, r)| b.groups[g].rows[r].is_player);
    match jugador {
        Some(i) if i >= limite && limite > 3 => {
            let desde = (i - 1).min(todas.len().saturating_sub(3));
            let mut filas = todas[..limite - 3].to_vec();
            filas.extend_from_slice(&todas[desde..(desde + 3).min(todas.len())]);
            filas
        }
        _ => {
            todas.truncate(limite);
            todas
        }
    }
}

/// Las filas que caben: con más clases de las reservadas, cada franja de más
/// quita sitio a las filas.
fn filas_que_caben(b: &Board, a: &Ajustes) -> Vec<(usize, usize)> {
    let mut limite = a.filas;
    loop {
        let filas = elegidas(b, a.modo, limite);
        if a.modo != Modo::Multiclase || limite <= 1 {
            return filas;
        }
        let grupos: HashSet<usize> = filas.iter().map(|f| f.0).collect();
        let ocupa = filas.len() as f32 * diseno::FILA + grupos.len() as f32 * diseno::FRANJA;
        if ocupa <= a.filas as f32 * diseno::FILA + FRANJAS as f32 * diseno::FRANJA {
            return filas;
        }
        limite -= 1;
    }
}

/// Clase de color del kit Vantare (`styles/vantare.json`).
fn clase_de(nombre: &str) -> &'static str {
    let nombre = nombre.to_lowercase();
    ["hyper", "lmp", "gt"]
        .into_iter()
        .find(|c| nombre.contains(c))
        .unwrap_or("otra")
}

/// Modelo de una foto. Sin fuente, filas fantasma y «Esperando al simulador».
pub fn modelo(b: &Board, a: &Ajustes, es: bool) -> Value {
    let esperando = matches!(b.source_state, SourceState::Waiting | SourceState::Lost);
    let mut m = json!({
        "en_garaje": false,
        "esperando": esperando,
        "pausa": false,
        "pausa_texto": "",
        "aviso_visible": false,
        "aviso": "ninguno",
        "aviso_texto": "",
        "aviso_derecha": "",
        "titulo": if es { "CLASIFICACIÓN" } else { "STANDINGS" },
        "titulo_vuelta": "",
        "contexto": "",
        "espera_titulo": "",
        "espera_texto": "",
        "rotulo_piloto": "",
        "rotulo_boxes": "",
        "rotulo_gap": "",
        "filas": [],
        "pie_visible": false,
        "pie": "ninguno",
        "pie_texto": "",
        "pie_tiempo": "",
        "pie_piloto": "",
        "pie_derecha": "",
    });
    if esperando {
        m["espera_titulo"] = json!(waiting_text(idioma(es), true));
        m["espera_texto"] = json!(if es {
            "Abre el simulador y entra en una sesión"
        } else {
            "Open the simulator and join a session"
        });
        return m;
    }
    poner_aviso(&mut m, b, es);
    poner_cabecera(&mut m, b, a, es);
    let (boxes, gap) = match (b.gap_to_best_lap, es) {
        (true, true) => ("ESTADO", "AL MEJOR"),
        (true, false) => ("STATE", "TO BEST"),
        (false, true) => ("PAR.", "GAP"),
        (false, false) => ("STOPS", "GAP"),
    };
    m["rotulo_piloto"] = json!(match (es, a.coche) {
        (true, true) => "PILOTO · COCHE",
        (false, true) => "DRIVER · CAR",
        (true, false) => "PILOTO",
        (false, false) => "DRIVER",
    });
    m["rotulo_boxes"] = json!(boxes);
    m["rotulo_gap"] = json!(gap);
    m["filas"] = tabla(b, a, es);
    poner_pie(&mut m, b, a, es);
    m
}

/// Otro aviso en lugar de «Esperando al simulador» (sin acceso…). Va entero en
/// la segunda línea, que es la que admite frases.
pub fn avisar(m: &mut Value, texto: &str) {
    let ya = m["espera_titulo"].as_str().unwrap_or_default();
    if texto.to_uppercase() != ya {
        m["espera_titulo"] = json!("");
        m["espera_texto"] = json!(texto);
    }
}

fn idioma(es: bool) -> vantare_domain::format::Language {
    if es {
        vantare_domain::format::Language::Es
    } else {
        vantare_domain::format::Language::En
    }
}

fn poner_aviso(m: &mut Value, b: &Board, es: bool) {
    let (aviso, texto) = match &b.banner {
        None => return,
        Some(Banner::FullCourseYellow) => ("fcy", "FCY".to_owned()),
        Some(Banner::LocalYellow(sector)) if es => {
            ("amarilla", format!("AMARILLA · SECTOR {sector}"))
        }
        Some(Banner::LocalYellow(sector)) => ("amarilla", format!("YELLOW · SECTOR {sector}")),
        Some(Banner::FinalLap) => {
            m["aviso_derecha"] = json!(b.lap);
            (
                "final",
                if es { "ÚLTIMA VUELTA" } else { "FINAL LAP" }.to_owned(),
            )
        }
    };
    m["aviso_visible"] = json!(true);
    m["aviso"] = json!(aviso);
    m["aviso_texto"] = json!(texto);
}

/// `5:42` pasa a `05:42`.
fn reloj(valor: &str) -> String {
    if valor.matches(':').count() == 1 && valor.split(':').next().is_some_and(|s| s.len() == 1) {
        format!("0{valor}")
    } else {
        valor.to_owned()
    }
}

fn poner_cabecera(m: &mut Value, b: &Board, a: &Ajustes, es: bool) {
    let restante = if es { "restante" } else { "left" };
    let sabe_reloj = b.remaining != PLACEHOLDER;
    let ancho = diseno::ancho(a);
    let (titulo, vuelta) = if b.lap.is_empty() {
        let mut titulo = b.session.clone();
        if sabe_reloj {
            titulo = format!("{titulo} · {} {restante}", reloj(&b.remaining));
        }
        (titulo, String::new())
    } else if diseno::estrecho(ancho) {
        let v = if es { "V" } else { "L" };
        (format!("{} · {v} {}", b.session, b.lap), String::new())
    } else {
        let v = if es { "Vuelta" } else { "Lap" };
        (format!("{} · {v} ", b.session), b.lap.clone())
    };
    let titulo = titulo.to_uppercase();

    let abreviada = |g: &vantare_domain::standings::Group| g.short.clone();
    let clases: Vec<String> = match a.modo {
        Modo::SuClase => su_grupo(b)
            .map(|g| abreviada(&b.groups[g]))
            .into_iter()
            .collect(),
        Modo::Todas | Modo::Multiclase if b.gap_to_best_lap && b.groups.len() == 1 => {
            vec![b.groups[0].class.to_string()]
        }
        Modo::Todas | Modo::Multiclase => b.groups.iter().map(abreviada).collect(),
    };
    let clases: Vec<String> = clases.into_iter().filter(|c| !c.is_empty()).collect();
    let mut partes = Vec::new();
    if diseno::holgado(ancho) && !b.gap_to_best_lap && sabe_reloj {
        partes.push(format!("{} {restante}", b.remaining));
    }
    let mut distintas: Vec<String> = Vec::new();
    for c in &clases {
        if !distintas.contains(c) {
            distintas.push(c.clone());
        }
    }
    let con = |mas: &[String]| [partes.as_slice(), mas].concat().join(" · ").to_uppercase();
    let lista = con(&distintas);
    // Dos clases con la misma abreviatura no se distinguen: se cuentan. También
    // si no caben todas.
    let mide = |t: &str| diseno::ancho_de_cabecera(t);
    let sitio = diseno::sitio_de_contexto(a) - mide(&titulo) - mide(&vuelta);
    let contexto = if clases.len() > 1 && (distintas.len() < clases.len() || mide(&lista) > sitio) {
        con(&[format!(
            "{} {}",
            clases.len(),
            if es { "clases" } else { "classes" }
        )])
    } else {
        lista
    };
    m["titulo"] = json!(recortar(titulo));
    m["titulo_vuelta"] = json!(vuelta);
    m["contexto"] = json!(recortar(contexto));
}

fn tabla(b: &Board, a: &Ajustes, es: bool) -> Value {
    let suyo = su_grupo(b);
    let mut filas = Vec::new();
    let mut grupo = None;
    let mut vistos = HashSet::new();
    let mut franjas: HashMap<&str, usize> = HashMap::new();
    for (g, r) in filas_que_caben(b, a) {
        if a.modo == Modo::Multiclase && grupo != Some(g) {
            grupo = Some(g);
            let vez = franjas.entry(&*b.groups[g].class).or_default();
            filas.push(franja(b, g, *vez, es));
            *vez += 1;
        }
        let fila = &b.groups[g].rows[r];
        // El motor rechaza dos filas con la misma clave.
        if vistos.insert(fila.id) {
            let de_otra = a.modo == Modo::Todas && suyo != Some(g);
            filas.push(fila_de(
                b,
                fila,
                a,
                de_otra.then_some(&*b.groups[g].short),
                es,
            ));
        }
    }
    Value::Array(filas)
}

/// Todos los campos de una fila, vacíos. Copiarla cuesta la mitad que hacerla.
fn en_blanco(id: &str) -> Value {
    let mut fila = VACIA.with(Value::clone);
    fila["id"] = json!(id);
    fila
}

thread_local!(static VACIA: Value = json!({
        "id": "", "separador": false, "sin_vuelta": false, "resalte": "ninguno",
        "clase": "ninguna", "posicion": "",
        "ganadas": "", "ganadas_tipo": "igual",
        "dorsal": "", "piloto": "", "detalle": "", "en_boxes": false, "box": "",
        "compuesto": "ninguno", "compuesto_letra": "", "compuesto_falta": "",
        "paradas": "", "paradas_tipo": "ninguna", "paradas_falta": "",
        "vueltas": "",
        "s1": "", "s2": "", "s3": "",
        "m1": "ninguna", "m2": "ninguna", "m3": "ninguna", "sectores_falta": "",
        "ultima": "", "mejor": "", "mejor_tipo": "normal",
        "intervalo": "", "intervalo_tono": "normal", "gap": "", "gap_tono": "normal",
        "sep_clase": "ninguna", "sep_nombre": "", "sep_detalle": "",
}));

fn franja(b: &Board, g: usize, vez: usize, es: bool) -> Value {
    let g = &b.groups[g];
    let mut f = en_blanco(&format!("clase-{}-{vez}", g.class));
    f["separador"] = json!(true);
    f["sep_clase"] = json!(clase_de(&g.class));
    f["sep_nombre"] = json!(if g.class.is_empty() {
        PLACEHOLDER.to_owned()
    } else {
        recortar(g.class.to_uppercase())
    });
    f["sep_detalle"] = json!(format!(
        "{} {} · {} {}",
        g.cars,
        match (es, g.cars) {
            (true, 1) => "coche",
            (true, _) => "coches",
            (false, 1) => "car",
            (false, _) => "cars",
        },
        if es { "mejor" } else { "best" },
        g.best_lap
    ));
    f
}

/// Cero a quien no se sabe si es el líder (le falta el puesto en su clase) no es
/// una diferencia medida.
fn sin_cero(diferencia: &str) -> String {
    if diferencia == "+0.000" {
        PLACEHOLDER.to_owned()
    } else {
        diferencia.to_owned()
    }
}

fn gap_de(b: &Board, fila: &Row, a: &Ajustes) -> String {
    if !b.gap_to_best_lap {
        return sin_cero(&fila.gap);
    }
    match fila.classification_gap_s {
        None => PLACEHOLDER.to_owned(),
        Some(s) if s.abs() < 1e-6 && !a.tiene(Columna::Mejor) => fila.best_lap.clone(),
        Some(s) if s <= 1e-6 => if b.qualifying { "Pole" } else { "" }.to_owned(),
        Some(s) => format!("+{s:.3}"),
    }
}

/// `lider_de`: el nombre de su clase, en la general, para «1º GT3».
fn fila_de(b: &Board, fila: &Row, a: &Ajustes, lider_de: Option<&str>, es: bool) -> Value {
    let mut f = en_blanco(&fila.id.0.to_string());
    let yo = fila.is_player && b.player_present;
    f["sin_vuelta"] = json!(b.gap_to_best_lap && fila.best_lap_s.is_none());
    f["resalte"] = json!(if yo { "jugador" } else { "ninguno" });
    f["clase"] = json!(clase_de(&fila.class));
    f["posicion"] = json!(fila.position);
    let nombre = if fila.driver.is_empty() {
        PLACEHOLDER.to_owned()
    } else {
        driver_name(&fila.driver, &a.nombre_modo, a.nombre_max)
    };
    f["piloto"] = json!(recortar(nombre));
    f["detalle"] = json!(recortar(detalle_de(fila, a)));
    let en_boxes = fila.pit == Pit::InPits;
    if en_boxes && !a.tiene(Columna::Boxes) {
        f["en_boxes"] = json!(true);
        f["box"] = json!("BOX");
    }
    let congelado = b.banner == Some(Banner::FullCourseYellow) || (yo && b.player_in_pits);
    let tono = match (congelado, yo) {
        (true, _) => "congelado",
        (false, true) => "propio",
        (false, false) => "normal",
    };
    for columna in &a.columnas {
        match columna {
            Columna::Piloto => {}
            Columna::Dorsal => {
                f["dorsal"] = json!(if fila.number.is_empty() {
                    PLACEHOLDER.to_owned()
                } else {
                    recortar(format!("#{}", fila.number))
                });
            }
            Columna::Ganadas => {
                let (texto, tipo) = match fila.gained {
                    Some(n) if n > 0 => (format!("▲{n}"), "sube"),
                    Some(n) if n < 0 => (format!("▼{}", n.unsigned_abs()), "baja"),
                    Some(_) => ("–".to_owned(), "igual"),
                    None => (PLACEHOLDER.to_owned(), "igual"),
                };
                f["ganadas"] = json!(texto);
                f["ganadas_tipo"] = json!(tipo);
            }
            Columna::Compuesto => poner_compuesto(&mut f, fila.compound, es),
            Columna::Boxes => {
                if en_boxes {
                    f["paradas"] = json!("BOX");
                    f["paradas_tipo"] = json!("boxes");
                } else if !b.gap_to_best_lap {
                    match fila.pit {
                        Pit::Stops(n) => {
                            f["paradas"] = json!(format!("{n} P"));
                            f["paradas_tipo"] = json!("paradas");
                        }
                        _ => f["paradas_falta"] = json!(PLACEHOLDER),
                    }
                }
            }
            Columna::Vueltas => f["vueltas"] = json!(fila.laps),
            Columna::Sectores => poner_sectores(&mut f, fila, a.sectores_en_cifras()),
            Columna::Ultima => f["ultima"] = json!(fila.last_lap),
            Columna::Mejor => {
                f["mejor"] = json!(fila.best_lap);
                f["mejor_tipo"] = json!(match fila.best_mark {
                    Mark::Fastest => "mejor",
                    Mark::Personal => "personal",
                    _ if yo => "personal",
                    _ => "normal",
                });
            }
            Columna::Intervalo => {
                f["intervalo"] = json!(sin_cero(&fila.interval));
                f["intervalo_tono"] = json!(tono);
            }
            Columna::Gap => {
                let gap = gap_de(b, fila, a);
                f["gap_tono"] = json!(if gap == "Pole" { "pole" } else { tono });
                f["gap"] = json!(match lider_de {
                    Some(clase) if fila.is_leader && !b.gap_to_best_lap => {
                        recortar(format!(
                            "1º {}",
                            if clase == "LMGT3" { "GT3" } else { clase }
                        ))
                    }
                    _ => gap,
                });
            }
        }
    }
    f
}

/// El motor rechaza textos de más de 256 letras; ninguno cabría entero.
fn recortar(texto: String) -> String {
    if texto.chars().count() > 128 {
        texto.chars().take(128).collect()
    } else {
        texto
    }
}

/// El coche junto al piloto: entero con el piloto ancho; si no, la marca. Sin
/// columna de dorsal, con él.
fn detalle_de(fila: &Row, a: &Ajustes) -> String {
    if !a.coche {
        return String::new();
    }
    let coche = if a.piloto == AnchoPiloto::Largo {
        fila.vehicle.as_str()
    } else {
        fila.vehicle.split_whitespace().next().unwrap_or_default()
    };
    let mut detalle = if coche.is_empty() {
        String::new()
    } else {
        format!(" · {coche}")
    };
    if !a.tiene(Columna::Dorsal) && !fila.number.is_empty() {
        detalle.push_str(" #");
        detalle.push_str(&fila.number);
    }
    detalle
}

fn poner_compuesto(f: &mut Value, compuesto: Option<TyreCompound>, es: bool) {
    let (tipo, letra) = match (compuesto, es) {
        (None, _) => {
            f["compuesto_falta"] = json!(PLACEHOLDER);
            return;
        }
        (Some(TyreCompound::Soft), true) => ("blando", "B"),
        (Some(TyreCompound::Soft), false) => ("blando", "S"),
        (Some(TyreCompound::Medium), _) => ("medio", "M"),
        (Some(TyreCompound::Hard), true) => ("duro", "D"),
        (Some(TyreCompound::Hard), false) => ("duro", "H"),
        (Some(TyreCompound::Wet), true) => ("lluvia", "LL"),
        (Some(TyreCompound::Wet), false) => ("lluvia", "W"),
    };
    f["compuesto"] = json!(tipo);
    f["compuesto_letra"] = json!(letra);
}

fn poner_sectores(f: &mut Value, fila: &Row, en_cifras: bool) {
    if !en_cifras && fila.sectors.is_empty() {
        f["sectores_falta"] = json!(PLACEHOLDER);
        return;
    }
    for i in 0..3 {
        let marca = fila.sectors.get(i);
        let (texto, color) = (["s1", "s2", "s3"][i], ["m1", "m2", "m3"][i]);
        if en_cifras {
            let tiempo = fila.best_sector_times_s.get(i).copied().flatten();
            f[texto] = json!(tiempo.map_or_else(
                || PLACEHOLDER.to_owned(),
                |s| if s < 60.0 {
                    format!("{s:.3}")
                } else {
                    lap_time(Some(s))
                }
            ));
        }
        f[color] = json!(match marca {
            None => "ninguna",
            Some(Mark::Fastest) => "mejor",
            Some(Mark::Personal) => "personal",
            Some(Mark::Slower) => "lenta",
            Some(Mark::Pending) => "pendiente",
        });
    }
}

fn poner_pie(m: &mut Value, b: &Board, a: &Ajustes, es: bool) {
    let jugador = || {
        let filas = b.groups.iter().flat_map(|g| &g.rows);
        filas.into_iter().find(|r| r.is_player)
    };
    let pie = if b.banner == Some(Banner::FullCourseYellow) {
        m["pie_texto"] = json!(if es { "Gaps congelados" } else { "Gaps frozen" });
        "congelado"
    } else if b.player_in_pits {
        // Dentro de boxes el dominio dice «en boxes», no cuántas paradas lleva.
        m["pie_texto"] = json!(match (jugador().map(|r| r.pit), es) {
            (Some(Pit::Stops(n)), true) => format!("Parada {}", u64::from(n) + 1),
            (Some(Pit::Stops(n)), false) => format!("Stop {}", u64::from(n) + 1),
            (_, true) => "En boxes".to_owned(),
            (_, false) => "In the pits".to_owned(),
        });
        "boxes"
    } else if !b.player_present {
        m["pie_texto"] = json!(if es {
            "No estás en esta sesión · modo espectador"
        } else {
            "You are not in this session · spectator mode"
        });
        m["pie_derecha"] = json!(if es {
            "Siguiendo al líder"
        } else {
            "Following the leader"
        });
        "espectador"
    } else if b.gap_to_best_lap || a.tiene(Columna::Ultima) || a.tiene(Columna::Mejor) {
        poner_pie_de_sesion(m, b, a, jugador().map(|r| &**r), es);
        "sesion"
    } else {
        return;
    };
    m["pie"] = json!(pie);
    m["pie_visible"] = json!(true);
}

fn poner_pie_de_sesion(m: &mut Value, b: &Board, a: &Ajustes, yo: Option<&Row>, es: bool) {
    let estrecho = diseno::estrecho(diseno::ancho(a));
    if let Some((tiempo, piloto)) = &b.fastest {
        m["pie_texto"] = json!(match (b.qualifying, estrecho, es) {
            (true, ..) => "Pole ",
            (false, true, true) => "VR ",
            (false, true, false) => "FL ",
            (false, false, true) => "Vuelta rápida ",
            (false, false, false) => "Fastest lap ",
        });
        m["pie_tiempo"] = json!(tiempo);
        m["pie_piloto"] = json!(recortar(format!(" · {piloto}")));
    } else {
        m["pie_texto"] = json!(if es {
            "Vuelta rápida —"
        } else {
            "Fastest lap —"
        });
    }
    m["pie_derecha"] = json!(if b.gap_to_best_lap {
        let suya = yo.and_then(|r| r.classification_gap_s);
        format!(
            "{} {}",
            if es { "Tuya" } else { "Yours" },
            suya.map_or_else(|| PLACEHOLDER.to_owned(), |s| format!("+{s:.3}"))
        )
    } else {
        let pista = match (estrecho, es) {
            (true, _) => "",
            (false, true) => "Pista ",
            (false, false) => "Track ",
        };
        format!("{pista}{} · {}", b.track_temperature, b.surface)
    });
}

/// Lo que se sabía de una fila visible en la foto anterior.
#[derive(Clone, Copy, PartialEq)]
struct Antes {
    puesto: u32,
    boxes: bool,
    lider: bool,
    mejor: bool,
}

/// Los destellos (`motion.rs`): entrar en boxes, ponerse primero de su clase,
/// ganar o perder puesto y hacer la mejor vuelta. El movimiento es del motor.
#[derive(Default)]
pub struct Memoria {
    antes: HashMap<u32, Antes>,
    sesion: (u64, u64),
    destellos: HashMap<u32, (&'static str, f64)>,
}

impl Memoria {
    pub fn activa(&self) -> bool {
        !self.destellos.is_empty()
    }

    /// Anota las filas de esta foto y pone los destellos en el modelo.
    pub fn destellar(
        &mut self,
        m: &mut Value,
        tablero: &Board,
        sesion: (u64, u64),
        t: f64,
        quieta: bool,
    ) {
        if self.sesion != sesion {
            // Otra carrera: nada de antes cuenta.
            *self = Self {
                sesion,
                ..Self::default()
            };
        }
        self.destellos.retain(|_, (_, fin)| !quieta && t < *fin);
        let mut ahora = HashMap::new();
        for f in m["filas"].as_array_mut().into_iter().flatten() {
            let Some(id) = f["id"].as_str().and_then(|id| id.parse::<u32>().ok()) else {
                continue;
            };
            let Some(fila) = tablero.row(vantare_domain::CarId(id)) else {
                continue;
            };
            let es_ahora = Antes {
                puesto: fila.position.parse().unwrap_or(u32::MAX),
                boxes: fila.pit == Pit::InPits,
                lider: fila.is_leader,
                mejor: fila.best_mark == Mark::Fastest,
            };
            if let Some(antes) = self.antes.get(&id).filter(|_| !quieta) {
                // Boxes manda: entrar cuesta puestos y es lo que hay que ver.
                let destello = if es_ahora.boxes && !antes.boxes {
                    Some("boxes")
                } else if es_ahora.lider && !antes.lider {
                    Some("lidera")
                } else if es_ahora.puesto < antes.puesto {
                    Some("gana")
                } else if es_ahora.puesto > antes.puesto {
                    Some("pierde")
                } else if es_ahora.mejor && !antes.mejor {
                    Some("mejor")
                } else {
                    None
                };
                if let Some(d) = destello {
                    self.destellos.insert(id, (d, t + DESTELLO_S));
                }
            }
            if let Some((destello, _)) = self.destellos.get(&id) {
                f["resalte"] = json!(destello);
            }
            ahora.insert(id, es_ahora);
        }
        self.antes = ahora;
    }
}
