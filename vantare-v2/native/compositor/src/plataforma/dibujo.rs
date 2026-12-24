//! Pruebas del dibujo de telemetría, delta, mapa, radar, volante, banderas y
//! daños (#3048): parecido con lo que pinta hoy GPUI, coste y datos raros.
//! Todo por software (WARP), sin ventana ni `DComp`.
#![allow(
    clippy::cast_possible_truncation,
    clippy::cast_possible_wrap,
    clippy::struct_field_names,
    clippy::cast_precision_loss,
    clippy::cast_sign_loss,
    clippy::too_many_lines,
    clippy::unreadable_literal,
    clippy::many_single_char_names,
    clippy::float_cmp
)]
use super::{
    CapturaSoftware, Resultado, Texto, crear_dxgi, figuras,
    traza::{Anillo, poner_al_dia},
    vaciar_cola, validar,
};
use crate::escena::{
    Escena,
    capas::{CapaId, Dibujo, Instante, Lote, Operacion, Propiedad, Rect},
    trazos::{Falta, Imagen, Recorrido, Traza},
};
use crate::receta::{self, Carga, Diagnostico};
use serde_json::{Map, Value, json};
use std::{
    collections::BTreeMap,
    sync::{
        Arc, Mutex, MutexGuard, PoisonError,
        atomic::{AtomicUsize, Ordering},
    },
    time::Instant,
};
use vantare_domain::{Snapshot, format::Preferences};
use windows::Win32::{
    Foundation::{POINT, RECT},
    Graphics::{
        Direct2D::{
            Common::{D2D_SIZE_U, D2D1_ALPHA_MODE_PREMULTIPLIED, D2D1_PIXEL_FORMAT},
            D2D1_BITMAP_OPTIONS_CANNOT_DRAW, D2D1_BITMAP_OPTIONS_CPU_READ,
            D2D1_BITMAP_OPTIONS_TARGET, D2D1_BITMAP_PROPERTIES1, D2D1_DEVICE_CONTEXT_OPTIONS_NONE,
            D2D1_MAP_OPTIONS_READ, D2D1CreateDevice, ID2D1Bitmap1, ID2D1Device, ID2D1DeviceContext,
        },
        Dxgi::Common::DXGI_FORMAT_B8G8R8A8_UNORM,
    },
    System::Com::{COINIT_APARTMENTTHREADED, CoInitializeEx},
};

// ------------------------------------------------------------ recetas de prueba

/// Receta, sistema, contrato y modelo de un overlay, con los tokens que hagan falta.
struct Obra {
    escala: f32,
    ancho: f32,
    alto: f32,
    colores: Map<String, Value>,
    medidas: Map<String, Value>,
    campos: Map<String, Value>,
    modelo: Map<String, Value>,
    hijos: Vec<Value>,
}
fn objeto(v: Value) -> Map<String, Value> {
    match v {
        Value::Object(o) => o,
        _ => Map::new(),
    }
}
impl Obra {
    fn nueva(ancho: f32, alto: f32, escala: f32) -> Self {
        Self {
            escala,
            ancho,
            alto,
            colores: Map::new(),
            medidas: Map::new(),
            campos: Map::new(),
            modelo: Map::new(),
            hijos: Vec::new(),
        }
    }
    fn color(&mut self, rgb: u32, a: f32) -> String {
        let alfa = (a * 255.0).round() as u32;
        let hex = format!("{rgb:06x}{alfa:02x}");
        self.colores
            .insert(format!("c{hex}"), json!(format!("#{hex}")));
        format!("$color.c{hex}")
    }
    fn medida(&mut self, v: f32) -> String {
        let n = format!("m{}", self.medidas.len());
        self.medidas.insert(n.clone(), json!(v));
        format!("$medida.{n}")
    }
    fn sitio(&mut self, x: f32, y: f32, w: f32, h: f32) -> Value {
        json!({ "posicion": "absoluta", "izquierda": self.medida(x), "arriba": self.medida(y),
            "ancho": self.medida(w), "alto": self.medida(h) })
    }
    /// GPUI ajusta a píxel físico los rectángulos y las imágenes.
    fn ajustar(&self, [x, y, w, h]: [f32; 4]) -> [f32; 4] {
        let e = self.escala;
        let r = |v: f32| ((v * e).abs() - 0.5).ceil().max(0.0) * v.signum() / e;
        [r(x), r(y), r(x + w) - r(x), r(y + h) - r(y)]
    }
    fn caja(&mut self, r: [f32; 4], radio: f32, fondo: Value) -> &mut Value {
        let [x, y, w, h] = self.ajustar(r);
        let mut estilo = self.sitio(x, y, w, h);
        estilo["radio"] = json!(self.medida(radio));
        estilo["fondo"] = fondo;
        self.hijos.push(json!({ "tipo": "caja", "estilo": estilo }));
        self.hijos.last_mut().expect("hijo")
    }
    fn lisa(&mut self, r: [f32; 4], radio: f32, rgb: u32, a: f32) -> &mut Value {
        let c = self.color(rgb, a);
        self.caja(r, radio, json!(c))
    }
    /// Nodo de dibujo que ocupa `r`, con borde y fondo opcionales.
    fn nodo(
        &mut self,
        r: [f32; 4],
        borde: Option<(f32, u32, f32)>,
        fondo: Option<(u32, f32)>,
        n: Value,
    ) -> &mut Value {
        let mut estilo = self.sitio(r[0], r[1], r[2], r[3]);
        if let Some((ancho, rgb, a)) = borde {
            estilo["borde"] = json!({ "ancho": self.medida(ancho), "color": self.color(rgb, a) });
        }
        if let Some((rgb, a)) = fondo {
            estilo["fondo"] = json!(self.color(rgb, a));
        }
        let mut n = objeto(n);
        n.insert("estilo".into(), estilo);
        self.hijos.push(Value::Object(n));
        self.hijos.last_mut().expect("hijo")
    }
    fn dato(&mut self, nombre: &str, tipo: Value, valor: Value) {
        self.campos.insert(nombre.into(), tipo);
        self.modelo.insert(nombre.into(), valor);
    }
    fn cargar(&mut self, recursos: &[(&str, &[u8])]) -> Result<Carga, Vec<Diagnostico>> {
        let estilo = json!({ "ancho": self.medida(self.ancho), "alto": self.medida(self.alto),
            "fondo": self.color(0x151213, 1.0) });
        receta::cargar_con_recursos(
            (
                "r",
                &json!({ "receta": 1, "tipo": "overlay", "nombre": "dibujo", "modelo": "dibujo/1",
                "raiz": { "tipo": "caja", "estilo": estilo, "hijos": self.hijos } })
                .to_string(),
            ),
            (
                "s",
                &json!({ "sistema": 1, "nombre": "s", "fuentes": ["Inter"], "color": self.colores,
                "medida": self.medidas })
                .to_string(),
            ),
            (
                "m",
                &json!({ "modelo": "dibujo/1", "campos": self.campos }).to_string(),
            ),
            &["Inter"],
            recursos,
        )
    }
    fn datos(&self) -> Value {
        Value::Object(self.modelo.clone())
    }
}

fn foto_de(nombre: &str, i: usize) -> Snapshot {
    fotos(nombre).remove(i)
}
fn fotos(nombre: &str) -> Vec<Snapshot> {
    let ruta = format!("{}/../ui/fixtures/{nombre}", env!("CARGO_MANIFEST_DIR"));
    let v: Value =
        serde_json::from_str(&std::fs::read_to_string(ruta).expect("escena")).expect("JSON");
    let lista = match v {
        Value::Array(a) => a,
        una => vec![una],
    };
    lista
        .iter()
        .map(|v| vantare_ipc::snapshot_from_saved_json(&v.to_string()).expect("foto"))
        .collect()
}
const TINTAS: [u32; 3] = [0xe14a54, 0x22c55e, 0x4f8ef7];

