//! Constructor de recetas: los tokens de `native/ui/styles/vantare.json`, las
//! medidas ya multiplicadas por el zoom y los nodos sueltos.
use serde_json::{Map, Value, json};
use vantare_domain::widget_settings::look::{Accent, Tone};

use crate::receta::{self, Carga};

const ESTILOS: &str = include_str!("../../../ui/styles/vantare.json");
/// `PAUSE_BANNER_HEIGHT` de `ui/src/app.rs`.
pub const PAUSA: f32 = 22.0;

/// El estilo es fijo: se lee una vez (se consulta varias veces por foto).
fn estilos() -> &'static Value {
    static LEIDO: std::sync::OnceLock<Value> = std::sync::OnceLock::new();
    LEIDO.get_or_init(|| serde_json::from_str(ESTILOS).unwrap_or(Value::Null))
}

/// `#rrggbb[aa]` con otra opacidad.
pub fn alfa(color: &str, opacidad: f32) -> String {
    format!(
        "{}{:02x}",
        &color[..7],
        (opacidad.clamp(0.0, 1.0) * 255.0).round() as u8
    )
}

/// Receta, sistema y contrato de un widget, sin validar todavía.
pub struct Diseno {
    pub receta: String,
    pub sistema: String,
    pub contrato: &'static str,
}

impl Diseno {
    /// Pasa los literales de la receta a tokens del sistema y lo cierra.
    pub fn cerrar(mut receta: Value, mut sistema: Value, contrato: &'static str) -> Self {
        Tokenizador::default().recorrer(&mut receta, &mut sistema);
        Self {
            receta: receta.to_string(),
            sistema: sistema.to_string(),
            contrato,
        }
    }

    /// Lo valida. `nombre` sale en los errores; `recursos`, las imágenes embebidas.
    pub fn cargar(&self, nombre: &str, recursos: &[(&str, &[u8])]) -> Result<Carga, String> {
        receta::cargar_con_recursos(
            (&format!("{nombre}.receta.json"), &self.receta),
            (&format!("{nombre}.sistema.json"), &self.sistema),
            (&format!("{nombre}.modelo.json"), self.contrato),
            &["Inter", "Rajdhani", "Space Mono"],
            recursos,
        )
        .map_err(|errores| {
            let errores: Vec<_> = errores.iter().map(ToString::to_string).collect();
            errores.join("\n")
        })
    }
}

/// Bordes a píxel entero, mitades hacia arriba: `efficiency::rect`.
pub fn ajustado(v: f32, zoom: f32) -> f32 {
    (v * zoom + 0.5).floor()
}

/// Un diseño Vantare en marcha: tono, acento y zoom del usuario. Las medidas
/// que se le dan son naturales; las que devuelve en los nodos, con zoom.
#[derive(Clone, Copy)]
pub struct Obra {
    variante: &'static str,
    acento: &'static str,
    pub zoom: f32,
}

