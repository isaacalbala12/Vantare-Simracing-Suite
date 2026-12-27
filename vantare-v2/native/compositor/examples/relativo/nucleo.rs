//! Doble del núcleo del ejemplo: la conversión es la de `vantare-relativo`
//! (`src/datos`); aquí solo se adapta a lo que pide el ejemplo.

use serde_json::Value;
use std::path::Path;
use vantare_compositor::datos::modelo as datos;
use vantare_domain::format::{Language, Preferences};
use vantare_domain::widget_settings::relative::Settings;
use vantare_domain::{DrivingSituation, Snapshot};

#[allow(unused_imports)] // `estres` no abre la tubería.
pub use vantare_compositor::datos::fuente::{Canal, fotos_de_escena};

/// Ajustes de presentación del ejemplo; el resto, los de fábrica.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub struct Ajustes {
    pub idioma: Language,
    pub marca: bool,
}

impl Default for Ajustes {
    fn default() -> Self {
        Self {
            idioma: Language::Es,
            marca: false,
        }
    }
}

/// Modelo de la foto; `en_garaje` sale de la situación de conducción.
#[must_use]
pub fn modelo(foto: &Snapshot, ajustes: Ajustes) -> Value {
    let prefs = Preferences {
        language: ajustes.idioma,
        ..Preferences::default()
    };
    let de_usuario = Settings {
        brand_visible: Some(ajustes.marca),
        ..Settings::default()
    };
    let mut m = datos::modelo(foto, &datos::Ajustes::de(&de_usuario, prefs));
    m["en_garaje"] = Value::Bool(foto.state.driving_situation == DrivingSituation::Garage);
    m
}

/// Lee una escena `.scene.json` del disco.
///
/// # Errors
/// No se puede leer o no es una escena válida.
pub fn leer_escena(ruta: impl AsRef<Path>) -> Result<Vec<Snapshot>, String> {
    let ruta = ruta.as_ref();
    let texto = std::fs::read_to_string(ruta)
        .map_err(|e| format!("no se pudo leer {}: {e}", ruta.display()))?;
    fotos_de_escena(&texto)
}

// ---------------------------------------------------------------------------
// Tests del doble del núcleo (los ejecuta `cargo test --example relativo`)
// ---------------------------------------------------------------------------

#[cfg(test)]
mod tests {
    use super::*;
    use serde_json::{Map, Value};
    use vantare_domain::format::Language;
    use vantare_domain::{CarId, Flag, FlagKind, FlagScope, Quality, SessionKind};

    const ESCENA: &str = include_str!("../../../ui/fixtures/relative-vantare.scene.json");
    const CONTRATO: &str = include_str!("../../modelos/relativo.modelo.json");

    fn fotos() -> Vec<Snapshot> {
        fotos_de_escena(ESCENA).expect("escena del catálogo")
    }

    fn filas(modelo: &Value) -> &[Value] {
        modelo["filas"].as_array().expect("lista de filas")
    }

    fn bool_de(valor: &Value) -> bool {
        valor.as_bool().expect("booleano del modelo")
    }

    #[test]
    fn el_lector_rechaza_escenas_incompletas() {
        assert_eq!(fotos_de_escena("{}").err().as_deref(), Some("falta label"));
        let sin_fotos = r#"{"label":"x","frameMs":100,"watchFor":"y","frames":[]}"#;
        assert_eq!(
            fotos_de_escena(sin_fotos).err().as_deref(),
            Some("la escena no contiene fotos")
        );
        let fase_corta = r#"{"label":"x","frameMs":10,"watchFor":"y","frames":[{"snapshot":{}}]}"#;
        assert_eq!(
            fotos_de_escena(fase_corta).err().as_deref(),
            Some("frameMs fuera de 50..=60000")
        );
    }

