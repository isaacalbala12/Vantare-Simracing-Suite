//! Varias páginas (una por juego de columnas) en una sola receta: el mismo árbol
//! con otras medidas. Así solo hay una lista de filas, que es lo que cuenta para
//! los límites del motor, y las filas siguen deslizándose al cambiar de sesión.
use serde_json::{Map, Value, json};

/// Los valores del campo `pagina`.
pub const NOMBRES: [&str; 3] = ["a", "b", "c"];

/// Funde las páginas: lo que cambie de la primera a las demás pasa a un estado
/// con `pagina=…`. Todas tienen los mismos nodos en el mismo orden.
pub fn fundir(paginas: Vec<Value>) -> Value {
    let mut paginas = paginas.into_iter();
    let mut base = paginas.next().unwrap_or(Value::Null);
    let original = base.clone();
    for (otra, nombre) in paginas.zip(&NOMBRES[1..]) {
        fundir_nodo(&mut base, &original, &otra, nombre);
    }
    base
}

fn fundir_nodo(base: &mut Value, original: &Value, otra: &Value, nombre: &str) {
    debug_assert_eq!(
        original["id"], otra["id"],
        "las páginas tienen el mismo árbol"
    );
    let mut cambia = Map::new();
    if let (Some(a), Some(b)) = (original["estilo"].as_object(), otra["estilo"].as_object()) {
        debug_assert!(
            a.keys().all(|clave| b.contains_key(clave)),
            "lo que ponga una página, que lo ponga la otra: {} · {:?}",
            original["id"],
            a.keys().filter(|k| !b.contains_key(*k)).collect::<Vec<_>>()
        );
        for (clave, valor) in b {
            if a.get(clave) != Some(valor) {
                cambia.insert(clave.clone(), valor.clone());
            }
        }
    }
    if !cambia.is_empty() {
        // Los de página van antes: lo que diga cualquier otro estado, gana.
        let mut estados = vec![json!({ "cuando": format!("pagina={nombre}"), "estilo": cambia })];
        estados.extend(base["estados"].as_array().cloned().unwrap_or_default());
        base["estados"] = estados.into();
    }
    if original["plantilla"].is_object() {
        fundir_nodo(
            &mut base["plantilla"],
            &original["plantilla"],
            &otra["plantilla"],
            nombre,
        );
    }
    let (Some(hijos), Some(antes), Some(suyos)) = (
        base.get_mut("hijos").and_then(Value::as_array_mut),
        original.get("hijos").and_then(Value::as_array),
        otra.get("hijos").and_then(Value::as_array),
    ) else {
        return;
    };
    debug_assert_eq!(
        antes.len(),
        suyos.len(),
        "las páginas tienen el mismo árbol"
    );
    for ((hijo, antes), suyo) in hijos.iter_mut().zip(antes).zip(suyos) {
        fundir_nodo(hijo, antes, suyo, nombre);
    }
}
