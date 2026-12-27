//! Las piezas del aspecto Eficiencia que se repiten entre widgets
//! (`native/ui/src/efficiency`). Los campos del modelo se llaman igual en todos.
use serde_json::{Value, json};

use super::obra::{Diseno, PAUSA, caja, con, mapa, texto, visible};

pub const TINTA: &str = "#f5f5f5";
pub const APAGADO: &str = "#b9b9bd";
/// Alto de la banda de cabecera y de los textos del pie.
pub const BANDA: f32 = 36.0;
/// Alto de la línea de estado, cuando la hay.
const ESTADO: f32 = 38.0;

/// Un panel Eficiencia de `ancho` puntos en marcha.
#[derive(Clone, Copy)]
pub struct Obra {
    pub ancho: f32,
    pub zoom: f32,
}

impl Obra {
    pub fn px(&self, v: f32) -> f32 {
        v * self.zoom
    }

    /// Inter tabular; `tracking` es proporcional al tamaño.
    pub fn fuente(&self, peso: u16, tamano: f32, tracking: f32, linea: f32) -> Value {
        json!({
            "familia": "Inter", "peso": peso, "tamano": self.px(tamano),
            "interletra": self.px(tracking * tamano), "interlinea": self.px(linea),
            "tabulares": true, "mayusculas": false,
        })
    }

    /// Caja absoluta.
    pub fn en(&self, x: f32, y: f32, ancho: f32, alto: f32) -> Value {
        json!({
            "posicion": "absoluta", "izquierda": self.px(x), "arriba": self.px(y),
            "ancho": self.px(ancho), "alto": self.px(alto),
        })
    }

    /// Sección de la columna principal; con `cuando` pasa a medir `otro`.
    pub fn seccion(
        &self,
        id: &str,
        alto: f32,
        (cuando, otro): (&str, f32),
        hijos: &[Value],
    ) -> Value {
        json!({
            "tipo": "caja", "id": id, "estilo": { "alto": self.px(alto) },
            "estados": [{ "cuando": cuando, "estilo": { "alto": self.px(otro) } }],
            "hijos": hijos,
        })
    }
}

/// El hueco de la cabecera en la columna: sin `hay_meta`, nada.
pub fn hueco_de_cabecera(o: &Obra) -> Value {
    o.seccion("meta", BANDA, ("!hay_meta", 0.0), &[])
}

/// Pista a la izquierda e insignia a la derecha: `hay_meta`, `pista`,
/// `pista_viejo`, `insignia`, `insignia_viejo`.
pub fn cabecera(o: &Obra, es: bool) -> Value {
    visible(
        json!({
            "tipo": "caja", "id": "cabecera",
            "estilo": o.en(0.0, 0.0, o.ancho, BANDA),
            "hijos": [
                caja("cabecera_raya", con(o.en(0.0, BANDA - 1.0, o.ancho, 1.0), json!({ "fondo": "#f5f5f51a" }))),
                {
                    "tipo": "caja", "id": "pista",
                    "estilo": con(o.en(12.0, 0.0, o.ancho - 140.0, BANDA), json!({ "direccion": "fila", "alinear": "centro", "hueco": o.px(6.0) })),
                    "hijos": [
                        etiqueta(o, "pista_etiqueta", if es { "PISTA" } else { "TRACK" }),
                        {
                            "tipo": "texto", "id": "pista_nombre", "texto": "{pista}",
                            "estilo": { "tipo": o.fuente(650, 14.0, -0.01, BANDA), "color": TINTA, "encoger": 1 },
                            "estados": [{ "cuando": "pista_viejo", "estilo": { "color": "#f5f5f599" } }],
                        },
                    ],
                },
                {
                    "tipo": "texto", "id": "insignia", "texto": "{insignia}",
                    "estilo": con(o.en(o.ancho - 132.0, 0.0, 120.0, BANDA), json!({ "tipo": o.fuente(650, 14.0, -0.01, BANDA), "color": TINTA, "alinear_texto": "fin" })),
                    "estados": [{ "cuando": "insignia_viejo", "estilo": { "color": "#f5f5f599" } }],
                },
            ],
        }),
        "hay_meta",
    )
}

fn etiqueta(o: &Obra, id: &str, contenido: &str) -> Value {
    texto(
        id,
        contenido,
        json!({ "tipo": o.fuente(600, 11.0, 0.1, BANDA), "color": APAGADO, "encoger": 0, "y": o.px(1.0) }),
    )
}

/// La línea amarilla de estado: `hay_estado`, `estado`.
pub fn estado(o: &Obra) -> Value {
    let aviso = texto(
        "estado_texto",
        "{estado}",
        con(
            o.en(12.0, 10.0, o.ancho - 24.0, 18.0),
            json!({ "tipo": o.fuente(700, 12.0, 0.0, 18.0), "color": "#e2c568" }),
        ),
    );
    o.seccion("estado", 0.0, ("hay_estado", ESTADO), &[aviso])
}

/// Un texto en lugar del contenido (`mensaje`), bajo la cabecera si la hay.
pub fn mensaje(o: &Obra) -> Value {
    let mut mensaje = texto(
        "mensaje",
        "{mensaje}",
        con(
            o.en(12.0, BANDA + 9.0, o.ancho - 24.0, 18.0),
            json!({ "tipo": o.fuente(600, 12.0, 0.0, 18.0), "color": APAGADO }),
        ),
    );
    mensaje["estados"] = json!([{ "cuando": "!hay_meta", "estilo": { "arriba": o.px(9.0) } }]);
    mensaje
}