    #[test]
    fn primera_foto_pinta_los_textos_del_pintor() {
        let fotos = fotos();
        let modelo = modelo(&fotos[0], Ajustes::default());
        assert!(!bool_de(&modelo["en_garaje"]));
        assert_eq!(modelo["titulo"], "RELATIVE");
        assert_eq!(modelo["contexto"], "±3");
        assert!(!bool_de(&modelo["marca"]));
        assert!(!bool_de(&modelo["aviso_visible"]));
        assert_eq!(modelo["aviso"], "ninguno");
        assert_eq!(modelo["aviso_texto"], "");
        assert_eq!(modelo["aviso_derecha"], "");
        assert!(!bool_de(&modelo["pie_visible"]));
        assert_eq!(modelo["pie"], "ninguno");

        // Siete huecos: [vacío, Lotterer, Pier Guidi, jugador, Buemi, Rast, vacío].
        // El jugador es el de la foto (Ferrari #50, P3) y conserva su hueco.
        let filas = filas(&modelo);
        assert_eq!(filas.len(), 7);
        let esperadas = [
            ("hueco-0", "", "", "", "", "delante", "ninguna"),
            (
                "3",
                "P1",
                "A. Lotterer",
                " · Porsche #6",
                "-3.8",
                "delante",
                "hyper",
            ),
            (
                "4",
                "P2",
                "A. Pier Guidi",
                " · Ferrari #51",
                "-2.5",
                "delante",
                "hyper",
            ),
            ("5", "P3", "Tú", " · Ferrari #50", "0.0", "jugador", "hyper"),
            (
                "7",
                "P4",
                "S. Buemi",
                " · Toyota #8",
                "+3.3",
                "detras",
                "hyper",
            ),
            (
                "8",
                "P5",
                "R. Rast",
                " · BMW #20",
                "+5.7",
                "detras",
                "hyper",
            ),
            ("hueco-6", "", "", "", "", "detras", "ninguna"),
        ];
        for (fila, (id, posicion, piloto, detalle, gap, lado, clase)) in filas.iter().zip(esperadas)
        {
            assert_eq!(fila["id"], id);
            assert_eq!(fila["posicion"], posicion);
            assert_eq!(fila["piloto"], piloto);
            assert_eq!(fila["detalle"], detalle);
            assert_eq!(fila["gap"], gap);
            assert_eq!(fila["lado"], lado);
            assert_eq!(fila["clase"], clase);
            assert_eq!(bool_de(&fila["vacio"]), id.starts_with("hueco-"));
            assert_eq!(fila["vueltas"], "");
            assert_eq!(fila["vueltas_tipo"], "ninguna");
            assert!(!bool_de(&fila["vueltas_visible"]));
            assert_eq!(bool_de(&fila["jugador"]), id == "5");
            assert!(!bool_de(&fila["cerca"]));
            assert!(!bool_de(&fila["boxes"]));
        }
    }

    #[test]
    fn cerca_solo_con_gap_absoluto_menor_de_un_segundo() {
        let mut foto = fotos()[0].clone();
        let hasta = |foto: &mut Snapshot, id: u32, segundos: f64| {
            let coche = foto
                .state
                .cars
                .iter_mut()
                .find(|coche| coche.id == CarId(id))
                .expect("coche de la foto");
            coche.relative_s = Quality::Reliable(segundos);
        };
        // 0,999 s delante: cerca. 1,0 s exacto: fuera. 0,5 s detrás: cerca.
        hasta(&mut foto, 4, 0.999);
        assert!(bool_de(
            &fila_por_id(&modelo(&foto, Ajustes::default()), "4")["cerca"]
        ));
        hasta(&mut foto, 4, 1.0);
        assert!(!bool_de(
            &fila_por_id(&modelo(&foto, Ajustes::default()), "4")["cerca"]
        ));
        hasta(&mut foto, 4, 2.5);
        hasta(&mut foto, 7, -0.5);
        let modelo = modelo(&foto, Ajustes::default());
        assert!(bool_de(&fila_por_id(&modelo, "7")["cerca"]));
        assert!(!bool_de(&fila_por_id(&modelo, "4")["cerca"]));
        // El jugador no es un rival cerca de sí mismo.
        assert!(!bool_de(&fila_por_id(&modelo, "5")["cerca"]));
    }

