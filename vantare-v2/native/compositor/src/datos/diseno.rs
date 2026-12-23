//! La receta del Relative Vantare generada desde los ajustes del usuario y los
//! tokens de `native/ui/styles/vantare.json`, con la geometría del pintor
//! actual (`native/ui/src/relative/vantare.rs`). Todas las medidas y la letra
//! se multiplican por el zoom: otro tamaño se vuelve a pintar, no se estira.

use serde_json::{Map, Value, json};
use vantare_domain::widget_settings::look::{Accent, Look, Tone};

use super::eficiencia;
use super::modelo::{Ajustes, Columna};

const ESTILOS: &str = include_str!("../../../ui/styles/vantare.json");
/// `PAUSE_BANNER_HEIGHT` de `ui/src/app.rs`.
pub const PAUSA: f32 = 22.0;
/// Medio rango de la tira (`relative::STRIP_S`).
const TIRA_S: f64 = 10.0;

/// El estilo es fijo: se lee una vez (se consulta varias veces por foto y una
/// por punto de la tira).
fn estilos() -> &'static Value {
    static LEIDO: std::sync::OnceLock<Value> = std::sync::OnceLock::new();
    LEIDO.get_or_init(|| serde_json::from_str(ESTILOS).unwrap_or(Value::Null))
}

/// Lectura de tokens: `n("geometry.row_height")`.
struct Tokens(&'static Value);

impl Tokens {
    fn v(&self, ruta: &str) -> &Value {
        ruta.split('.').fold(self.0, |v, p| &v[p])
    }
    fn n(&self, ruta: &str) -> f32 {
        self.v(ruta).as_f64().unwrap_or(0.0) as f32
    }
    fn c(&self, ruta: &str) -> String {
        self.v(ruta).as_str().unwrap_or("#00000000").to_owned()
    }
}

/// `#rrggbb[aa]` con otra opacidad.
fn alfa(color: &str, opacidad: f32) -> String {
    format!(
        "{}{:02x}",
        &color[..7],
        (opacidad.clamp(0.0, 1.0) * 255.0).round() as u8
    )
}

fn variante(a: &Ajustes) -> &'static str {
    match a.tono {
        Tone::Neo => "styles.neo",
        Tone::Neutro => "styles.neutro",
    }
}

fn acento(a: &Ajustes) -> &'static str {
    match a.acento {
        Accent::Red => "accents.red",
        Accent::Amber => "accents.amber",
        Accent::Green => "accents.green",
        Accent::White => "accents.white",
    }
}

fn ancho_piloto(t: &Tokens, a: &Ajustes) -> f32 {
    match a.ancho_piloto.as_str() {
        "sm" | "xs" => t.n("relative.driver_sm"),
        "lg" if a.tiene(Columna::Dorsal) && !a.tiene(Columna::Posicion) => {
            t.n("relative.driver_lg")
                - (t.n("geometry.number_min_width") - t.n("relative.col_position"))
        }
        "lg" => t.n("relative.driver_lg"),
        _ => t.n("relative.driver_md"),
    }
}

/// Columnas colocadas (x, ancho) y ancho total del panel, sin zoom.
fn columnas(t: &Tokens, a: &Ajustes) -> (Vec<(Columna, f32, f32)>, f32) {
    let margen = t.n(&format!("{}.padding_x", variante(a)));
    let hueco = t.n("geometry.cell_gap");
    let mut x = margen + t.n("geometry.class_dot");
    let colocadas = a
        .columnas
        .iter()
        .map(|&c| {
            let ancho = match c {
                Columna::Posicion => t.n("relative.col_position"),
                Columna::Dorsal => t.n("geometry.number_min_width"),
                Columna::Piloto => ancho_piloto(t, a),
                Columna::Vueltas => t.n("relative.col_laps"),
                Columna::Valoracion => t.n("relative.col_rating"),
                Columna::Seguridad => t.n("relative.col_safety"),
                Columna::Tendencia => t.n("relative.col_trend"),
                Columna::Gap => t.n("relative.col_gap"),
            };
            x += hueco;
            let colocada = (c, x, ancho);
            x += ancho;
            colocada
        })
        .collect();
    (colocadas, x + margen)
}

/// Ancho natural del panel en puntos.
pub fn ancho(a: &Ajustes) -> f32 {
    if a.aspecto == Look::Eficiencia {
        return eficiencia::ANCHO;
    }
    columnas(&Tokens(estilos()), a).1
}

/// Alto máximo (con franja y pie), como `Plan::height`.
pub fn alto(a: &Ajustes) -> f32 {
    if a.aspecto == Look::Eficiencia {
        return eficiencia::alto(a);
    }
    let t = Tokens(estilos());
    let v = variante(a);
    let g = |n: &str| t.n(&format!("geometry.{n}"));
    let margen = t.n(&format!("{v}.padding_y"));
    2.0 + 2.0 * margen
        + t.n(&format!("{v}.header_height"))
        + t.n(&format!("{v}.header_gap"))
        + a.huecos() as f32 * g("row_height")
        + if a.tira {
            t.n("relative.strip_height") + t.n("relative.strip_gap")
        } else {
            0.0
        }
        + if a.tiene(Columna::Tendencia) {
            2.0 * g("footer_gap") + 1.0 + g("footer_height")
        } else {
            0.0
        }
        + g("banner_height")
        + g("banner_gap")
        - margen
        + 2.0 * g("footer_gap")
        + 1.0
        + g("footer_height")
}