/// Traza de pedales: 440 × 64 en (12, 10), con un píxel de aire alrededor.
fn traza_pedales(o: &mut Obra, senales: usize, ventana: f64) {
    let lineas: Vec<_> = (0..senales)
        .map(|i| json!({ "color": o.color(TINTAS[i], 1.0), "grosor": o.medida(2.0), "relleno": 0.14 }))
        .collect();
    let holgura = o.medida(4.0);
    // y = 73 − 62·v: de 8 a 75 hay 67 puntos; el relleno llega a y = 74.
    let traza = json!({ "fin": "{ahora}", "ventana": ventana, "rango": [-2.0 / 0.62, 65.0 / 0.62],
        "base": -1.0 / 0.62, "holgura": holgura, "lineas": lineas });
    o.nodo(
        [8.0, 8.0, 448.0, 67.0],
        None,
        None,
        json!({ "tipo": "traza", "de": "historia", "traza": traza }),
    );
}
fn telemetria(e: f32) -> (Obra, Vec<(&'static str, &'static [u8])>) {
    use vantare_domain::input_telemetry::Trace;
    let mut t = Trace::default();
    for foto in fotos("input-telemetry-design-system.sequence.json") {
        t.push_with_window(&foto, std::time::Duration::from_secs(6));
    }
    let mut o = Obra::nueva(600.0, 84.0, e);
    for (f, a) in [(0.25, 0.05), (0.5, 0.05), (0.75, 0.05), (1.0, 0.12)] {
        o.lisa([12.0, 10.0 + f * 64.0 - 0.5, 440.0, 1.0], 0.0, 0xffffff, a);
    }
    traza_pedales(&mut o, 2, 6.0);
    let mut plana = Vec::new();
    for m in t.samples() {
        plana.extend([json!(m.at.as_secs_f64()), json!(m.brake), json!(m.throttle)]);
    }
    let ultima = t.samples().back().expect("muestras");
    o.dato("historia", json!({ "muestras": 2 }), Value::Array(plana));
    o.dato("ahora", json!("numero"), json!(ultima.at.as_secs_f64()));
    let y = 70.0 - 62.0 * ultima.throttle.expect("gas") as f32 / 100.0;
    o.lisa([448.0, y, 6.0, 6.0], 3.0, 0xffffff, 1.0)["capa"] = json!(true);
    (o, Vec::new())
}
fn delta(e: f32) -> (Obra, Vec<(&'static str, &'static [u8])>) {
    use vantare_domain::delta_trace::{LapHistory, LapPoint, project_board};
    let mut h = LapHistory::default();
    for foto in fotos("delta-trace-design-system.sequence.json") {
        let tabla = project_board(&foto, Preferences::default(), "best");
        h.push_with_board(&foto, &tabla);
    }
    let mut o = Obra::nueva(760.0, 192.0, e);
    for f in [0.25, 0.5, 0.75] {
        o.lisa(
            [12.0, 32.0 + 120.0 * f, 736.0, 1.0],
            0.0,
            0xffffff,
            if f == 0.5 { 0.35 } else { 0.05 },
        );
    }
    let plana = |puntos: &[LapPoint]| {
        let mut v = Vec::new();
        for p in puntos {
            if p.cut {
                v.extend([json!(p.progress), Value::Null]);
            }
            v.extend([json!(p.progress), json!(p.delta.clamp(-0.5, 0.5))]);
        }
        Value::Array(v)
    };
    let holgura = o.medida(4.0);
    let previa =
        json!({ "color": o.color(0xffffff, 0.22), "grosor": o.medida(1.2), "union": "suelta" });
    let actual = json!({ "color": o.color(0xff7a82, 1.0), "negativo": o.color(0x4ade80, 1.0),
        "grosor": o.medida(2.2), "relleno": 0.22, "union": "suelta" });
    for (de, puntos, linea) in [
        ("previa", &h.previous, previa),
        ("vuelta", &h.points, actual),
    ] {
        o.dato(de, json!({ "muestras": 1 }), plana(puntos));
        // y = 92 − 108·v, de 32 a 152.
        let traza = json!({ "fin": 1, "ventana": 1, "rango": [-60.0 / 108.0, 60.0 / 108.0],
            "holgura": holgura, "lineas": [linea] });
        o.nodo(
            [8.0, 32.0, 744.0, 120.0],
            None,
            None,
            json!({ "tipo": "traza", "de": de, "traza": traza }),
        );
    }
    let u = h.points.last().expect("vuelta");
    let x = 12.0 + 736.0 * u.progress;
    o.lisa([x, 32.0, 1.0, 120.0], 0.0, 0xffffff, 0.25)["capa"] = json!(true);
    let y = 88.0 - 108.0 * u.delta.clamp(-0.5, 0.5);
    o.lisa([x - 4.0, y, 8.0, 8.0], 4.0, 0xffffff, 1.0)["capa"] = json!(true);
    (o, Vec::new())
}
/// Pista del modelo y un coche por capa, colocado con `x` e `y`.
fn mapa_con(o: &mut Obra, pista: Vec<Value>, coches: &[Value]) {
    for (ancho, rgb, a) in [(13.0, 0xffffff, 0.07), (5.0, 0xa39a9c, 1.0)] {
        // La caja mide lo mismo que la vista a su escala: 320 × 220 por 188/220.
        o.nodo(
            [
                (320.0 - 320.0 * 188.0 / 220.0) / 2.0,
                32.0,
                320.0 * 188.0 / 220.0,
                188.0,
            ],
            Some((ancho, rgb, a)),
            None,
            json!({ "tipo": "linea", "de": "pista", "vista": [320, 220], "cerrada": true }),
        );
    }
    o.dato("pista", json!("puntos"), Value::Array(pista));
    for c in ["hypercar", "lmp2", "lmp3", "gt3", "otra", "propio"] {
        let rgb = match c {
            "hypercar" | "propio" => 0xe14a54,
            "lmp2" => 0x4f8ef7,
            "lmp3" => 0xf59e0b,
            "gt3" => 0x22c55e,
            _ => 0x6b7280,
        };
        let _ = o.color(rgb, 1.0);
        o.colores
            .insert(format!("clase_{c}"), json!(format!("#{rgb:06x}")));
    }
    let mut circulo = |radio: f32, estilo: Value| {
        let mut e = objeto(o.sitio(-radio, -radio, 2.0 * radio, 2.0 * radio));
        e.extend(objeto(estilo));
        json!({ "tipo": "arco", "estilo": e })
    };
    let punto = circulo(
        4.5,
        json!({ "fondo": "$color.clase_{coche.clase}", "borde": { "ancho": "$medida.fino", "color": "$color.filo" } }),
    );
    let halo = circulo(9.0, json!({ "fondo": "$color.halo" }));
    let propio = circulo(
        5.5,
        json!({ "fondo": "$color.clase_propio", "borde": { "ancho": "$medida.grueso", "color": "$color.blanco" } }),
    );
    o.medidas.insert("fino".into(), json!(1.5));
    o.medidas.insert("grueso".into(), json!(2.0));
    o.colores.insert("filo".into(), json!("#110f10"));
    o.colores.insert("blanco".into(), json!("#ffffff"));
    o.colores.insert("halo".into(), json!("#e14a5440"));
    let cero = o.sitio(0.0, 0.0, 0.0, 0.0);
    // El jugador lleva otro dibujo, y los que van detrás en la foto lo tapan.
    let turno = coches
        .iter()
        .position(|c| c["propio"] == json!(true))
        .unwrap_or(coches.len());
    let (antes, resto) = coches.split_at(turno);
    let (yo, despues) = resto.split_at(resto.len().min(1));
    for (lista, coches, hijos) in [
        ("coches", antes, vec![punto.clone()]),
        ("propios", yo, vec![halo, propio]),
        ("despues", despues, vec![punto]),
    ] {
        let mut estilo = cero.clone();
        estilo["x"] = json!("{coche.x}");
        estilo["y"] = json!("{coche.y}");
        o.hijos.push(
            json!({ "tipo": "lista", "de": lista, "como": "coche", "clave": "id", "estilo": cero,
            "plantilla": { "tipo": "caja", "estilo": estilo, "hijos": hijos } }),
        );
        let (campo, valor) = (
            json!({ "lista": { "id": "numero", "x": "numero", "y": "numero",
                "clase": { "enum": ["hypercar", "lmp2", "lmp3", "gt3", "otra"] } } }),
            Value::Array(coches.to_vec()),
        );
        o.dato(lista, campo, valor);
    }
}
fn mapa(e: f32) -> (Obra, Vec<(&'static str, &'static [u8])>) {
    use vantare_domain::track_map::{DEMO_LE_MANS_POINTS, Geometry, project_with_geometry};
    let g = Geometry {
        track_name: "Le Mans",
        label: "Le Mans",
        points_m: DEMO_LE_MANS_POINTS,
        synthetic: true,
    };
    let vm = project_with_geometry(
        &foto_de("track-map-design-system.sequence.json", 0),
        Preferences::default(),
        Some(&g),
    );
    let mut o = Obra::nueva(320.0, 248.0, e);
    let k = 188.0 / 220.0;
    let coches = vm.markers.iter().map(|m| {
        let clase = match m
            .class_name
            .as_deref()
            .unwrap_or("")
            .to_ascii_uppercase()
            .as_str()
        {
            "HYPERCAR" => "hypercar",
            "LMP2" => "lmp2",
            "LMP3" => "lmp3",
            "GT3" | "LMGT3" => "gt3",
            _ => "otra",
        };
        json!({ "id": m.id.0, "propio": m.is_player, "clase": clase,
            "x": (320.0 - 320.0 * k) / 2.0 + m.point.x * k, "y": 32.0 + m.point.y * k })
    });
    mapa_con(
        &mut o,
        vm.outline
            .iter()
            .flat_map(|p| [json!(p.x), json!(p.y)])
            .collect(),
        &coches.collect::<Vec<_>>(),
    );
    (o, Vec::new())
}
fn radar(e: f32) -> (Obra, Vec<(&'static str, &'static [u8])>) {
    let vm = vantare_domain::radar::project(&foto_de("radar-design-system.sequence.json", 0));
    let mut o = Obra::nueva(220.0, 220.0, e);
    for (activo, centro) in [(vm.overlap_left, 0.0), (vm.overlap_right, 1.0)] {
        if activo {
            let (a, b) = (o.color(0xf25a5a, 0.55), o.color(0xf25a5a, 0.0));
            o.caja(
                [0.0, 0.0, 220.0, 220.0],
                0.0,
                json!({ "radial": { "centro": [centro, 0.5],
                "radio": [54.0 / 220.0, 0.55], "paradas": [[a, 0], [b, 1]] } }),
            );
        }
    }
    // GPUI ajusta el grosor de los bordes a píxel entero.
    let entero = |v: f32| ((v * e - 0.5).ceil() / e).max(1.0 / e);
    let raya = o.medida(entero(1.0));
    for r in [40.0, 80.0] {
        let borde = json!({ "ancho": raya, "color": o.color(0xffffff, 0.07) });
        o.lisa([110.0 - r, 110.0 - r, 2.0 * r, 2.0 * r], r, 0, 0.0)["estilo"]["borde"] = borde;
    }
    o.lisa([109.5, 8.0, 1.0, 204.0], 0.0, 0xffffff, 0.05);
    o.lisa([8.0, 109.5, 204.0, 1.0], 0.0, 0xffffff, 0.05);
    let mut coches: Vec<_> = vm
        .cars
        .iter()
        .map(|r| {
            (
                110.0 + r.right_m as f32 * 8.0,
                110.0 - r.ahead_m as f32 * 8.0,
                if r.near { 0.92 } else { 0.35 },
                false,
            )
        })
        .filter(|c| (8.0..=212.0).contains(&c.0) && (20.0..=200.0).contains(&c.1))
        .collect();
    coches.push((110.0, 110.0, 1.0, true));
    for (x, y, a, propio) in coches {
        let borde = json!({ "ancho": o.medida(entero(2.5)), "color": o.color(0xe14a54, 1.0) });
        let c = o.lisa(
            [x - 8.0, y - 19.2, 16.0, 38.4],
            4.0,
            if propio { 0xf2eeee } else { 0x22c55e },
            a,
        );
        if propio {
            c["estilo"]["borde"] = borde;
        }
        o.lisa([x - 5.0, y - 14.2, 10.0, 6.0], 2.0, 0, 0.35);
    }
    (o, Vec::new())
}
fn volante_de(e: f32, svg: &'static [u8]) -> (Obra, Vec<(&'static str, &'static [u8])>) {
    let vm = vantare_domain::pedals_telemetry::project(
        &foto_de("pedals-telemetry.snapshot.json", 0),
        Preferences::default(),
    );
    let mut o = Obra::nueva(380.0, 64.0, e);
    for (i, (v, c)) in vm
        .pedals
        .iter()
        .zip([0x4f8ef7, 0xe14a54, 0x22c55e])
        .enumerate()
    {
        let y = 12.0 + i as f32 * 16.0;
        o.lisa([90.0, y, 188.0, 8.0], 4.0, 0xffffff, 0.08);
        o.lisa(
            [90.0, y, 188.0 * v.expect("pedal") as f32, 8.0],
            4.0,
            c,
            1.0,
        );
    }
    o.dato(
        "giro",
        json!("numero"),
        json!((vm.steering.expect("giro") * 900.0).round() / 2.0),
    );
    let sitio = o.ajustar([320.0, 2.0, 40.0, 40.0]);
    o.nodo(
        sitio,
        None,
        None,
        json!({ "tipo": "imagen", "recurso": "volante" }),
    )["estilo"]["giro"] = json!("{giro}");
    (o, vec![("volante", svg)])
}
fn volante(e: f32) -> (Obra, Vec<(&'static str, &'static [u8])>) {
    let (mut o, r) = volante_girado(e);
    o.modelo["giro"] = json!(0);
    (o, r)
}
fn volante_girado(e: f32) -> (Obra, Vec<(&'static str, &'static [u8])>) {
    volante_de(
        e,
        include_bytes!("../../../ui/src/pedals_telemetry/wheel.svg"),
    )
}
fn volante_499p(e: f32) -> (Obra, Vec<(&'static str, &'static [u8])>) {
    volante_de(
        e,
        include_bytes!("../../../ui/src/pedals_telemetry/wheels/ferrari-499p.svg"),
    )
}
fn banderas(e: f32) -> (Obra, Vec<(&'static str, &'static [u8])>) {
    let mut o = Obra::nueva(340.0, 88.0, e);
    let (a, b) = (o.color(0x4f8ef7, 0.13), o.color(0x4f8ef7, 0.0));
    o.caja(
        [1.0, 1.0, 250.0, 86.0],
        9.0,
        json!({ "lineal": { "angulo": 90, "paradas": [[a, 0], [b, 1]] } }),
    );
    o.lisa([14.0, 27.0, 48.0, 34.0], 4.0, 0x4f8ef7, 1.0);
    o.nodo(
        [14.0, 27.0, 48.0, 34.0],
        None,
        Some((0xffffff, 0.75)),
        json!({ "tipo": "linea", "vista": [48, 34],
        "cerrada": true, "puntos": [[2, 29], [6, 33], [46, 5], [42, 1]] }),
    );
    (o, Vec::new())
}
fn danos(e: f32) -> (Obra, Vec<(&'static str, &'static [u8])>) {
    let mut o = Obra::nueva(200.0, 272.0, e);
    let todo = [47.2, 70.0, 105.6, 158.4];
    let camino = |d: &str| json!({ "tipo": "camino", "vista": [120, 180], "camino": d });
    o.nodo(todo, Some((1.2, 0xffffff, 0.28)), Some((0x3a3335, 0.5)), camino(
        "M32 34Q30 14 48 9H72Q90 14 88 34L90 58Q85 90 90 122L88 148Q86 158 76 158H44Q34 158 32 148L30 122Q35 90 30 58Z"));
    for (x, y) in [(18.0, 24.0), (92.0, 24.0), (18.0, 118.0), (92.0, 118.0)] {
        o.lisa(
            [47.2 + x * 0.88, 70.0 + y * 0.88, 8.8, 24.64],
            3.0,
            0x5a5052,
            1.0,
        );
    }
    o.nodo(
        todo,
        Some((2.0, 0x110f10, 1.0)),
        None,
        camino("M60 54V124M30 54H90M30 124H90"),
    );
    o.nodo(
        todo,
        Some((1.0, 0xffffff, 0.18)),
        Some((0x0d0b0c, 1.0)),
        camino("M52 62Q60 50 68 62V92Q60 98 52 92Z"),
    );
    (o, Vec::new())
}