    fn fila_por_id<'a>(modelo: &'a Value, id: &str) -> &'a Value {
        filas(modelo)
            .iter()
            .find(|fila| fila["id"] == id)
            .unwrap_or_else(|| panic!("fila {id}"))
    }

    #[test]
    fn en_garaje_es_la_situacion_de_conduccion_del_snapshot() {
        let mut foto = fotos()[0].clone();
        foto.state.driving_situation = DrivingSituation::Garage;
        assert!(bool_de(&modelo(&foto, Ajustes::default())["en_garaje"]));
        foto.state.driving_situation = DrivingSituation::OnTrack;
        assert!(!bool_de(&modelo(&foto, Ajustes::default())["en_garaje"]));
    }

    #[test]
    fn avisos_y_pie_siguen_la_prioridad_del_pintor() {
        let fotos = fotos();
        // Foto 1: el jugador es LMGT3 y lleva Hypercars más rápidos detrás.
        let trafico = modelo(&fotos[1], Ajustes::default());
        assert_eq!(trafico["contexto"], "LMGT3 · ±3");
        assert_eq!(trafico["pie"], "trafico");
        assert!(bool_de(&trafico["pie_visible"]));
        assert_eq!(trafico["pie_trafico"], "2 Hypercar a menos de 6 s");
        assert_eq!(trafico["pie_salida"], "");
        // Foto 2: en boxes con limitador y estimación de salida.
        let boxes = modelo(&fotos[2], Ajustes::default());
        assert_eq!(boxes["aviso"], "boxes");
        assert!(bool_de(&boxes["aviso_visible"]));
        assert_eq!(boxes["aviso_texto"], "EN BOXES");
        assert_eq!(boxes["aviso_derecha"], "limitador");
        assert_eq!(boxes["pie"], "boxes");
        assert_eq!(boxes["pie_salida"], "Sales entre Rossi (#46) y Buemi (#8)");
        assert_eq!(boxes["pie_perdida"], "pérdida 27.4 s");
        assert!(bool_de(&fila_por_id(&boxes, "5")["boxes"]));
        // Foto 3: FCY (la amarilla de sesión manda sobre la de sector).
        let fcy = modelo(&fotos[3], Ajustes::default());
        assert_eq!(fcy["aviso"], "fcy");
        assert_eq!(fcy["aviso_texto"], "FCY");
        assert_eq!(fcy["aviso_derecha"], "");
        // Foto 4: sin datos, el pintor cambia la tabla por esqueletos y espera.
        let espera = modelo(&fotos[4], Ajustes::default());
        assert_eq!(espera["pie"], "espera");
        assert!(bool_de(&espera["pie_visible"]));
        assert_eq!(espera["titulo"], "RELATIVE");
        assert_eq!(espera["contexto"], "±3");
        assert_eq!(filas(&espera).len(), 0);
    }

    #[test]
    fn amarilla_de_sector_y_sesion_de_practica() {
        let mut amarilla = fotos()[0].clone();
        amarilla.state.flags = Quality::Reliable(vec![Flag {
            kind: FlagKind::Yellow,
            scope: FlagScope::Sector(1),
        }]);
        let modelo_amarilla = modelo(&amarilla, Ajustes::default());
        assert_eq!(modelo_amarilla["aviso"], "amarilla");
        assert_eq!(modelo_amarilla["aviso_texto"], "AMARILLA · SECTOR 2");
        assert!(bool_de(&modelo_amarilla["aviso_visible"]));

        let mut practica = fotos()[0].clone();
        practica.state.session.kind = Quality::Reliable(SessionKind::Practice);
        let modelo_practica = modelo(&practica, Ajustes::default());
        assert_eq!(modelo_practica["titulo"], "RELATIVE · PRÁCTICA");
        assert_eq!(modelo_practica["pie"], "sesion");
        assert_eq!(modelo_practica["pie_sesion"], "Tanda —");
        assert!(bool_de(&modelo_practica["pie_visible"]));
    }

    #[test]
    fn textos_en_ingles_y_marca() {
        let mut foto = fotos()[0].clone();
        foto.state
            .cars
            .iter_mut()
            .find(|coche| coche.id == CarId(3))
            .expect("coche de la foto")
            .relative_laps = Quality::Reliable(2);
        let ingles = modelo(
            &foto,
            Ajustes {
                idioma: Language::En,
                marca: true,
            },
        );
        assert!(bool_de(&ingles["marca"]));
        assert_eq!(fila_por_id(&ingles, "5")["piloto"], "You");
        assert_eq!(fila_por_id(&ingles, "3")["vueltas"], "+2 L");
        assert_eq!(fila_por_id(&ingles, "3")["vueltas_tipo"], "arriba");
        assert!(bool_de(&fila_por_id(&ingles, "3")["vueltas_visible"]));
        let trafico = modelo(
            &fotos()[1],
            Ajustes {
                idioma: Language::En,
                marca: false,
            },
        );
        assert_eq!(trafico["pie_trafico"], "2 Hypercar within 6 s");
    }

    #[test]
    fn sin_jugador_no_hay_franja_aunque_la_fuente_este_viva() {
        let mut foto = fotos()[0].clone();
        foto.state.player = None;
        foto.state.flags = Quality::Reliable(vec![Flag {
            kind: FlagKind::Yellow,
            scope: FlagScope::Session,
        }]);
        let modelo = modelo(&foto, Ajustes::default());
        assert_eq!(modelo["pie"], "espera");
        assert_eq!(modelo["aviso"], "ninguno");
        assert!(!bool_de(&modelo["aviso_visible"]));
        assert_eq!(filas(&modelo).len(), 0);
    }

    #[test]
    fn el_modelo_cumple_el_contrato_en_todas_las_fotos() {
        let contrato: Value = serde_json::from_str(CONTRATO).expect("contrato válido");
        assert_eq!(contrato["modelo"], "relativo/1");
        for (indice, foto) in fotos().iter().enumerate() {
            for ajustes in [
                Ajustes::default(),
                Ajustes {
                    idioma: Language::En,
                    marca: true,
                },
            ] {
                let modelo = modelo(foto, ajustes);
                valida_modelo(&modelo, &contrato)
                    .unwrap_or_else(|fallo| panic!("foto {indice} ({ajustes:?}): {fallo}"));
            }
        }
        let mut garage = fotos()[0].clone();
        garage.state.driving_situation = DrivingSituation::Garage;
        valida_modelo(&modelo(&garage, Ajustes::default()), &contrato).expect("foto en garaje");
    }

    /// Valida el JSON contra el contrato: todos los campos, tipos correctos,
    /// valores de enum declarados y sin campos de más.
    fn valida_modelo(modelo: &Value, contrato: &Value) -> Result<(), String> {
        let campos = contrato["campos"]
            .as_object()
            .ok_or("el contrato no declara campos")?;
        valida_campos(modelo, campos, "modelo")
    }

    fn valida_campos(valor: &Value, campos: &Map<String, Value>, ruta: &str) -> Result<(), String> {
        let objeto = valor
            .as_object()
            .ok_or_else(|| format!("{ruta}: se esperaba un objeto"))?;
        for (clave, tipo) in campos {
            let campo = objeto
                .get(clave)
                .ok_or_else(|| format!("{ruta}/{clave}: falta"))?;
            valida_tipo(campo, tipo, &format!("{ruta}/{clave}"))?;
        }
        Ok(())
    }

    fn valida_tipo(valor: &Value, tipo: &Value, ruta: &str) -> Result<(), String> {
        match tipo {
            Value::String(nombre) => match nombre.as_str() {
                "bool" if valor.is_boolean() => Ok(()),
                "texto" if valor.is_string() => Ok(()),
                "numero" if valor.is_number() => Ok(()),
                "bool" | "texto" | "numero" => {
                    Err(format!("{ruta}: se esperaba {nombre}, llegó {valor}"))
                }
                otro => Err(format!("{ruta}: tipo desconocido {otro}")),
            },
            Value::Object(mapa) => {
                if let Some(valores) = mapa.get("enum") {
                    let texto = valor
                        .as_str()
                        .ok_or_else(|| format!("{ruta}: se esperaba un enum de texto"))?;
                    let declarados = valores
                        .as_array()
                        .ok_or_else(|| format!("{ruta}: enum sin valores"))?;
                    if declarados.iter().any(|declarado| declarado == texto) {
                        return Ok(());
                    }
                    Err(format!("{ruta}: «{texto}» no está declarado en el enum"))
                } else if let Some(lista) = mapa.get("lista") {
                    let elementos = valor
                        .as_array()
                        .ok_or_else(|| format!("{ruta}: se esperaba una lista"))?;
                    let campos = lista
                        .as_object()
                        .ok_or_else(|| format!("{ruta}: lista sin campos"))?;
                    let mut ids = std::collections::BTreeSet::new();
                    for (indice, elemento) in elementos.iter().enumerate() {
                        valida_campos(elemento, campos, &format!("{ruta}[{indice}]"))?;
                        let id = elemento["id"]
                            .as_str()
                            .ok_or_else(|| format!("{ruta}[{indice}]/id: se esperaba texto"))?;
                        if !ids.insert(id.to_owned()) {
                            return Err(format!("{ruta}[{indice}]/id: repetido «{id}»"));
                        }
                    }
                    Ok(())
                } else {
                    Err(format!("{ruta}: tipo de objeto no admitido"))
                }
            }
            otro => Err(format!("{ruta}: tipo de contrato no admitido: {otro}")),
        }
    }
}