/// `x` de un punto de la tira (esquina de su caja de 12) en puntos naturales.
pub fn x_de_punto(a: &Ajustes, ancho: f32, segundos: f64) -> f32 {
    let margen = Tokens(estilos()).n(&format!("{}.padding_x", variante(a)));
    let t = ((segundos + TIRA_S) / (2.0 * TIRA_S)).clamp(0.0, 1.0) as f32;
    margen + t * (ancho - 2.0 * margen) - 6.0
}

/// Receta, sistema y contrato listos para `receta::cargar_con_fuentes`.
pub struct Diseno {
    pub receta: String,
    pub sistema: String,
    pub contrato: &'static str,
}

/// Constructor de nodos con las medidas ya multiplicadas.
struct Obra<'a> {
    t: Tokens,
    a: &'a Ajustes,
    z: f32,
}

impl Obra<'_> {
    fn px(&self, v: f32) -> f32 {
        v * self.z
    }
    fn n(&self, ruta: &str) -> f32 {
        self.t.n(ruta)
    }
    fn g(&self, nombre: &str) -> f32 {
        self.t.n(&format!("geometry.{nombre}"))
    }
    fn c(&self, nombre: &str) -> String {
        self.t.c(&format!("colors.{nombre}"))
    }
    fn var(&self, nombre: &str) -> f32 {
        self.n(&format!("{}.{nombre}", variante(self.a)))
    }
    fn var_c(&self, nombre: &str) -> String {
        self.t.c(&format!("{}.{nombre}", variante(self.a)))
    }
    fn acento(&self) -> String {
        self.t.c(acento(self.a))
    }
    fn fuente(&self, familia: &str, peso: u16, tamano: f32, interletra: f32, linea: f32) -> Value {
        json!({
            "familia": familia,
            "peso": peso,
            "tamano": self.px(tamano),
            "interletra": self.px(interletra),
            "interlinea": self.px(linea),
            "tabulares": true,
            "mayusculas": false,
        })
    }
    fn cuerpo(&self, tamano: f32, linea: f32) -> Value {
        self.fuente("Inter", 400, tamano, 0.0, linea)
    }
    fn mono(&self, tamano: f32, linea: f32) -> Value {
        self.fuente("Space Mono", 400, tamano, 0.0, linea)
    }
    fn display(&self, tamano: f32, interletra: f32, linea: f32) -> Value {
        self.fuente("Rajdhani", 600, tamano, interletra, linea)
    }
    fn pildora(&self) -> Value {
        self.fuente(
            "Inter",
            self.n("fonts.pill_weight") as u16,
            self.n("fonts.pill"),
            self.n("fonts.pill_tracking"),
            self.g("pill_height"),
        )
    }
    /// Caja absoluta.
    fn en(&self, x: f32, y: f32, ancho: f32, alto: f32) -> Value {
        json!({
            "posicion": "absoluta",
            "izquierda": self.px(x),
            "arriba": self.px(y),
            "ancho": self.px(ancho),
            "alto": self.px(alto),
        })
    }
    /// Sección de la columna principal; con `cuando` pasa a medir `otro`.
    fn seccion(&self, id: &str, alto: f32, cambio: Option<(&str, f32)>, hijos: &[Value]) -> Value {
        let mut nodo = json!({
            "tipo": "caja",
            "id": id,
            "estilo": { "alto": self.px(alto) },
            "hijos": hijos,
        });
        if let Some((cuando, otro)) = cambio {
            nodo["estados"] = json!([{ "cuando": cuando, "estilo": { "alto": self.px(otro) } }]);
        }
        nodo
    }
}

pub(super) fn caja(id: &str, estilo: Value) -> Value {
    let mut nodo = json!({ "tipo": "caja", "id": id });
    nodo["estilo"] = estilo;
    nodo
}

pub(super) fn texto(id: &str, contenido: &str, estilo: Value) -> Value {
    let mut nodo = json!({ "tipo": "texto", "id": id, "texto": contenido });
    nodo["estilo"] = estilo;
    nodo
}

pub(super) fn con(mut base: Value, mas: Value) -> Value {
    if let (Some(base), Value::Object(mas)) = (base.as_object_mut(), mas) {
        base.extend(mas);
    }
    base
}

pub(super) fn visible(mut nodo: Value, cuando: &str) -> Value {
    nodo["visible"] = json!(cuando);
    nodo
}

pub(super) fn lineal(angulo: f32, desde: &str, hasta: &str) -> Value {
    json!({ "lineal": { "angulo": angulo, "paradas": [[desde, 0], [hasta, 1]] } })
}

/// Mapa `nombre → valor` para un enlace `$color.x.{campo}`.
pub(super) fn mapa(pares: &[(&str, String)]) -> Value {
    Value::Object(
        pares
            .iter()
            .map(|(k, v)| ((*k).to_owned(), Value::String(v.clone())))
            .collect::<Map<_, _>>(),
    )
}