// ------------------------------------------------------------------- parecido

type Caso = (
    &'static str,
    fn(f32) -> (Obra, Vec<(&'static str, &'static [u8])>),
);
const CASOS: [Caso; 9] = [
    ("telemetria", telemetria),
    ("delta", delta),
    ("mapa", mapa),
    ("radar", radar),
    ("volante", volante),
    ("volante-girado", volante_girado),
    ("volante-499p-girado", volante_499p),
    ("banderas", banderas),
    ("danos", danos),
];

/// Las referencias son una reproducción por software de lo que hace GPUI
/// (`evidence/isa-3048/dibujo/referencia`): sin textos ni panel.
#[test]
fn se_parece_a_lo_que_pinta_hoy() -> Resultado<()> {
    let lienzo = CapturaSoftware::nueva(super::Fuentes::Paquete)?;
    let mut fuera = Vec::new();
    for (nombre, obra) in CASOS {
        for escala in [1.0_f32, 1.25, 1.5, 2.0] {
            let (mut o, recursos) = obra(escala);
            let carga = o.cargar(&recursos).expect("receta");
            let lote = Escena::nueva(carga.receta)
                .actualizar(&o.datos(), Instante(1.0), &lienzo.texto)
                .expect("escena");
            let tamano = (
                (o.ancho * escala).ceil() as u32,
                (o.alto * escala).ceil() as u32,
            );
            let fichero = format!("{nombre}-{:.0}.png", escala * 100.0);
            if let Some(d) = std::env::var_os("VANTARE_DIBUJOS") {
                let ruta = std::path::Path::new(&d).join(&fichero);
                lienzo.capturar_a_escala(&lote, Instante(100.0), tamano, escala, &ruta)?;
            }
            let ruta = format!(
                "{}/tests/fixtures/dibujo/{fichero}",
                env!("CARGO_MANIFEST_DIR")
            );
            let png = std::fs::read(ruta).expect("referencia");
            let Imagen::Mapa { ancho, alto, bgra } = receta::leer_imagen(&png).expect("PNG") else {
                panic!("la referencia no es un PNG");
            };
            assert_eq!((ancho, alto), tamano, "{fichero}");
            let pixeles = lienzo.pixeles(&lote, tamano, escala)?;
            let distintos = pixeles
                .chunks(4)
                .zip(bgra.chunks(4))
                .filter(|(a, b)| a.iter().zip(*b).any(|(a, b)| a.abs_diff(*b) > 8))
                .count();
            let parte = 100.0 * distintos as f64 / (f64::from(ancho) * f64::from(alto));
            println!("{fichero}: {parte:.3} % ({distintos} píxeles)");
            // Hoy el SVG se gira y luego se pinta; aquí lo gira la gráfica ya
            // pintado, sin repintar: los bordes salen algo más suaves.
            // Y en «volante» cuentan las puntas redondas de las barras (`Rect`).
            let tope = match nombre {
                "volante" => 0.23,
                _ if nombre.ends_with("girado") => 0.8,
                _ => 0.2,
            };
            if parte > tope {
                fuera.push(format!("{fichero}: {parte:.3} %"));
            }
        }
    }
    assert!(fuera.is_empty(), "{fuera:#?}");
    Ok(())
}