/// La tabla: una fila de `alto` por elemento de `filas` (clave `id`), que se
/// desliza al cambiar de sitio. Las celdas leen `fila.<campo>`.
pub fn filas(o: &Obra, alto: f32, celdas: &[Value]) -> Value {
    json!({
        "tipo": "lista", "id": "filas", "de": "filas", "como": "fila", "clave": "id",
        "movimiento": "$mov.desliza",
        "entrada": { "desde": { "opacidad": 0 }, "transicion": "$mov.fila" },
        "salida": { "hacia": { "opacidad": 0 }, "transicion": "$mov.fila" },
        "plantilla": {
            "tipo": "caja", "id": "fila", "capa": true,
            "estilo": { "ancho": o.px(o.ancho), "alto": o.px(alto) },
            "hijos": celdas,
        },
    })
}

/// Etiqueta (puede ir vacía) y valor en una línea del pie; sin `hay`, no ocupa.
pub fn par(o: &Obra, id: &str, rotulo: &str, campo: &str, hay: &str) -> Value {
    let mut hijos = Vec::new();
    if !rotulo.is_empty() {
        hijos.push(etiqueta(o, &format!("{id}_e"), rotulo));
    }
    hijos.push(texto(
        &format!("{id}_v"),
        &format!("{{{campo}}}"),
        json!({ "tipo": o.fuente(650, 14.0, -0.01, BANDA), "color": TINTA, "encoger": 0 }),
    ));
    json!({
        "tipo": "caja", "id": id,
        "estilo": { "direccion": "fila", "hueco": o.px(6.0), "alto": o.px(BANDA), "encoger": 0 },
        // Sin dato sale del flujo y no deja hueco.
        "estados": [{ "cuando": format!("!{hay}"), "estilo": { "posicion": "absoluta" } }],
        "hijos": hijos,
    })
}

/// Una línea del pie, centrada.
pub fn linea_de_pie(o: &Obra, id: &str, hueco: f32, hijos: &Value) -> Value {
    json!({
        "tipo": "caja", "id": id,
        "estilo": con(o.en(0.0, 0.0, o.ancho, BANDA), json!({ "direccion": "fila", "justificar": "centro", "alinear": "centro", "hueco": o.px(hueco) })),
        "hijos": hijos,
    })
}

/// El panel de `alto` puntos con su brillo, su borde y, debajo, el aviso de
/// pausa (`pausa`, `pausa_texto`).
pub fn panel(o: &Obra, alto: f32, contenido: Vec<Value>) -> Value {
    let brillo = con(
        o.en(0.0, 0.0, o.ancho, alto),
        json!({ "fondo": { "lineal": { "angulo": 120, "paradas": [["#ffffff08", 0], ["#ffffff00", 0.38]] } }, "radio": o.px(6.0) }),
    );
    let mut hijos = vec![caja("brillo", brillo)];
    hijos.extend(contenido);
    // El segundo trazo del borde superior del pintor.
    hijos.push(caja(
        "borde_brillo",
        con(
            o.en(6.0, 0.0, o.ancho - 12.0, 1.0),
            json!({ "fondo": "#ffffff16" }),
        ),
    ));
    let aviso = con(
        o.en(12.0, 3.0, 200.0, 16.0),
        json!({ "tipo": o.fuente(600, 11.0, 0.02, 16.0), "color": "#ffffff" }),
    );
    hijos.push(json!({
        "tipo": "caja", "id": "pausa", "visible": "pausa",
        "estilo": o.en(0.0, alto, o.ancho, PAUSA),
        "hijos": [texto("pausa_texto", "{pausa_texto}", aviso)],
    }));
    json!({
        "tipo": "caja", "id": "panel",
        "estilo": {
            "ancho": o.px(o.ancho), "alto": o.px(alto), "direccion": "columna",
            "fondo": "#101113de",
            "borde": { "ancho": o.px(1.0), "color": "#ffffff16" },
            "radio": o.px(6.0),
        },
        "hijos": hijos,
    })
}

/// Receta y sistema de un widget con este panel. `modelo` es la cabecera de su
/// contrato (`relativo-eficiencia/1`).
pub fn diseno((nombre, modelo): (&str, &str), raiz: &Value, contrato: &'static str) -> Diseno {
    let receta = json!({
        "receta": 1, "tipo": "overlay", "nombre": nombre, "modelo": modelo,
        "visible": "!en_garaje",
        "entrada": { "desde": { "opacidad": 0 }, "transicion": "$mov.fila" },
        "salida": { "hacia": { "opacidad": 0 }, "transicion": "$mov.fila" },
        "raiz": raiz,
    });
    let clase = mapa(&[
        ("hyper", "#c1121f".into()),
        ("lmp2", "#0055a4".into()),
        ("lmp3", "#f59e0b".into()),
        ("gt3", "#2ecc71".into()),
        ("otra", "#6b7280".into()),
        ("ninguna", "#00000000".into()),
    ]);
    let sistema = json!({
        "sistema": 1, "nombre": "eficiencia", "fuentes": ["Inter"],
        "color": { "clase": clase }, "medida": {}, "tipo": {}, "efecto": {},
        "mov": {
            "desliza": { "duracion": 320, "curva": [0.2, 0.65, 0.3, 1] },
            "fila": { "duracion": 120, "curva": "salida" },
            "resalte": { "duracion": 480, "curva": "salida" },
            "cambio_sistema": { "duracion": 300, "curva": "entrada-salida" },
        },
    });
    Diseno::cerrar(receta, sistema, contrato)
}

/// El nombre de la clase para `$color.clase.{campo}`.
pub fn clase_de(nombre: &str) -> &'static str {
    match nombre.to_uppercase().as_str() {
        "HYPERCAR" => "hyper",
        "LMP2" => "lmp2",
        "LMP3" => "lmp3",
        "GT3" | "LMGT3" => "gt3",
        _ => "otra",
    }
}