/// Diseño del Relative para estos ajustes a `zoom` veces su tamaño natural.
pub fn diseno(a: &Ajustes, zoom: f32) -> Diseno {
    if a.aspecto == Look::Eficiencia {
        return eficiencia::diseno(a, zoom);
    }
    let o = Obra {
        t: Tokens(estilos()),
        a,
        z: zoom,
    };
    let (colocadas, ancho) = columnas(&o.t, a);
    let margen_y = o.var("padding_y");
    let radio = o.var("radius");

    let mut hijos = vec![franja(&o, ancho), cabecera(&o, ancho)];
    if a.tira {
        hijos.push(tira(&o, ancho));
    }
    hijos.push(filas(&o, &colocadas, ancho));
    hijos.push(fantasmas(&o, ancho));
    hijos.push(pie(&o, ancho));
    hijos.push(o.seccion(
        "pausa",
        0.0,
        Some(("pausa", PAUSA)),
        &[texto(
            "pausa_texto",
            "{pausa_texto}",
            con(
                o.en(o.var("padding_x"), 0.0, ancho - 2.0 * o.var("padding_x"), PAUSA - 4.0),
                json!({ "tipo": o.fuente("Inter", 600, 11.0, 0.02, PAUSA - 4.0), "color": "#ffffff" }),
            ),
        )],
    ));
    hijos.push(o.seccion("base", margen_y + 1.0, None, &[]));

    let borde_acento = o.var("border_accent");
    let borde = if borde_acento > 0.0 {
        alfa(&o.acento(), borde_acento)
    } else {
        o.var_c("border")
    };
    let mut raiz = json!({
        "tipo": "caja",
        "id": "panel",
        "estilo": {
            "ancho": o.px(ancho),
            "direccion": "columna",
            "fondo": lineal(180.0, &o.var_c("top"), &o.var_c("bottom")),
            "borde": { "ancho": o.px(1.0), "color": borde },
            "radio": o.px(radio),
        },
        "hijos": hijos,
    });
    if o.var("shadow_alpha") > 0.0 {
        raiz["estilo"]["sombra"] = json!({ "sombra": {
            "color": alfa(&o.c("shadow"), o.var("shadow_alpha")),
            "desenfoque": o.px(o.var("shadow_blur")),
            "x": 0,
            "y": o.px(o.var("shadow_y")),
        }});
    }
    let receta = json!({
        "receta": 1,
        "tipo": "overlay",
        "nombre": "relativo",
        "modelo": "relativo/1",
        "visible": "!en_garaje",
        "entrada": { "desde": { "opacidad": 0, "y": -8 }, "transicion": "$mov.aparecer" },
        "salida": { "hacia": { "opacidad": 0, "y": -8 }, "transicion": "$mov.desaparecer" },
        "raiz": raiz,
    });
    let mut receta = receta;
    let mut sistema = sistema(&o);
    Tokenizador::default().recorrer(&mut receta, &mut sistema);
    Diseno {
        receta: receta.to_string(),
        sistema: sistema.to_string(),
        contrato: include_str!("relativo.modelo.json"),
    }
}

/// El motor solo admite tokens en la receta: cada medida, color, tipografía y
/// sombra literal pasa al sistema con un nombre y se sustituye por él.
#[derive(Default)]
pub(super) struct Tokenizador {
    nombres: std::collections::HashMap<(&'static str, String), String>,
}

impl Tokenizador {
    fn token(&mut self, espacio: &'static str, v: &mut Value, sistema: &mut Value) {
        let literal = match v {
            Value::Number(n) => n.as_f64() != Some(0.0),
            Value::String(s) => !s.starts_with('$') && !s.contains('{') && s.starts_with('#'),
            Value::Object(_) => true,
            _ => false,
        };
        if !literal {
            return;
        }
        let siguiente = self.nombres.len();
        let nombre = self
            .nombres
            .entry((espacio, v.to_string()))
            .or_insert_with(|| {
                let nombre = format!("g{siguiente}");
                sistema[espacio][&nombre] = v.clone();
                nombre
            });
        *v = Value::String(format!("${espacio}.{nombre}"));
    }

    fn estilo(&mut self, estilo: &mut Value, sistema: &mut Value) {
        let Some(estilo) = estilo.as_object_mut() else {
            return;
        };
        for (clave, v) in estilo {
            match clave.as_str() {
                "ancho" | "alto" | "min_ancho" | "max_ancho" | "izquierda" | "arriba"
                | "derecha" | "abajo" | "hueco" => self.token("medida", v, sistema),
                "radio" | "relleno" => match v {
                    Value::Array(lados) => {
                        for lado in lados {
                            self.token("medida", lado, sistema);
                        }
                    }
                    v => self.token("medida", v, sistema),
                },
                "color" => self.token("color", v, sistema),
                "tipo" => self.token("tipo", v, sistema),
                "sombra" => self.token("efecto", v, sistema),
                "borde" => {
                    self.token("medida", &mut v["ancho"], sistema);
                    self.token("color", &mut v["color"], sistema);
                }
                "fondo" => {
                    if let Some(paradas) = v
                        .pointer_mut("/lineal/paradas")
                        .and_then(Value::as_array_mut)
                    {
                        for parada in paradas {
                            self.token("color", &mut parada[0], sistema);
                        }
                    } else {
                        self.token("color", v, sistema);
                    }
                }
                _ => {}
            }
        }
    }