// ------------------------------------------------------------ trazas en anillo

/// Un mapa de bits que hace de superficie de la traza.
struct Mapa {
    ctx: ID2D1DeviceContext,
    mapa: ID2D1Bitmap1,
    tamano: D2D_SIZE_U,
}
fn propiedades() -> D2D1_BITMAP_PROPERTIES1 {
    D2D1_BITMAP_PROPERTIES1 {
        pixelFormat: D2D1_PIXEL_FORMAT {
            format: DXGI_FORMAT_B8G8R8A8_UNORM,
            alphaMode: D2D1_ALPHA_MODE_PREMULTIPLIED,
        },
        dpiX: 96.0,
        dpiY: 96.0,
        bitmapOptions: D2D1_BITMAP_OPTIONS_TARGET,
        ..Default::default()
    }
}
impl Mapa {
    fn nuevo(d2d: &ID2D1Device, ancho: i64, alto: i32) -> Resultado<Self> {
        let tamano = D2D_SIZE_U {
            width: ancho as u32,
            height: alto as u32,
        };
        // SAFETY: recursos WARP del mismo hilo.
        unsafe {
            let ctx = d2d.CreateDeviceContext(D2D1_DEVICE_CONTEXT_OPTIONS_NONE)?;
            let mapa = ctx.CreateBitmap(tamano, None, 0, &propiedades())?;
            ctx.SetTarget(&mapa);
            Ok(Self { ctx, mapa, tamano })
        }
    }
    fn leer(&self) -> Resultado<Vec<u8>> {
        // SAFETY: mapa de lectura del mismo tamaño; se desmapea tras copiar.
        unsafe {
            let lectura = self.ctx.CreateBitmap(
                self.tamano,
                None,
                0,
                &D2D1_BITMAP_PROPERTIES1 {
                    bitmapOptions: D2D1_BITMAP_OPTIONS_CPU_READ | D2D1_BITMAP_OPTIONS_CANNOT_DRAW,
                    ..propiedades()
                },
            )?;
            lectura.CopyFromBitmap(None, &self.mapa, None)?;
            let m = lectura.Map(D2D1_MAP_OPTIONS_READ)?;
            let bytes = std::slice::from_raw_parts(m.bits, (m.pitch * self.tamano.height) as usize)
                .chunks(m.pitch as usize)
                .flat_map(|f| &f[..self.tamano.width as usize * 4])
                .copied()
                .collect();
            lectura.Unmap()?;
            Ok(bytes)
        }
    }
}
impl Anillo for Mapa {
    fn pintar(
        &mut self,
        region: RECT,
        f: &mut dyn FnMut(&ID2D1DeviceContext, POINT) -> Resultado<()>,
    ) -> Resultado<()> {
        // SAFETY: par BeginDraw/EndDraw sobre el destino fijado al crearlo.
        unsafe {
            self.ctx.BeginDraw();
            let hecho = f(
                &self.ctx,
                POINT {
                    x: region.left,
                    y: region.top,
                },
            );
            self.ctx.EndDraw(None, None)?;
            hecho
        }
    }
}
fn dispositivo() -> Resultado<(ID2D1Device, Texto)> {
    // SAFETY: COM STA del hilo de la prueba.
    unsafe { CoInitializeEx(None, COINIT_APARTMENTTHREADED).ok()? };
    let dxgi = crear_dxgi(true)?;
    // SAFETY: dispositivo WARP vivo.
    Ok((
        unsafe { D2D1CreateDevice(&dxgi, None)? },
        Texto::nuevo(super::Fuentes::Paquete)?,
    ))
}

/// Pedales inventados a 50 Hz, con huecos: `[t, freno, gas, embrague]`.
fn pedales(i: u32) -> [Value; 4] {
    let t = f64::from(i) * 0.02;
    let v = |fase: f64, f: f64| {
        if i % 400 > 385 {
            Value::Null
        } else {
            json!(
                ((t * f + fase).sin() * 90.0 + 50.0)
                    .clamp(0.0, 100.0)
                    .round()
            )
        }
    };
    [json!(t), v(0.0, 2.1), v(2.0, 1.3), v(4.0, 5.0)]
}
fn historia(hasta: u32, ventana: f64) -> Value {
    let desde = hasta.saturating_sub((ventana / 0.02) as u32);
    Value::Array((desde..=hasta).flat_map(pedales).collect())
}
fn traza_de(lote: &Lote) -> Option<(CapaId, Arc<Traza>, Rect)> {
    lote.operaciones.iter().find_map(|o| match o {
        Operacion::Pintar { id, dibujos } => super::traza::sola(dibujos).map(|t| {
            let Dibujo::Traza { rect, .. } = &dibujos[0] else {
                unreachable!()
            };
            (*id, t.clone(), *rect)
        }),
        _ => None,
    })
}
fn obra_traza(ventana: f64) -> Obra {
    let mut o = Obra::nueva(600.0, 84.0, 1.0);
    traza_pedales(&mut o, 3, ventana);
    o.dato("historia", json!({ "muestras": 3 }), json!([]));
    o.dato("ahora", json!("numero"), json!(0));
    o
}