impl Obra {
    pub fn nueva(tono: Tone, acento: Accent, zoom: f32) -> Self {
        Self {
            variante: match tono {
                Tone::Neo => "styles.neo",
                Tone::Neutro => "styles.neutro",
            },
            acento: match acento {
                Accent::Red => "accents.red",
                Accent::Amber => "accents.amber",
                Accent::Green => "accents.green",
                Accent::White => "accents.white",
            },
            zoom,
        }
    }
    pub fn px(&self, v: f32) -> f32 {
        v * self.zoom
    }
    /// Cualquier token: `valor("relative.col_gap")`.
    pub fn valor(&self, ruta: &str) -> &'static Value {
        ruta.split('.').fold(estilos(), |v, p| &v[p])
    }
    pub fn n(&self, ruta: &str) -> f32 {
        self.valor(ruta).as_f64().unwrap_or(0.0) as f32
    }
    pub fn color(&self, ruta: &str) -> String {
        self.valor(ruta).as_str().unwrap_or("#00000000").to_owned()
    }
    /// De `geometry`.
    pub fn g(&self, nombre: &str) -> f32 {
        self.n(&format!("geometry.{nombre}"))
    }
    /// De `colors`.
    pub fn c(&self, nombre: &str) -> String {
        self.color(&format!("colors.{nombre}"))
    }
    /// Del tono elegido.
    pub fn var(&self, nombre: &str) -> f32 {
        self.n(&format!("{}.{nombre}", self.variante))
    }
    pub fn var_c(&self, nombre: &str) -> String {
        self.color(&format!("{}.{nombre}", self.variante))
    }
    pub fn var_si(&self, nombre: &str) -> bool {
        self.valor(&format!("{}.{nombre}", self.variante)) == &Value::Bool(true)
    }
    pub fn acento(&self) -> String {
        self.color(self.acento)
    }
    /// El color de la fila del jugador.
    pub fn propio(&self) -> String {
        if self.var("player_white") > 0.0 {
            "#ffffff".to_owned()
        } else {
            self.acento()
        }
    }
    pub fn fuente(
        &self,
        familia: &str,
        peso: u16,
        tamano: f32,
        interletra: f32,
        linea: f32,
    ) -> Value {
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
    pub fn cuerpo(&self, tamano: f32, linea: f32) -> Value {
        self.fuente("Inter", 400, tamano, 0.0, linea)
    }
    pub fn mono(&self, tamano: f32, linea: f32) -> Value {
        self.fuente("Space Mono", 400, tamano, 0.0, linea)
    }
    pub fn display(&self, tamano: f32, interletra: f32, linea: f32) -> Value {
        self.fuente("Rajdhani", 600, tamano, interletra, linea)
    }
    pub fn pildora(&self) -> Value {
        self.fuente(
            "Inter",
            self.n("fonts.pill_weight") as u16,
            self.n("fonts.pill"),
            self.n("fonts.pill_tracking"),
            self.g("pill_height"),
        )
    }
    /// Caja absoluta.
    pub fn en(&self, x: f32, y: f32, ancho: f32, alto: f32) -> Value {
        json!({
            "posicion": "absoluta",
            "izquierda": self.px(x),
            "arriba": self.px(y),
            "ancho": self.px(ancho),
            "alto": self.px(alto),
        })
    }
    /// Caja absoluta con fondo y los bordes a píxel entero, mitades hacia arriba:
    /// `efficiency::rect` del programa actual.
    pub fn cuadro(
        &self,
        [x, y, ancho, alto]: [f32; 4],
        radio: f32,
        fondo: impl serde::Serialize,
    ) -> Value {
        let px = |v: f32| ajustado(v, self.zoom);
        json!({
            "posicion": "absoluta", "izquierda": px(x), "arriba": px(y),
            "ancho": px(x + ancho) - px(x), "alto": px(y + alto) - px(y),
            "radio": self.px(radio), "fondo": fondo,
        })
    }
    /// Sección de la columna principal; con `cuando` pasa a medir `otro`.
    pub fn seccion(
        &self,
        id: &str,
        alto: f32,
        cambio: Option<(&str, f32)>,
        hijos: &[Value],
    ) -> Value {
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

pub fn caja(id: &str, estilo: Value) -> Value {
    let mut nodo = json!({ "tipo": "caja", "id": id });
    nodo["estilo"] = estilo;
    nodo
}

pub fn texto(id: &str, contenido: &str, estilo: Value) -> Value {
    let mut nodo = json!({ "tipo": "texto", "id": id, "texto": contenido });
    nodo["estilo"] = estilo;
    nodo
}

pub fn con(mut base: Value, mas: Value) -> Value {
    if let (Some(base), Value::Object(mas)) = (base.as_object_mut(), mas) {
        base.extend(mas);
    }
    base
}

pub fn visible(mut nodo: Value, cuando: &str) -> Value {
    nodo["visible"] = json!(cuando);
    nodo
}

/// Un aviso partido por palabras: a ojo, `caben` letras en cada línea, porque el
/// widget no puede medir. Lo que no quepa sigue en la última: comprueba en una
/// prueba que tus avisos caben.
pub fn lineas(texto: &str, caben: usize, cuantas: usize) -> Vec<String> {
    let mut salida: Vec<String> = Vec::new();
    for palabra in texto.split_whitespace() {
        let llenas = salida.len();
        match salida.last_mut() {
            Some(l)
                if llenas == cuantas
                    || l.chars().count() + 1 + palabra.chars().count() <= caben =>
            {
                l.push(' ');
                l.push_str(palabra);
            }
            _ => salida.push(palabra.to_owned()),
        }
    }
    salida
}

/// Las mismas líneas, para una lista `{id, texto}`.
pub fn partir(texto: &str, caben: usize, cuantas: usize) -> Value {
    lineas(texto, caben, cuantas)
        .iter()
        .enumerate()
        .map(|(i, l)| json!({ "id": i.to_string(), "texto": l }))
        .collect()
}

pub fn lineal(angulo: f32, desde: &str, hasta: &str) -> Value {
    json!({ "lineal": { "angulo": angulo, "paradas": [[desde, 0], [hasta, 1]] } })
}

/// Mapa `nombre → valor` para un enlace `$color.x.{campo}`.
pub fn mapa(pares: &[(&str, String)]) -> Value {
    Value::Object(
        pares
            .iter()
            .map(|(k, v)| ((*k).to_owned(), Value::String(v.clone())))
            .collect::<Map<_, _>>(),
    )
}

/// El motor solo admite tokens en la receta: cada medida, color, tipografía y
/// sombra literal pasa al sistema con un nombre y se sustituye por él.
#[derive(Default)]
struct Tokenizador {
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
                    let paradas = ["lineal", "radial"]
                        .into_iter()
                        .find_map(|k| v.get(k)?.get("paradas")?.as_array().map(|_| k));
                    if let Some(clase) = paradas {
                        for parada in v[clase]["paradas"].as_array_mut().into_iter().flatten() {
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

    fn recorrer(&mut self, v: &mut Value, sistema: &mut Value) {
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