    pub(super) fn recorrer(&mut self, v: &mut Value, sistema: &mut Value) {
        match v {
            Value::Object(o) => {
                for (clave, hijo) in o {
                    if clave == "estilo" {
                        self.estilo(hijo, sistema);
                    } else {
                        self.recorrer(hijo, sistema);
                    }
                }
            }
            Value::Array(a) => {
                for hijo in a {
                    self.recorrer(hijo, sistema);
                }
            }
            _ => {}
        }
    }
}

fn sistema(o: &Obra<'_>) -> Value {
    let nada = "#00000000".to_owned();
    let clases = o.t.v("classes").as_array().cloned().unwrap_or_default();
    let clase = |campo: &str| {
        let mut pares: Vec<(&str, String)> = ["hyper", "lmp", "gt", "otra"]
            .into_iter()
            .map(|nombre| {
                let buscado = if nombre == "otra" { "" } else { nombre };
                let color = clases
                    .iter()
                    .find(|c| c["match"] == buscado)
                    .and_then(|c| c[campo].as_str())
                    .unwrap_or("#00000000");
                (nombre, color.to_owned())
            })
            .collect();
        pares.push(("ninguna", nada.clone()));
        mapa(&pares)
    };
    let r = |n: &str| o.t.c(&format!("relative.{n}"));
    let color = json!({
        "clase": clase("dot"),
        "tinte": clase("tint"),
        "tinta": clase("ink"),
        "vueltas_fondo": mapa(&[
            ("ninguna", nada.clone()),
            ("abajo", r("laps_down_fill")),
            ("arriba", r("laps_up_fill")),
        ]),
        "vueltas_texto": mapa(&[
            ("ninguna", nada.clone()),
            ("abajo", r("laps_down_text")),
            ("arriba", r("laps_up_text")),
        ]),
        "rating_fondo": mapa(&[
            ("ninguno", nada.clone()),
            ("platino", r("platinum_fill")),
            ("oro", r("gold_fill")),
            ("plata", r("silver_fill")),
            ("bronce", r("bronze_fill")),
        ]),
        "rating_texto": mapa(&[
            ("ninguno", o.c("even")),
            ("platino", r("platinum_text")),
            ("oro", r("gold_text")),
            ("plata", r("silver_text")),
            ("bronce", r("bronze_text")),
        ]),
        "tendencia": mapa(&[
            ("ninguna", nada.clone()),
            ("buena", o.c("gain")),
            ("mala", o.c("loss")),
        ]),
        "gap": mapa(&[
            ("normal", o.c("value")),
            ("propio", o.c("text")),
            ("congelado", o.c("frozen")),
        ]),
        "aviso_fondo": mapa(&[
            ("ninguno", nada.clone()),
            ("fcy", o.c("fcy_fill")),
            ("amarilla", o.c("yellow_fill")),
            ("boxes", o.c("stops_fill")),
        ]),
        "aviso_texto": mapa(&[
            ("ninguno", nada.clone()),
            ("fcy", o.c("fcy_text")),
            ("amarilla", o.c("yellow_text")),
            ("boxes", o.c("text")),
        ]),
        "aviso_linea": mapa(&[
            ("ninguno", nada.clone()),
            ("fcy", nada.clone()),
            ("amarilla", o.c("yellow_line")),
            ("boxes", o.c("line")),
        ]),
    });
    let ms = |n: &str| f64::from(o.n(n));
    json!({
        "sistema": 1,
        "nombre": "vantare",
        "fuentes": ["Inter", "Rajdhani", "Space Mono"],
        "color": color,
        "medida": {},
        "tipo": {},
        "efecto": {},
        "mov": {
            "aparecer": { "duracion": 260, "curva": [0.16, 1, 0.3, 1] },
            "desaparecer": { "duracion": 200, "curva": [0.4, 0, 1, 1] },
            "desliza": { "duracion": ms("motion.reorder_ms"), "curva": [0.2, 0.65, 0.3, 1] },
            "fila": { "duracion": ms("motion.fade_ms"), "curva": "salida" },
            "resalte": { "duracion": 600, "curva": "entrada-salida" },
            "cambio_sistema": { "duracion": 300, "curva": "entrada-salida" },
        },
    })
}

/// Franja de aviso (`Kit::band`); sin aviso solo queda el margen superior.
fn franja(o: &Obra<'_>, ancho: f32) -> Value {
    let alto = o.g("banner_height");
    let margen = o.var("padding_x");
    let radio = o.px((o.var("radius") - 1.0).max(0.0));
    let titulo = o.fuente(
        "Rajdhani",
        600,
        o.n("fonts.banner"),
        o.n("fonts.banner_tracking"),
        alto,
    );
    let color = "$color.aviso_texto.{aviso}";
    let banda = json!({
        "tipo": "caja",
        "id": "banda",
        "visible": "aviso_visible",
        "estilo": con(o.en(0.0, 0.0, ancho, alto), json!({
            "fondo": "$color.aviso_fondo.{aviso}",
            "radio": [radio, radio, 0, 0],
        })),
        "hijos": [
            caja("banda_linea", con(o.en(0.0, alto - 1.0, ancho, 1.0), json!({
                "fondo": "$color.aviso_linea.{aviso}",
            }))),
            texto("banda_titulo", "{aviso_texto}", con(o.en(margen, 1.0, ancho - 2.0 * margen, alto), json!({
                "tipo": titulo, "color": color,
            }))),
            texto("banda_derecha", "{aviso_derecha}", con(o.en(margen, 0.0, ancho - 2.0 * margen, alto), json!({
                "tipo": o.mono(o.n("fonts.mono_small"), alto), "color": color, "alinear_texto": "fin",
            }))),
        ],
    });
    o.seccion(
        "franja",
        o.var("padding_y") + 1.0,
        Some(("aviso_visible", 1.0 + alto + o.g("banner_gap"))),
        &[banda],
    )
}

fn cabecera(o: &Obra<'_>, ancho: f32) -> Value {
    let alto_total = o.var("header_height");
    let margen = o.var("padding_x");
    let tamano = o.var("header_size");
    let interletra = o.var("header_tracking");
    let display = o.t.v(&format!("{}.header_display", variante(o.a))) == &Value::Bool(true);
    let raya = o.var("header_rule");
    let h = alto_total - if raya > 0.0 { 6.0 } else { 0.0 };
    let fuente = if display {
        o.display(tamano, interletra, h)
    } else {
        o.fuente("Inter", 400, tamano, interletra, h)
    };
    let color = o.var_c("header_color");
    let interior = ancho - 2.0 * margen;
    let contexto = texto(
        "contexto",
        "{contexto}",
        json!({ "tipo": fuente.clone(), "color": color }),
    );
    let mut derecha = vec![contexto];
    if o.a.marca {
        // La marca ocupa lo que mide «VANTARE», como `Kit::brand`.
        let alto = o.n("brand.symbol_height");
        derecha.push(json!({
            "tipo": "caja", "id": "marca_grupo",
            "estilo": { "direccion": "fila", "alinear": "centro", "hueco": o.px(o.n("brand.gap")) },
            "hijos": [
                {
                    "tipo": "trazo", "id": "marca_simbolo",
                    // `mark.svg`: M9 51 32 10l23 41H42L32 32 22 51Z.
                    "puntos": [[0.0, 1.0], [0.5, 0.0], [1.0, 1.0],
                               [33.0 / 46.0, 1.0], [0.5, 22.0 / 41.0], [13.0 / 46.0, 1.0]],
                    "estilo": {
                        "ancho": o.px(alto * 46.0 / 41.0), "alto": o.px(alto),
                        "fondo": o.t.c("brand.symbol"),
                    },
                },
                texto("marca", "VANTARE", json!({
                    "relleno": [o.px(2.0), 0, 0, 0],
                    "tipo": o.display(o.n("brand.size"), o.n("brand.tracking"), h), "color": color,
                })),
            ],
        }));
    }
    let mut hijos = vec![
        texto(
            "titulo",
            "{titulo}",
            con(
                o.en(margen, 0.0, interior, h),
                json!({ "tipo": fuente, "color": color }),
            ),
        ),
        json!({
            "tipo": "caja", "id": "cabecera_derecha",
            "estilo": con(o.en(margen, 0.0, interior, h), json!({
                "direccion": "fila", "justificar": "fin", "alinear": "centro",
                "hueco": o.px(o.n("brand.margin")),
            })),
            "hijos": derecha,
        }),
    ];
    if raya > 0.0 {
        hijos.push(caja(
            "cabecera_raya",
            con(
                o.en(margen, alto_total - 1.0, ancho - 2.0 * margen, 1.0),
                json!({ "fondo": alfa(&o.acento(), raya) }),
            ),
        ));
    }
    o.seccion("cabecera", alto_total + o.var("header_gap"), None, &hijos)
}

fn tira(o: &Obra<'_>, ancho: f32) -> Value {
    let r = |n: &str| o.t.c(&format!("relative.{n}"));
    let margen = o.var("padding_x");
    let letra = o.mono(o.n("relative.strip_label"), 11.0);
    let lado = o.n("relative.strip_me");
    let punto = o.n("relative.strip_dot");
    let punto_base = con(
        o.en((lado - punto) / 2.0, (lado - punto) / 2.0, punto, punto),
        json!({ "radio": o.px(punto / 2.0), "fondo": "$color.clase.{punto.clase}" }),
    );
    let regla = visible(
        json!({
            "tipo": "caja",
            "id": "regla",
            "estilo": o.en(0.0, 0.0, ancho, o.n("relative.strip_height")),
            "hijos": [
                caja("regla_linea", con(o.en(margen, 10.0, ancho - 2.0 * margen, 2.0), json!({ "fondo": r("strip_line") }))),
                caja("regla_marca", con(o.en(ancho / 2.0, 4.0, 1.0, 14.0), json!({ "fondo": r("strip_tick") }))),
                texto("regla_menos", "−10 s", con(o.en(margen, 17.0, 50.0, 11.0), json!({ "tipo": letra, "color": r("strip_text") }))),
                texto("regla_mas", "+10 s", con(o.en(ancho - margen - 50.0, 17.0, 50.0, 11.0), json!({ "tipo": letra, "color": r("strip_text"), "alinear_texto": "fin" }))),
            ],
        }),
        "!esperando",
    );
    let puntos = json!({
        "tipo": "lista",
        "id": "puntos",
        "de": "puntos",
        "como": "punto",
        "clave": "id",
        "estilo": o.en(0.0, 11.0 - lado / 2.0, 0.0, lado),
        "entrada": { "desde": { "opacidad": 0 }, "transicion": "$mov.fila" },
        "salida": { "hacia": { "opacidad": 0 }, "transicion": "$mov.fila" },
        "plantilla": {
            "tipo": "caja",
            "id": "punto_caja",
            "estilo": con(o.en(0.0, 0.0, lado, lado), json!({ "x": "{punto.x}" })),
            "transiciones": { "x": "$mov.desliza" },
            "hijos": [{
                "tipo": "caja",
                "id": "punto",
                "estilo": punto_base,
                "estados": [{ "cuando": "punto.jugador", "estilo": {
                    "izquierda": 0, "arriba": 0, "ancho": o.px(lado), "alto": o.px(lado),
                    "radio": o.px(lado / 2.0), "fondo": o.acento(),
                    "borde": { "ancho": o.px(2.0), "color": "#ffffff" },
                }}],
            }],
        },
    });
    o.seccion(
        "tira",
        o.n("relative.strip_height") + o.n("relative.strip_gap"),
        None,
        &[regla, puntos],
    )
}

/// Fondos de fila (`Kit::highlight`): ninguno, jugador, pulso de tráfico y
/// destellos. El primero es el de reposo.
fn resaltes(o: &Obra<'_>) -> Vec<(&'static str, Value)> {
    let vertical = o.t.v(&format!("{}.player_vertical", variante(o.a))) == &Value::Bool(true);
    let propio = if o.var("player_white") > 0.0 {
        "#ffffff".to_owned()
    } else {
        o.acento()
    };
    let destello = o.n("motion.flash_boost");
    [
        ("ninguno", propio.clone(), 0.0),
        ("jugador", propio, 1.0),
        ("trafico", o.c("flash_loss"), o.n("relative.pulse_alpha")),
        ("gana", o.c("flash_gain"), destello),
        ("pierde", o.c("flash_loss"), destello),
        ("boxes", o.c("box_fill"), destello),
    ]
    .into_iter()
    .map(|(nombre, color, fuerza)| {
        let angulo = if vertical { 180.0 } else { 90.0 };
        let desde = alfa(&color, o.var("player_from") * fuerza);
        let hasta = alfa(&color, o.var("player_to") * fuerza);
        (nombre, lineal(angulo, &desde, &hasta))
    })
    .collect()
}

fn filas(o: &Obra<'_>, colocadas: &[(Columna, f32, f32)], ancho: f32) -> Value {
    let alto = o.g("row_height");
    let margen = o.var("padding_x");
    let sangria = margen - o.g("player_bleed");
    let punto = o.g("class_dot");
    let cuadrado = o.t.v(&format!("{}.square_dots", variante(o.a))) == &Value::Bool(true);
    let pastilla = o.g("pill_height");
    let y_pastilla = (alto - pastilla) / 2.0;
    let padding = o.g("pill_padding");
    let estilo_pildora = |x, w| {
        json!({
            "posicion": "absoluta", "izquierda": o.px(x), "arriba": o.px(y_pastilla),
            "max_ancho": o.px(w), "alto": o.px(pastilla), "relleno": [0, o.px(padding)],
            "tipo": o.pildora(), "radio": o.px(o.g("chip_radius")), "alinear_texto": "centro",
        })
    };
    let radio_chip = o.px(o.g("chip_radius"));
    let muted = o.c("muted");

    let fondos = resaltes(o);
    let mut celdas = vec![
        json!({
            "tipo": "caja",
            "id": "resalte",
            "estilo": con(o.en(sangria, 0.0, ancho - 2.0 * sangria, alto), json!({
                "radio": o.px(o.var("player_radius")),
                "fondo": fondos[0].1.clone(),
            })),
            "transiciones": { "fondo": "$mov.resalte" },
            "estados": fondos[1..]
                .iter()
                .map(|(nombre, fondo)| json!({
                    "cuando": format!("fila.resalte={nombre}"),
                    "estilo": { "fondo": fondo },
                }))
                .collect::<Vec<_>>(),
        }),
        caja(
            "clase",
            con(
                // Como el pintor actual, el punto cae en píxel entero.
                o.en(
                    margen,
                    (o.px((alto - punto) / 2.0)).round() / o.z,
                    punto,
                    punto,
                ),
                json!({
                    "radio": o.px(if cuadrado { 1.0 } else { punto / 2.0 }),
                    "fondo": "$color.clase.{fila.clase}",
                }),
            ),
        ),
    ];
    for &(columna, x, w) in colocadas {
        // Las cifras alineadas a la derecha pueden crecer hacia el hueco.
        let cifras = |id: &str, campo: &str, fuente: Value, color: &str, dy: f32| {
            texto(
                id,
                campo,
                con(
                    o.en(x - 8.0, dy, w + 8.0, alto),
                    json!({ "tipo": fuente, "color": color, "alinear_texto": "fin" }),
                ),
            )
        };
        match columna {
            Columna::Posicion => celdas.push(cifras(
                "posicion",
                "{fila.posicion}",
                o.display(o.n("relative.position_size"), 0.0, alto),
                &muted,
                o.n("fonts.display_baseline"),
            )),
            Columna::Gap => celdas.push(cifras(
                "gap",
                "{fila.gap}",
                o.mono(o.n("fonts.mono"), alto),
                "$color.gap.{fila.gap_tono}",
                0.0,
            )),
            Columna::Seguridad => celdas.push(cifras(
                "seguridad",
                "{fila.seguridad}",
                o.mono(o.n("fonts.mono"), alto),
                &muted,
                0.0,
            )),
            Columna::Tendencia => celdas.push(cifras(
                "tendencia",
                "{fila.tendencia}",
                o.mono(o.n("fonts.mono"), alto),
                "$color.tendencia.{fila.tendencia_tipo}",
                0.0,
            )),
            Columna::Dorsal => celdas.push(texto(
                "dorsal",
                "{fila.dorsal}",
                con(
                    o.en(
                        x,
                        (alto - o.g("number_height")) / 2.0,
                        w,
                        o.g("number_height"),
                    ),
                    json!({
                        "tipo": o.mono(o.n("fonts.mono_small"), o.g("number_height")),
                        "color": "$color.tinta.{fila.clase}",
                        "fondo": "$color.tinte.{fila.clase}",
                        "radio": radio_chip,
                        "alinear_texto": "centro",
                    }),
                ),
            )),
            Columna::Vueltas => celdas.push(texto(
                "vueltas",
                "{fila.vueltas}",
                con(
                    estilo_pildora(x, w),
                    json!({
                        "color": "$color.vueltas_texto.{fila.vueltas_tipo}",
                        "fondo": "$color.vueltas_fondo.{fila.vueltas_tipo}",
                    }),
                ),
            )),
            Columna::Valoracion => celdas.push(texto(
                "rating",
                "{fila.rating_texto}",
                con(
                    estilo_pildora(x, w + o.g("cell_gap")),
                    json!({
                        "color": "$color.rating_texto.{fila.rating}",
                        "fondo": "$color.rating_fondo.{fila.rating}",
                    }),
                ),
            )),
            Columna::Piloto => {
                let nombre = json!({
                    "tipo": "caja",
                    "id": "nombre",
                    "estilo": json!({ "direccion": "fila", "alinear": "centro", "crecer": 1, "min_ancho": 0 }),
                    "estados": [{ "cuando": "fila.boxes", "estilo": { "relleno": [0, o.px(o.g("cell_gap")), 0, 0] } }],
                    "hijos": [
                        texto("piloto", "{fila.piloto}", json!({
                            "tipo": o.cuerpo(o.n("fonts.body"), alto), "color": o.c("text"),
                        })),
                        texto("detalle", "{fila.detalle}", json!({
                            "tipo": o.cuerpo(o.n("fonts.small"), alto), "color": muted, "encoger": 1,
                        })),
                    ],
                });
                let mut box_ = texto(
                    "box",
                    "{fila.box}",
                    json!({
                        "alto": o.px(pastilla), "encoger": 0,
                        "tipo": o.pildora(), "color": o.c("box_text"),
                        "radio": radio_chip, "alinear_texto": "centro",
                    }),
                );
                box_["estados"] = json!([{ "cuando": "fila.boxes", "estilo": {
                    "fondo": o.c("box_fill"), "relleno": [0, o.px(padding)],
                }}]);
                celdas.push(json!({
                    "tipo": "caja", "id": "columna_piloto",
                    "estilo": con(o.en(x, 0.0, w, alto), json!({ "direccion": "fila", "alinear": "centro" })),
                    "hijos": [nombre, box_],
                }));
            }
        }
    }
    json!({
        "tipo": "lista",
        "id": "filas",
        "de": "filas",
        "como": "fila",
        "clave": "id",
        "movimiento": "$mov.desliza",
        "entrada": { "desde": { "opacidad": 0 }, "transicion": "$mov.fila" },
        "salida": { "hacia": { "opacidad": 0 }, "transicion": "$mov.fila" },
        "plantilla": {
            "tipo": "caja",
            "id": "fila",
            "capa": true,
            "estilo": { "ancho": o.px(ancho), "alto": o.px(alto) },
            "hijos": celdas,
        },
    })
}

/// Filas fantasma mientras se espera (`Kit::skeleton`).
fn fantasmas(o: &Obra<'_>, ancho: f32) -> Value {
    let alto = o.g("row_height");
    let margen = o.var("padding_x");
    let barra = o.g("skeleton_bar");
    let punto = o.g("class_dot");
    let color = o.c("skeleton");
    let yo = o.a.contenido.range_ahead;
    let propio = if o.var("player_white") > 0.0 {
        "#ffffff".to_owned()
    } else {
        o.acento()
    };
    let sangria = margen - o.g("player_bleed");
    let mut hijos = vec![caja(
        "esqueleto_yo",
        con(
            o.en(sangria, yo as f32 * alto, ancho - 2.0 * sangria, alto),
            json!({
                "radio": o.px(o.var("player_radius")),
                "fondo": lineal(
                    90.0,
                    &alfa(&propio, o.var("player_from") * 0.6),
                    &alfa(&propio, o.var("player_to") * 0.6),
                ),
            }),
        ),
    )];
    for i in 0..o.a.huecos() {
        let y = i as f32 * alto;
        let arriba = y + (alto - barra) / 2.0;
        let relleno = |x: f32, y: f32, w: f32, h: f32, radio: f32| {
            con(
                o.en(x, y, w, h),
                json!({ "fondo": color, "radio": o.px(radio) }),
            )
        };
        let mut x = margen;
        hijos.push(caja(
            &format!("e{i}a"),
            relleno(x, arriba, 16.0, barra, 2.0),
        ));
        x += 16.0 + o.g("cell_gap");
        hijos.push(caja(
            &format!("e{i}b"),
            relleno(x, y + (alto - punto) / 2.0, punto, punto, punto / 2.0),
        ));
        x += punto + o.g("cell_gap");
        let nombre = 110.0 + ((i * 37) % 70) as f32;
        hijos.push(caja(
            &format!("e{i}c"),
            relleno(x, arriba, nombre, barra, 2.0),
        ));
        hijos.push(caja(
            &format!("e{i}d"),
            relleno(ancho - margen - 48.0, arriba, 48.0, barra, 2.0),
        ));
    }
    let grupo = visible(
        json!({
            "tipo": "caja",
            "id": "fantasmas_grupo",
            "estilo": o.en(0.0, 0.0, ancho, o.a.huecos() as f32 * alto),
            "hijos": hijos,
        }),
        "esperando",
    );
    o.seccion(
        "fantasmas",
        0.0,
        Some(("esperando", o.a.huecos() as f32 * alto)),
        &[grupo],
    )
}

fn pie(o: &Obra<'_>, ancho: f32) -> Value {
    let margen = o.var("padding_x");
    let hueco = o.g("footer_gap");
    let h = o.g("footer_height");
    let letra = o.cuerpo(o.n("fonts.header"), h);
    let muted = o.c("muted");
    let y = hueco + 1.0 + hueco;
    let interior = ancho - 2.0 * margen;
    let izquierda = |id: &str, campo: &str, x: f32| {
        texto(
            id,
            campo,
            con(
                o.en(x, y, ancho - margen - x, h),
                json!({ "tipo": letra, "color": muted }),
            ),
        )
    };
    let derecha = |id: &str, campo: &str| {
        texto(
            id,
            campo,
            con(
                o.en(margen, y, interior, h),
                json!({ "tipo": letra, "color": muted, "alinear_texto": "fin" }),
            ),
        )
    };
    let variante_pie = |nombre: &str, hijos: Vec<Value>| {
        visible(
            json!({
                "tipo": "caja",
                "id": format!("pie_{nombre}"),
                "estilo": o.en(0.0, 0.0, ancho, y + h),
                "hijos": hijos,
            }),
            &format!("pie={nombre}"),
        )
    };
    let es = o.a.prefs.language == vantare_domain::format::Language::Es;
    let punto = o.g("pulse");
    let pastilla = o.g("pill_height");
    let leyenda_pildora = |id: &str, contenido: &str, cual: &str| {
        texto(
            id,
            contenido,
            json!({
                "relleno": [0, o.px(o.g("pill_padding"))], "alto": o.px(pastilla), "encoger": 0,
                "tipo": o.pildora(), "radio": o.px(o.g("chip_radius")), "alinear_texto": "centro",
                "fondo": o.t.c(&format!("relative.laps_{cual}_fill")),
                "color": o.t.c(&format!("relative.laps_{cual}_text")),
            }),
        )
    };
    let leyenda_texto = |id: &str, contenido: &str| {
        texto(
            id,
            contenido,
            json!({ "tipo": letra, "color": muted, "encoger": 0 }),
        )
    };
    let leyenda = json!({
        "tipo": "caja",
        "id": "leyenda_derecha",
        "estilo": con(o.en(margen, y, interior, h), json!({
            "direccion": "fila", "justificar": "fin", "alinear": "centro", "hueco": o.px(6.0),
        })),
        "hijos": [
            leyenda_pildora("menos", if es { "−V" } else { "−L" }, "down"),
            leyenda_texto("doblado", if es { "doblado" } else { "lapped" }),
            leyenda_pildora("mas", if es { "+V" } else { "+L" }, "up"),
            leyenda_texto("te_dobla", if es { "te dobla" } else { "laps you" }),
        ],
    });
    let variantes = vec![
        variante_pie(
            "espera",
            vec![
                caja(
                    "latido",
                    con(
                        o.en(margen, y + (h - punto) / 2.0, punto, punto),
                        json!({ "radio": o.px(punto / 2.0), "fondo": o.c("pulse") }),
                    ),
                ),
                izquierda(
                    "espera_texto",
                    "{pie_sesion}",
                    margen + punto + o.g("cell_gap"),
                ),
            ],
        ),
        variante_pie(
            "sesion",
            vec![izquierda("sesion_texto", "{pie_sesion}", margen)],
        ),
        variante_pie(
            "trafico",
            vec![
                json!({
                    "tipo": "caja", "id": "trafico_linea",
                    "estilo": con(o.en(margen, y, interior, h), json!({ "direccion": "fila" })),
                    "hijos": [
                        // La flecha ocupa su propio ancho, como el «▲ » actual.
                        texto("flecha", "▲ ", json!({ "tipo": letra, "color": o.c("loss"), "encoger": 0 })),
                        texto("trafico_texto", "{pie_trafico}", json!({ "tipo": letra, "color": muted })),
                    ],
                }),
                derecha(
                    "trafico_consejo",
                    if es {
                        "deja hueco en la curva"
                    } else {
                        "leave room in the corner"
                    },
                ),
            ],
        ),
        variante_pie(
            "boxes",
            vec![
                izquierda("salida", "{pie_salida}", margen),
                derecha("perdida", "{pie_perdida}"),
            ],
        ),
        variante_pie(
            "leyenda",
            vec![
                izquierda(
                    "leyenda_texto",
                    if es {
                        "▲▼ s/vuelta recortados"
                    } else {
                        "▲▼ s/lap gained"
                    },
                    margen,
                ),
                leyenda,
            ],
        ),
    ];
    let linea = visible(
        caja(
            "pie_linea",
            con(
                o.en(margen, hueco, interior, 1.0),
                json!({ "fondo": o.c("line") }),
            ),
        ),
        "pie_visible",
    );
    let mut hijos = vec![linea];
    hijos.extend(variantes);
    o.seccion("pie", 0.0, Some(("pie_visible", y + h)), &hijos)
}