/// Tras muchas vueltas, el anillo enseña lo mismo que pintarlo entero.
#[test]
fn el_anillo_equivale_a_repintarlo_todo() -> Resultado<()> {
    let (d2d, texto) = dispositivo()?;
    for (densidad, ventana) in [(1.0_f32, 2.0), (1.5, 3.0)] {
        let mut o = obra_traza(ventana);
        let mut escena = Escena::nueva(o.cargar(&[]).expect("receta").receta);
        let mut estado: Option<(Recorrido, Mapa)> = None;
        let (mut enteras, mut vueltas) = (0, 0);
        for i in 0..1200 {
            // A veces faltan fotos: el salto es mayor.
            if i % 97 > 90 {
                continue;
            }
            o.modelo["historia"] = historia(i, ventana);
            o.modelo["ahora"] = json!(f64::from(i) * 0.02);
            let lote = escena
                .actualizar(&o.datos(), Instante(f64::from(i)), &texto)
                .expect("escena");
            let (_, traza, r) = traza_de(&lote).expect("traza");
            let ancho = i64::from((r.ancho * densidad).ceil() as i32);
            let alto = (r.alto * densidad).ceil() as i32;
            let falta = if let Some((rec, _)) = &mut estado {
                rec.avanzar(traza)
            } else {
                let rec = Recorrido::nuevo(
                    traza,
                    ancho,
                    r.alto * densidad,
                    f64::from(r.ancho * densidad),
                    densidad,
                );
                estado = Some((rec, Mapa::nuevo(&d2d, ancho, alto)?));
                Falta::Todo
            };
            let (rec, mapa) = estado.as_mut().expect("anillo");
            enteras += u32::from(falta == Falta::Todo);
            poner_al_dia(rec, falta, alto, &texto.figuras, mapa)?;
            vueltas = rec.izquierda / ancho;
            if i % 61 == 0 {
                let mut entero = Mapa::nuevo(&d2d, ancho, alto)?;
                poner_al_dia(rec, Falta::Todo, alto, &texto.figuras, &mut entero)?;
                let (a, b) = (mapa.leer()?, entero.leer()?);
                // Lo que ya ha salido de la historia se ve hasta que sale por la izquierda.
                let primera =
                    rec.traza.x(rec.escalas, rec.traza.muestras[0].x) + 8.0 * f64::from(densidad);
                let mut distintos = 0;
                for (n, (a, b)) in a.chunks(4).zip(b.chunks(4)).enumerate() {
                    let columna = (n as i64 % ancho - rec.izquierda).rem_euclid(ancho);
                    if (columna + rec.izquierda) as f64 > primera {
                        distintos += u32::from(a.iter().zip(b).any(|(a, b)| a.abs_diff(*b) > 2));
                    }
                }
                // Algún borde casi plano que pasa justo por una muestra cambia
                // esa muestra según el tamaño del triángulo: nunca una zona.
                assert!(distintos <= 6, "foto {i}: {distintos} píxeles distintos");
            }
        }
        println!("densidad {densidad}: {vueltas} vueltas, {enteras} pintadas enteras");
        assert!(
            vueltas >= 5 && enteras == 1,
            "{vueltas} vueltas, {enteras} enteras"
        );
    }
    Ok(())
}

/// Lo que obliga a empezar de cero, y lo que no pinta nada.
#[test]
fn la_traza_solo_se_repinta_entera_cuando_toca() {
    let mut o = obra_traza(6.0);
    let mut escena = Escena::nueva(o.cargar(&[]).expect("receta").receta);
    let texto = Texto::nuevo(super::Fuentes::Paquete).expect("DirectWrite");
    let mut foto = |historia: Value, ahora: f64| {
        o.modelo["historia"] = historia;
        o.modelo["ahora"] = json!(ahora);
        traza_de(
            &escena
                .actualizar(&o.datos(), Instante(ahora.max(0.0)), &texto)
                .expect("escena"),
        )
        .expect("traza")
        .1
    };
    let mut rec = Recorrido::nuevo(foto(historia(500, 6.0), 10.0), 448, 67.0, 448.0, 1.0);
    let Falta::Columnas(a, b) = rec.avanzar(foto(historia(501, 6.0), 10.02)) else {
        panic!("una muestra más no repinta todo");
    };
    assert!(b - a <= 16, "columnas pintadas: {}", b - a);
    // Pasa el tiempo sin muestras: solo se limpian las columnas que entran.
    let Falta::Columnas(a, b) = rec.avanzar(foto(historia(501, 6.0), 10.5)) else {
        panic!("sin muestras no repinta todo");
    };
    assert!(
        (30..=40).contains(&(b - a)),
        "columnas limpiadas: {}",
        b - a
    );
    // Otra sesión: el tiempo vuelve atrás. Y un salto mayor que la ventana.
    assert_eq!(rec.avanzar(foto(historia(100, 6.0), 2.0)), Falta::Todo);
    assert_eq!(rec.avanzar(foto(historia(900, 6.0), 18.0)), Falta::Todo);
    // Cambia una muestra del medio: se repinta desde ella.
    let mut otra = historia(901, 6.0);
    otra[4 * 250 + 1] = json!(3);
    let Falta::Columnas(a, _) = rec.avanzar(foto(otra, 18.02)) else {
        panic!("una muestra cambiada no repinta todo");
    };
    assert!(
        (a - rec.izquierda - 366).abs() < 10,
        "desde {}",
        a - rec.izquierda
    );
    assert_eq!(rec.avanzar(foto(json!([]), 18.04)), Falta::Todo);
    assert_eq!(
        rec.avanzar(foto(json!([]), 18.06)),
        Falta::Columnas(448, 449)
    );
}

// ---------------------------------------------------------------------- coste

fn reparto(nombre: &str, mut ms: Vec<f64>) -> f64 {
    ms.sort_by(f64::total_cmp);
    let en = |p: f64| ms[((ms.len() - 1) as f64 * p) as usize];
    println!(
        "{nombre}: mediana {:.3} ms, p99 {:.3}, peor {:.3} ({} fotos)",
        en(0.5),
        en(0.99),
        en(1.0),
        ms.len()
    );
    en(0.5)
}
/// Pinta un lote fuera de pantalla, como la plataforma, y vacía la cola.
fn pintar_lote(
    ctx: &ID2D1DeviceContext,
    d2d: &ID2D1Device,
    texto: &Texto,
    lote: &Lote,
) -> Resultado<usize> {
    validar::lote(texto, CAPAS.with_borrow(Clone::clone), lote)?;
    let mut pintadas = 0;
    for op in &lote.operaciones {
        match op {
            Operacion::Crear { id, padre, .. } => {
                CAPAS.with_borrow_mut(|c| {
                    c.insert(
                        *id,
                        (
                            *padre,
                            Rect {
                                x: 0.0,
                                y: 0.0,
                                ancho: 1.0,
                                alto: 1.0,
                            },
                        ),
                    )
                });
            }
            Operacion::Pintar { dibujos, .. } if super::traza::sola(dibujos).is_none() => {
                pintadas += 1;
                // SAFETY: par BeginDraw/EndDraw sobre un mapa de bits propio.
                unsafe {
                    ctx.BeginDraw();
                    let hecho = super::pintar::dibujar(ctx, texto, dibujos, Instante(0.0));
                    ctx.EndDraw(None, None)?;
                    hecho?;
                }
            }
            _ => {}
        }
    }
    vaciar_cola(d2d)?;
    Ok(pintadas)
}
thread_local! {
    static CAPAS: std::cell::RefCell<BTreeMap<CapaId, (Option<CapaId>, Rect)>> = const { std::cell::RefCell::new(BTreeMap::new()) };
}

/// Tiempos por foto, sin lo que cuesta `DComp`. Solo en `--release` se exigen.
/// Cuántas pruebas más corren en este proceso: libtest pone a cada hilo el
/// nombre de la suya.
fn otras_pruebas() -> Resultado<usize> {
    use windows::Win32::{
        Foundation::{CloseHandle, HLOCAL, LocalFree},
        System::{
            Diagnostics::ToolHelp::{
                CreateToolhelp32Snapshot, TH32CS_SNAPTHREAD, THREADENTRY32, Thread32First,
                Thread32Next,
            },
            Threading::{
                GetCurrentProcessId, GetCurrentThreadId, GetThreadDescription, OpenThread,
                THREAD_QUERY_LIMITED_INFORMATION,
            },
        },
    };
    let mut entrada = THREADENTRY32 {
        dwSize: std::mem::size_of::<THREADENTRY32>() as u32,
        ..Default::default()
    };
    let mut otras = 0;
    // SAFETY: entrada del tamaño declarado; cada handle y cada texto se sueltan.
    unsafe {
        let foto = CreateToolhelp32Snapshot(TH32CS_SNAPTHREAD, 0)?;
        let mut hay = Thread32First(foto, &raw mut entrada).is_ok();
        while hay {
            if entrada.th32OwnerProcessID == GetCurrentProcessId()
                && entrada.th32ThreadID != GetCurrentThreadId()
                && let Ok(hilo) = OpenThread(
                    THREAD_QUERY_LIMITED_INFORMATION,
                    false,
                    entrada.th32ThreadID,
                )
            {
                if let Ok(nombre) = GetThreadDescription(hilo) {
                    otras += usize::from(String::from_utf16_lossy(nombre.as_wide()).contains("::"));
                    LocalFree(Some(HLOCAL(nombre.0.cast())));
                }
                CloseHandle(hilo)?;
            }
            hay = Thread32Next(foto, &raw mut entrada).is_ok();
        }
        CloseHandle(foto)?;
    }
    Ok(otras)
}

/// Las pruebas que miden, contando la que está midiendo.
static MIDEN: AtomicUsize = AtomicUsize::new(0);
static TURNO: Mutex<()> = Mutex::new(());

/// El turno de medir: al soltarlo mide la siguiente.
pub(crate) struct Sola(#[allow(dead_code)] MutexGuard<'static, ()>);

impl Drop for Sola {
    fn drop(&mut self) {
        MIDEN.fetch_sub(1, Ordering::SeqCst);
    }
}

/// Una medida con tope no vale si compite con el resto de la suite: espera a que
/// acaben. Las que esperan su turno no estorban.
pub(crate) fn esperar_a_estar_sola() -> Resultado<Sola> {
    MIDEN.fetch_add(1, Ordering::SeqCst);
    // Si la anterior falló midiendo, el turno sigue valiendo.
    let sola = Sola(TURNO.lock().unwrap_or_else(PoisonError::into_inner));
    let desde = Instant::now();
    while otras_pruebas()? >= MIDEN.load(Ordering::SeqCst) {
        assert!(desde.elapsed().as_secs() < 500, "las demás no acaban");
        std::thread::sleep(std::time::Duration::from_millis(50));
    }
    Ok(sola)
}

#[test]
fn coste_por_foto() -> Resultado<()> {
    let _sola = if cfg!(debug_assertions) {
        None
    } else {
        Some(esperar_a_estar_sola()?)
    };
    let (d2d, texto) = dispositivo()?;
    let lienzo = Mapa::nuevo(&d2d, 1520, 544)?;
    let mut medianas = Vec::new();
    // Pedales con tres señales y 8 s; al 100 y al 200 %.
    for densidad in [1.0_f32, 2.0] {
        let mut o = obra_traza(8.0);
        let mut escena = Escena::nueva(o.cargar(&[]).expect("receta").receta);
        let mut estado: Option<(Recorrido, Mapa)> = None;
        let mut ms = Vec::new();
        let mut primera = 0.0;
        for i in 400..2000 {
            o.modelo["historia"] = historia(i, 8.0);
            o.modelo["ahora"] = json!(f64::from(i) * 0.02);
            let datos = o.datos();
            let reloj = Instant::now();
            let lote = escena
                .actualizar(&datos, Instante(f64::from(i)), &texto)
                .expect("escena");
            pintar_lote(&lienzo.ctx, &d2d, &texto, &lote)?;
            let (_, traza, r) = traza_de(&lote).expect("traza");
            let ancho = i64::from((r.ancho * densidad) as i32);
            let alto = (r.alto * densidad) as i32;
            let falta = if let Some((rec, _)) = &mut estado {
                rec.avanzar(traza)
            } else {
                let rec = Recorrido::nuevo(
                    traza,
                    ancho,
                    r.alto * densidad,
                    f64::from(r.ancho * densidad),
                    densidad,
                );
                estado = Some((rec, Mapa::nuevo(&d2d, ancho, alto)?));
                Falta::Todo
            };
            let (rec, mapa) = estado.as_mut().expect("anillo");
            poner_al_dia(rec, falta, alto, &texto.figuras, mapa)?;
            vaciar_cola(&d2d)?;
            let t = reloj.elapsed().as_secs_f64() * 1000.0;
            if falta == Falta::Todo {
                primera = t;
            } else {
                ms.push(t);
            }
        }
        println!(
            "traza al {:.0} %, primera pintada: {primera:.2} ms",
            densidad * 100.0
        );
        medianas.push((
            "traza",
            reparto(&format!("traza al {:.0} %", densidad * 100.0), ms),
        ));
        CAPAS.take();
    }
    // Mapa: 512 puntos y 104 coches que se mueven en cada foto.
    let pista = (0..512)
        .flat_map(|i| {
            let a = f64::from(i) / 512.0 * std::f64::consts::TAU;
            [
                json!(160.0 + 120.0 * a.cos()),
                json!(110.0 + 80.0 * a.sin() + 10.0 * (5.0 * a).sin()),
            ]
        })
        .collect();
    let coches = |t: f64| -> Vec<Value> {
        (0..104)
            .map(|i| {
                let a = f64::from(i) / 104.0 * std::f64::consts::TAU + t;
                json!({ "id": i, "propio": i == 52, "clase": (["hypercar", "lmp2", "gt3"][i as usize % 3]),
                    "x": 160.0 + 100.0 * a.cos(), "y": 126.0 + 70.0 * a.sin() })
            })
            .collect()
    };
    let mut o = Obra::nueva(320.0, 248.0, 1.0);
    mapa_con(&mut o, pista, &coches(0.0));
    let mut escena = Escena::nueva(o.cargar(&[]).expect("receta").receta);
    let mut ms = Vec::new();
    for i in 0..600 {
        let todos = coches(f64::from(i) * 0.002);
        o.modelo["coches"] = json!(todos[..52]);
        o.modelo["propios"] = json!(todos[52..53]);
        o.modelo["despues"] = json!(todos[53..]);
        let datos = o.datos();
        let reloj = Instant::now();
        let lote = escena
            .actualizar(&datos, Instante(f64::from(i)), &texto)
            .expect("escena");
        let pintadas = pintar_lote(&lienzo.ctx, &d2d, &texto, &lote)?;
        let t = reloj.elapsed().as_secs_f64() * 1000.0;
        if i == 0 {
            println!("mapa, primera pintada: {t:.2} ms ({pintadas} capas)");
        } else {
            assert_eq!(pintadas, 0, "mover coches no repinta");
            ms.push(t);
        }
    }
    medianas.push(("mapa", reparto("mapa con 104 coches", ms)));
    CAPAS.take();
    // Volante: gira en cada foto.
    let (mut o, recursos) = volante_499p(1.0);
    let mut escena = Escena::nueva(o.cargar(&recursos).expect("receta").receta);
    let mut ms = Vec::new();
    for i in 0..600 {
        o.modelo["giro"] = json!(f64::from(i) * 0.7);
        let datos = o.datos();
        let reloj = Instant::now();
        let lote = escena
            .actualizar(&datos, Instante(f64::from(i)), &texto)
            .expect("escena");
        let pintadas = pintar_lote(&lienzo.ctx, &d2d, &texto, &lote)?;
        let t = reloj.elapsed().as_secs_f64() * 1000.0;
        if i == 0 {
            println!("volante, primera pintada: {t:.2} ms");
        } else {
            assert_eq!(pintadas, 0, "girar no repinta");
            assert!(lote.operaciones.iter().all(|o| matches!(
                o,
                Operacion::Fijar {
                    propiedad: Propiedad::Giro,
                    ..
                }
            )));
            ms.push(t);
        }
    }
    medianas.push(("volante", reparto("volante", ms)));
    // Lo que se repinta entero cuando cambia: silueta, bandera y radar.
    for (nombre, obra) in [
        ("danos", danos as fn(f32) -> _),
        ("banderas", banderas),
        ("radar", radar),
    ] {
        CAPAS.take();
        let (mut o, r) = obra(1.0);
        let lote = Escena::nueva(o.cargar(&r).expect("receta").receta)
            .actualizar(&o.datos(), Instante(1.0), &texto)
            .expect("escena");
        let mut ms = Vec::new();
        for _ in 0..200 {
            CAPAS.take();
            let reloj = Instant::now();
            pintar_lote(&lienzo.ctx, &d2d, &texto, &lote)?;
            ms.push(reloj.elapsed().as_secs_f64() * 1000.0);
        }
        reparto(&format!("{nombre}, pintarlo entero"), ms);
    }
    // La meta de 0,3 ms es de lo que se repinta a 60 Hz. En el mapa manda
    // maquetar 104 capas, no pintar: su tope solo vigila que no empeore.
    if !cfg!(debug_assertions) {
        for (nombre, mediana) in medianas {
            let tope = if nombre == "mapa" { 2.0 } else { 0.3 };
            assert!(mediana <= tope, "{nombre}: {mediana:.3} ms");
        }
    }
    Ok(())
}

#[test]
#[ignore = "lenta: cargo test --release --lib dibujo -- --ignored --nocapture"]
fn una_carrera_de_trazas_no_acumula_memoria() -> Resultado<()> {
    let (d2d, texto) = dispositivo()?;
    let mut o = obra_traza(8.0);
    let mut escena = Escena::nueva(o.cargar(&[]).expect("receta").receta);
    let mut estado: Option<(Recorrido, Mapa)> = None;
    let mut marcas = Vec::new();
    for i in 0..60_000 {
        o.modelo["historia"] = historia(i, 8.0);
        o.modelo["ahora"] = json!(f64::from(i) * 0.02);
        let lote = escena
            .actualizar(&o.datos(), Instante(f64::from(i)), &texto)
            .expect("escena");
        let (_, traza, r) = traza_de(&lote).expect("traza");
        let falta = if let Some((rec, _)) = &mut estado {
            rec.avanzar(traza)
        } else {
            estado = Some((
                Recorrido::nuevo(traza, 448, r.alto, 448.0, 1.0),
                Mapa::nuevo(&d2d, 448, 67)?,
            ));
            Falta::Todo
        };
        let (rec, mapa) = estado.as_mut().expect("anillo");
        poner_al_dia(rec, falta, 67, &texto.figuras, mapa)?;
        vaciar_cola(&d2d)?;
        if i % 10_000 == 9_999 {
            let (handles, memoria) = super::fugas::proceso()?;
            println!(
                "{} fotos: {handles} identificadores, {} KB",
                i + 1,
                memoria / 1024
            );
            marcas.push((handles, memoria));
        }
    }
    let (primera, ultima) = (marcas[0], marcas[marcas.len() - 1]);
    assert!(ultima.0 <= primera.0 + 8, "identificadores");
    assert!(ultima.1 <= primera.1 + 2 * 1_048_576, "memoria privada");
    Ok(())
}

// ---------------------------------------------------------------- datos raros

#[test]
fn los_datos_raros_se_rechazan_sin_perder_lo_anterior() -> Resultado<()> {
    let lienzo = CapturaSoftware::nueva(super::Fuentes::Paquete)?;
    let nan = json!(f64::NAN);
    assert!(nan.is_null(), "serde_json escribe NaN como null");
    let casos = |campo: &str| -> Vec<(Value, bool)> {
        match campo {
            "pista" => vec![
                (json!([]), true),
                (json!([1, 2]), true),
                (json!([1, 2, 3]), false),
                (json!([1, 2, nan, 4]), false),
                (json!([1, 2, 3, 1e9]), false),
                (json!([1, 2, 3, 900]), false),
                (json!([5, 5, 5, 5, 5, 5]), true),
                (json!("texto"), false),
                (Value::Array(vec![json!(1); 8192]), true),
                (Value::Array(vec![json!(1); 8194]), false),
            ],
            "historia" => vec![
                (json!([]), true),
                (json!([1, 2, 3]), true),
                (json!([1, 2]), false),
                (json!([1, nan, nan, 2, 5, 6, 3, 5, nan]), true),
                (json!([nan, 1, 2]), false),
                (json!([2, 1, 2, 1, 1, 2]), false),
                (json!([1, 5e5, -5e5, 1, 5, 5]), true),
                (json!([1, 1e30, 2]), false),
                (json!([1, [], {}]), false),
                (Value::Array(vec![json!(1); 3 * 4096]), true),
                (Value::Array(vec![json!(1); 3 * 4097]), false),
            ],
            "giro" => vec![
                (json!(1e5), true),
                (nan.clone(), false),
                (json!("90"), false),
            ],
            _ => vec![
                (json!(1e6), true),
                (json!(-1e6), true),
                (nan.clone(), false),
            ],
        }
    };
    for (obra, campos) in [
        (mapa as fn(f32) -> _, &["pista"][..]),
        (telemetria, &["historia", "ahora"]),
        (volante, &["giro"]),
    ] {
        let (mut o, r) = obra(1.0);
        let receta = o.cargar(&r).expect("receta").receta;
        let tamano = (o.ancho as u32, o.alto as u32);
        for campo in campos {
            for (n, (valor, vale)) in casos(campo).into_iter().enumerate() {
                let mut escena = Escena::nueva(receta.clone());
                escena
                    .actualizar(&o.datos(), Instante(0.0), &lienzo.texto)
                    .expect("bueno");
                let mut datos = o.datos();
                datos[*campo] = valor;
                let hecho = escena.actualizar(&datos, Instante(1.0), &lienzo.texto);
                assert_eq!(hecho.is_ok(), vale, "{campo} {n}: {hecho:?}");
                if vale {
                    let lote = Escena::nueva(receta.clone())
                        .actualizar(&datos, Instante(0.0), &lienzo.texto)
                        .expect("desde cero");
                    lienzo.pixeles(&lote, tamano, 1.5)?;
                }
                // Sigue viva con el modelo bueno.
                escena
                    .actualizar(&o.datos(), Instante(2.0), &lienzo.texto)
                    .expect("sigue");
            }
        }
    }
    // Tamaños cero: no pintan y no fallan.
    for (w, h) in [(0.0, 0.0), (0.0, 50.0), (50.0, 0.0)] {
        let (mut o, r) = telemetria(1.0);
        for n in [
            json!({ "tipo": "traza", "de": "historia", "traza": o.hijos[4]["traza"].clone() }),
            json!({ "tipo": "linea", "puntos": [[0, 0], [1, 1]] }),
            json!({ "tipo": "arco" }),
        ] {
            let borde = (n["tipo"] != "traza").then_some((1.0, 0xffffff, 1.0));
            o.nodo([5.0, 5.0, w, h], borde, None, n);
        }
        let lote = Escena::nueva(o.cargar(&r).expect("receta").receta)
            .actualizar(&o.datos(), Instante(0.0), &lienzo.texto)
            .expect("tamaño cero");
        lienzo.pixeles(&lote, (600, 84), 1.0)?;
    }
    // Una traza gigante pediría una superficie de gigas.
    let mut o = obra_traza(6.0);
    let estilo = o.sitio(0.0, 0.0, 9000.0, 67.0);
    o.hijos[0]["estilo"] = estilo;
    let receta = o.cargar(&[]).expect("receta").receta;
    assert!(
        Escena::nueva(receta)
            .actualizar(&o.datos(), Instante(0.0), &lienzo.texto)
            .is_err()
    );
    Ok(())
}

#[test]
fn el_arco_admite_cualquier_angulo() -> Resultado<()> {
    let lienzo = CapturaSoftware::nueva(super::Fuentes::Paquete)?;
    let mut o = Obra::nueva(40.0, 40.0, 1.0);
    o.nodo(
        [5.0, 5.0, 30.0, 30.0],
        Some((4.0, 0xffffff, 1.0)),
        None,
        json!({ "tipo": "arco", "desde": "{a}", "hasta": "{b}" }),
    );
    o.dato("a", json!("numero"), json!(0));
    o.dato("b", json!("numero"), json!(0));
    let receta = o.cargar(&[]).expect("receta").receta;
    // Arriba, derecha, abajo e izquierda del anillo.
    let sitios = [(20, 5), (34, 20), (20, 34), (5, 20)];
    for (a, b, esperado) in [
        (0.0, 0.0, [false; 4]),
        (0.0, 360.0, [true; 4]),
        (0.0, 5000.0, [true; 4]),
        (45.0, 135.0, [false, true, false, false]),
        (135.0, 45.0, [false, true, false, false]),
        (-45.0, 45.0, [true, false, false, false]),
        (-135.0, 135.0, [true, true, false, true]),
        (720.0 + 100.0, 720.0 + 300.0, [false, false, true, true]),
        (1e6, -1e6, [true; 4]),
    ] {
        o.modelo["a"] = json!(a);
        o.modelo["b"] = json!(b);
        let lote = Escena::nueva(receta.clone())
            .actualizar(&o.datos(), Instante(0.0), &lienzo.texto)
            .expect("arco");
        let p = lienzo.pixeles(&lote, (40, 40), 1.0)?;
        let visto = sitios.map(|(x, y)| p[(y * 40 + x) * 4] > 128);
        assert_eq!(visto, esperado, "de {a} a {b}");
    }
    Ok(())
}

#[test]
fn todos_los_volantes_se_leen_y_lo_raro_se_rechaza() {
    let carpeta = concat!(
        env!("CARGO_MANIFEST_DIR"),
        "/../ui/src/pedals_telemetry/wheels"
    );
    let mut leidos = 0;
    for f in std::fs::read_dir(carpeta).expect("volantes") {
        let ruta = f.expect("volante").path();
        let i = receta::leer_imagen(&std::fs::read(&ruta).expect("SVG"));
        assert!(i.is_ok(), "{}: {i:?}", ruta.display());
        leidos += 1;
    }
    assert_eq!(leidos, 30);
    let svg = |dentro: &str| {
        format!("<svg xmlns=\"http://www.w3.org/2000/svg\" viewBox=\"0 0 10 10\">{dentro}</svg>")
    };
    assert!(receta::leer_imagen(svg("<g transform='rotate(30 5 5) scale(.5)'><path d='M1 1l2-3 .5.5zm1,1h2v2a1 1 0 01-1 1z'/></g>").as_bytes()).is_ok());
    let hondo = format!("{}{}", "<g>".repeat(40), "</g>".repeat(40));
    let muchas = "<path d='M1 1L2 2'/>".repeat(3000);
    for raro in [
        "<image href='http://example.com/a.png'/>",
        "<image href='C:/a.png'/>",
        "<use href='#a'/>",
        "<script>alert(1)</script>",
        "<style>*{fill:red}</style>",
        "<foreignObject/>",
        "<path d='M1 1L2 2' style='fill:red'/>",
        "<path d='M1 1L2 2' fill='url(#a)'/>",
        "<path d='M1 1L2 2' filter='url(http://a)'/>",
        "<path d='M1 1L2 2' onload='x'/>",
        "<path d='L1 1'/>",
        "<path d='M1 1L2'/>",
        "<path d='M1 1L1e99 1'/>",
        "<path d='M1 1LNaN 1'/>",
        "<path d='M1 1L5000 1'/>",
        "<path d='M1 1X2 2'/>",
        "<path d='M1 1A1 1 0 2 2 5 5'/>",
        "<path d='M1 1L2 2' stroke='#fff' stroke-width='nan'/>",
        "<path d='M1 1L2 2' stroke='#fff' stroke-dasharray='0 0'/>",
        "<path d='M1 1L2 2' stroke='#fff' stroke-dasharray='-1 2'/>",
        "<circle cx='5' cy='5' r='&x;'/>",
        "<path d='M1 1L2 2' transform='skewX(3)'/>",
        "<g><path d='M1 1L2 2'/>",
        "</g>",
        "<path d='M1 1L2 2'",
        hondo.as_str(),
        muchas.as_str(),
    ] {
        let hecho = receta::leer_imagen(svg(raro).as_bytes());
        assert!(hecho.is_err(), "aceptado: {}", &raro[..raro.len().min(80)]);
    }
    for raro in [
        &b""[..],
        b"hola",
        b"\xff\xfe<svg/>",
        b"<svg/>",
        b"<svg viewBox='0 0 0 0'/>",
        b"<svg viewBox='0 0 nan 5'></svg>",
        b"<!DOCTYPE svg [<!ENTITY a 'b'>]><svg viewBox='0 0 1 1'/>",
        b"<html></html>",
        b"\x89PNG\r\n\x1a\n",
        b"\x89PNG\r\n\x1a\n\xff\xff\xff\xffIHDR",
    ] {
        assert!(receta::leer_imagen(raro).is_err(), "{raro:?}");
    }
    // PNG cortado, dañado o que miente sobre su tamaño.
    let bueno = std::fs::read(concat!(
        env!("CARGO_MANIFEST_DIR"),
        "/tests/fixtures/dibujo/banderas-100.png"
    ))
    .expect("PNG");
    assert!(receta::leer_imagen(&bueno).is_ok());
    for n in 0..bueno.len() {
        assert!(receta::leer_imagen(&bueno[..n]).is_err(), "cortado en {n}");
    }
    for (byte, valor) in [
        (16, 0xff),
        (19, 0x01),
        (23, 0x59),
        (24, 16),
        (25, 7),
        (28, 1),
    ] {
        let mut malo = bueno.clone();
        malo[byte] = valor;
        assert!(receta::leer_imagen(&malo).is_err(), "byte {byte}");
    }
}

#[test]
fn las_recetas_mal_escritas_dicen_donde() {
    let fallo = |n: Value, puntero: &str| {
        let mut o = obra_traza(6.0);
        o.dato("pista", json!("puntos"), json!([]));
        let borde = (n["tipo"] != "traza" && n["tipo"] != "imagen").then_some((1.0, 0xffffff, 1.0));
        o.nodo([0.0, 0.0, 10.0, 10.0], borde, None, n.clone());
        let e = o.cargar(&[]).expect_err("debe fallar");
        assert!(
            e.iter()
                .any(|e| e.puntero == format!("/raiz/hijos/1/{puntero}")),
            "{n}: {e:?}"
        );
    };
    fallo(json!({ "tipo": "linea" }), "puntos");
    fallo(json!({ "tipo": "linea", "puntos": [[0, 0]] }), "puntos");
    fallo(
        json!({ "tipo": "linea", "puntos": [[0, 0], [9, 9]] }),
        "puntos",
    );
    fallo(json!({ "tipo": "linea", "de": "ahora" }), "de");
    fallo(
        json!({ "tipo": "linea", "de": "pista", "uniones": "rara" }),
        "uniones",
    );
    fallo(json!({ "tipo": "arco", "desde": "{pista}" }), "desde");
    fallo(json!({ "tipo": "camino", "camino": "M0 0L" }), "camino");
    fallo(json!({ "tipo": "camino" }), "camino");
    fallo(
        json!({ "tipo": "imagen", "recurso": "C:/x.png" }),
        "recurso",
    );
    fallo(json!({ "tipo": "caja", "recurso": "x" }), "recurso");
    fallo(json!({ "tipo": "traza" }), "traza");
    let traza = |cambio: Value| {
        let mut t = objeto(json!({ "fin": 1, "ventana": 1, "rango": [0, 1], "lineas": [
            { "color": "$color.c151213ff", "grosor": 0 }, { "color": "$color.c151213ff", "grosor": 0 },
            { "color": "$color.c151213ff", "grosor": 0 }] }));
        t.extend(objeto(cambio));
        json!({ "tipo": "traza", "de": "historia", "traza": t })
    };
    fallo(traza(json!({})), "traza");
    fallo(traza(json!({ "ventana": 0 })), "traza");
    fallo(traza(json!({ "rango": [1, 1] })), "traza");
    fallo(traza(json!({ "lineas": [] })), "de");
    fallo(
        traza(
            json!({ "lineas": [{ "color": "#ffffff", "grosor": 1 }, { "color": "#ffffff", "grosor": 1 }, { "color": "#ffffff", "grosor": 1 }] }),
        ),
        "traza/lineas/0/color",
    );
}

/// El camino completo, con ventana: la superficie es una sola y no se rehace.
#[test]
#[ignore = "abre ventana: solo en el PC de juego"]
fn la_traza_avanza_en_una_ventana_sin_superficies_nuevas() -> Resultado<()> {
    let region = RECT {
        left: 0,
        top: 0,
        right: 600,
        bottom: 84,
    };
    let mut p = super::Plataforma::nueva(super::Modo::Monitor, region, super::Fuentes::Paquete)?;
    let mut o = obra_traza(1.0);
    let mut escena = Escena::nueva(o.cargar(&[]).expect("receta").receta);
    let mut creadas = 0;
    let mut ms = Vec::new();
    for i in 50..600 {
        o.modelo["historia"] = historia(i, 1.0);
        o.modelo["ahora"] = json!(f64::from(i) * 0.02);
        let reloj = Instant::now();
        let lote = escena
            .actualizar(&o.datos(), p.ahora()?, &p.texto)
            .expect("escena");
        p.aplicar(&lote)?;
        ms.push(reloj.elapsed().as_secs_f64() * 1000.0);
        if i == 50 {
            creadas = p.diagnostico().1;
        }
        std::thread::sleep(std::time::Duration::from_millis(8));
    }
    reparto("traza en ventana", ms);
    assert_eq!(p.diagnostico().1, creadas);
    Ok(())
}

/// El taller de figuras no crece con lo que ya cabía.
#[test]
fn el_taller_se_reutiliza() -> Resultado<()> {
    let taller = figuras::CacheTaller::default();
    let (d2d, texto) = dispositivo()?;
    let mut mapa = Mapa::nuevo(&d2d, 448, 67)?;
    let mut o = obra_traza(6.0);
    let mut escena = Escena::nueva(o.cargar(&[]).expect("receta").receta);
    o.modelo["historia"] = historia(500, 6.0);
    o.modelo["ahora"] = json!(10.0);
    let lote = escena
        .actualizar(&o.datos(), Instante(0.0), &texto)
        .expect("escena");
    let mut rec = Recorrido::nuevo(traza_de(&lote).expect("traza").1, 448, 67.0, 448.0, 1.0);
    poner_al_dia(&rec, Falta::Todo, 67, &taller, &mut mapa)?;
    let antes = figuras::mapas_creados();
    for i in 501..900 {
        o.modelo["historia"] = historia(i, 6.0);
        o.modelo["ahora"] = json!(f64::from(i) * 0.02);
        let lote = escena
            .actualizar(&o.datos(), Instante(f64::from(i)), &texto)
            .expect("escena");
        let falta = rec.avanzar(traza_de(&lote).expect("traza").1);
        poner_al_dia(&rec, falta, 67, &taller, &mut mapa)?;
    }
    assert_eq!(figuras::mapas_creados(), antes);
    Ok(())
}

mod revision3_dibujo;
