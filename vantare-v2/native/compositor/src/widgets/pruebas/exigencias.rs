//! Las exigencias que cumple cualquier widget. Cada fallo dice qué hacer.
use std::collections::BTreeSet;
use std::panic::{AssertUnwindSafe, catch_unwind};

use serde_json::Value;
use vantare_domain::performance::Level;
use vantare_domain::widget_settings::Kind;

use super::cuadro::{Cuadro, Visto, abarca, textos};
use super::*;

/// Datos que el dominio calcula con otros cuando faltan: sin ellos se enseña lo
/// mismo y está bien. Cada uno, con la prueba propia de que sin los otros sale «—».
const DERIVADOS: &[(Kind, &str)] = &[(Kind::FuelStrategy, "fuel_laps_left")];

pub struct Examen<'a> {
    pub d: &'a Definicion,
    pub texto: &'a Texto,
}

/// Un dato de la foto, por su camino en el JSON guardado.
type Camino = Vec<String>;

/// Las escenas como JSON: ahí cada dato se puede vaciar sin conocerlo.
fn crudas(nombre: &str) -> Vec<Value> {
    escena(nombre)
        .iter()
        .map(|f| {
            let texto = vantare_ipc::snapshot_to_json(f).expect("foto");
            serde_json::from_str(&texto).expect("foto")
        })
        .collect()
}

fn foto_de(cruda: &Value) -> Option<Snapshot> {
    vantare_ipc::snapshot_from_saved_json(&cruda.to_string()).ok()
}

/// El valor de un dato con calidad (`{"reliable": 3}`).
fn con_calidad(v: &Value) -> Option<&Value> {
    let o = v.as_object().filter(|o| o.len() == 1)?;
    ["reliable", "estimated", "stale"]
        .iter()
        .find_map(|c| o.get(*c))
}

/// Todos los datos que trae la foto. `*` es «en cada elemento de la lista».
fn datos(v: &Value, camino: &mut Camino, todos: &mut BTreeSet<Camino>) {
    if con_calidad(v).is_some() {
        todos.insert(camino.clone());
        return;
    }
    let mut entrar = |clave: &str, hijo: &Value| {
        camino.push(clave.into());
        let suelto = [
            "number",
            "vehicle",
            "driver_name",
            "class",
            "player",
            "fuel_history",
        ];
        if suelto.contains(&clave) && !hijo.is_null() {
            todos.insert(camino.clone());
        }
        datos(hijo, camino, todos);
        camino.pop();
    };
    match v {
        Value::Object(o) => o.iter().for_each(|(k, v)| entrar(k, v)),
        Value::Array(a) => a.iter().for_each(|v| entrar("*", v)),
        _ => {}
    }
}

/// Aplica `cambio` en el dato; en las listas, en todos los elementos o solo en
/// el primero. Dice si ha tocado algo.
fn tocar(
    v: &mut Value,
    camino: &[String],
    solo_primero: bool,
    cambio: &dyn Fn(&mut Value) -> bool,
) -> bool {
    let Some((clave, resto)) = camino.split_first() else {
        return cambio(v);
    };
    if clave != "*" {
        return v
            .get_mut(clave)
            .is_some_and(|v| tocar(v, resto, solo_primero, cambio));
    }
    let Some(lista) = v.as_array_mut() else {
        return false;
    };
    let cuantos = if solo_primero { 1 } else { lista.len() };
    let mut tocado = false;
    for hijo in lista.iter_mut().take(cuantos) {
        tocado |= tocar(hijo, resto, solo_primero, cambio);
    }
    tocado
}

fn vaciar(v: &mut Value) -> bool {
    *v = match v {
        Value::Object(_) if con_calidad(v).is_some() => "unavailable".into(),
        Value::String(_) => "".into(),
        Value::Array(a) if a.first().is_none_or(Value::is_array) => Value::Array(Vec::new()),
        Value::Null => return false,
        _ => Value::Null,
    };
    true
}

/// Otro número del mismo tipo, para saber si el dato se enseña.
fn alterar(v: &mut Value) -> bool {
    let Some(o) = v.as_object_mut() else {
        return false;
    };
    let Some(n) = o.values_mut().next() else {
        return false;
    };
    let nuevo: Value = match (n.as_i64(), n.as_f64()) {
        (Some(i), _) => (i + 3).into(),
        (None, Some(f)) if (0.0..=1.0).contains(&f) => (0.9 * f + 0.047).into(),
        (None, Some(f)) => (f * 1.03 + 0.37).into(),
        _ => return false,
    };
    *n = nuevo;
    true
}

/// «0», «0,000», «+0.0 L», «0:00.000»: cifras, y todas cero.
fn es_cero(texto: &str) -> bool {
    let mut cifras = texto.chars().filter(char::is_ascii_digit).peekable();
    cifras.peek().is_some() && cifras.all(|c| c == '0')
}

impl Examen<'_> {
    fn fallo(&self, caso: &str, que: &str) -> ! {
        panic!("{} · {caso}: {que}", self.d.tipo.name())
    }

    /// Lo que se ve al pintar estos modelos seguidos en una escena nueva.
    fn ver(&self, caso: &str, widget: &dyn Widget, zoom: f32, modelos: &[Value]) -> Vec<Visto> {
        let receta = widget.receta(zoom).unwrap_or_else(|e| {
            self.fallo(caso, &format!("la receta no vale con estos ajustes: {e}"))
        });
        let mut escena = Escena::nueva(receta.receta);
        let mut cuadro = Cuadro::default();
        for (t, m) in (0_u32..).zip(modelos) {
            let lote = escena
                .actualizar(m, Instante(f64::from(t) * 10.0), self.texto)
                .unwrap_or_else(|e| {
                    self.fallo(
                        caso,
                        &format!("el motor rechaza el modelo y el widget se queda congelado: {e}"),
                    )
                });
            if let Err(e) = validar_suelto_o_seguido(self.texto, &lote, t) {
                self.fallo(caso, &format!("la plataforma rechaza el dibujo: {e}"));
            }
            assert!(self.texto.tomar_error_medicion().is_none(), "{caso}");
            cuadro.aplicar(&lote);
        }
        cuadro.visto()
    }

    fn modelo(&self, caso: &str, widget: &mut dyn Widget, foto: &Snapshot, m: Momento) -> Value {
        catch_unwind(AssertUnwindSafe(|| widget.modelo(foto, m))).unwrap_or_else(|_| {
            self.fallo(
                caso,
                "`modelo` entra en pánico (arriba, la línea): en carrera el widget se apagaría. \
                 Un dato que falta se enseña como «—»; quita el `unwrap`, el `expect`, el índice \
                 o la división",
            )
        })
    }

    fn cabe(&self, caso: &str, widget: &dyn Widget, zoom: f32, visto: &[Visto]) {
        let (ancho, alto) = widget.tamano();
        let (ancho, alto) = (ancho * zoom, alto * zoom);
        for Visto { caja, texto, que } in visto {
            let sale = (caja[2] - ancho)
                .max(caja[3] - alto)
                .max(-caja[0])
                .max(-caja[1]);
            // Entero fuera no se corta: no se ve. Un texto, en cambio, se echa de menos.
            let entero_fuera =
                caja[0] >= ancho || caja[1] >= alto - 1.0 || caja[2] <= 0.0 || caja[3] <= 0.0;
            if sale > 1.0 && (texto.is_some() || !entero_fuera) {
                self.fallo(
                    caso,
                    &format!(
                        "{que} ({}) llega a ({:.0}, {:.0}) y la ventana mide {ancho:.0} × \
                         {alto:.0}: saldría cortado. `tamano` tiene que abarcar todo lo que se \
                         pinta, con los 22 puntos del aviso de pausa",
                        texto.as_ref().map_or("", |(t, _)| t),
                        caja[2],
                        caja[3],
                    ),
                );
            }
        }
    }

    /// Lo de siempre, y además que quepa, en sus escenas y en lo raro.
    pub fn escenas(&self, ajustes: &Settings, prefs: Preferences, zoom: f32, reducido: bool) {
        let mut widget = estrenar(self.d, ajustes, prefs);
        let (ancho, alto) = widget.tamano();
        if !(ancho >= 1.0 && alto >= 1.0) {
            self.fallo("tamaño", "`tamano` da menos de un punto");
        }
        let mut ahora = 0.0;
        let mut fotos: Vec<(String, Snapshot)> = Vec::new();
        for nombre in self.d.escenas {
            for (i, foto) in escena(nombre).into_iter().enumerate() {
                fotos.push((format!("{nombre} {i}"), foto));
            }
        }
        let raras = raras(&fotos[0].1);
        fotos.extend(raras.into_iter().map(|(n, f)| (n.to_owned(), f)));
        for (caso, foto) in &fotos {
            ahora += 0.1;
            let momento = Momento {
                ahora,
                zoom,
                reducido,
            };
            // Con lo que recuerda y recién nacido.
            let m = self.modelo(caso, &mut *widget, foto, momento);
            let mut nuevo = estrenar(self.d, ajustes, prefs);
            let n = self.modelo(caso, &mut *nuevo, foto, momento);
            for m in [m, n] {
                if !m["en_garaje"].is_boolean() {
                    self.fallo(caso, "el modelo no lleva `en_garaje` (verdadero o falso)");
                }
                self.cabe(caso, &*widget, zoom, &self.ver(caso, &*widget, zoom, &[m]));
            }
        }
    }

    /// Se oculta del todo, tanto de entrada como después de verse.
    pub fn se_oculta(&self) {
        let mut w = estrenar(
            self.d,
            &Settings::default_for(self.d.tipo),
            Preferences::default(),
        );
        let a_la_vista = w.modelo(&escena(self.d.escenas[0])[0], en(0.0, 1.0));
        let mut oculto = a_la_vista.clone();
        oculto["en_garaje"] = true.into();
        for modelos in [vec![oculto.clone()], vec![a_la_vista, oculto]] {
            if let Some(v) = self.ver("oculto", &*w, 1.0, &modelos).first() {
                self.fallo(
                    "oculto",
                    &format!(
                        "con `en_garaje` a verdadero sigue viéndose {} {:?}: se quedaría en \
                         pantalla en el garaje y con «Ocultar». Pon `\"visible\": \"!en_garaje\"` \
                         en la receta",
                        v.que, v.texto
                    ),
                );
            }
        }
    }

    /// Sin núcleo o sin sesión, dice por qué.
    pub fn dice_el_aviso(&self) {
        let ajustes = Settings::default_for(self.d.tipo);
        let w = estrenar(self.d, &ajustes, Preferences::default());
        let aviso = "Aviso de prueba";
        let visto = self.ver("sin datos", &*w, 1.0, &[w.sin_datos(aviso)]);
        self.cabe("sin datos", &*w, 1.0, &visto);
        let dicho = textos(&visto).join(" ").to_lowercase();
        if !dicho.contains(&aviso.to_lowercase()) {
            self.fallo(
                "sin datos",
                "el texto que recibe `sin_datos` no se ve: saldría un panel vacío sin \
                 explicación. Llévalo a un campo del modelo que la receta enseñe entero",
            );
        }
    }

    /// A 1,5 todo mide 1,5 veces más: nada se queda pequeño ni se descoloca.
    pub fn crece_entero(&self) {
        let ajustes = Settings::default_for(self.d.tipo);
        let foto = &escena(self.d.escenas[0])[0];
        let [uno, grande] = [1.0, 1.5].map(|zoom| {
            let mut w = estrenar(self.d, &ajustes, Preferences::default());
            let m = w.modelo(foto, en(0.0, zoom));
            self.ver("zoom", &*w, zoom, &[m])
        });
        let (a, b) = (abarca(&uno), abarca(&grande));
        for (a, b) in a.iter().zip(b) {
            if (a * 1.5 - b).abs() > 2.0 {
                self.fallo(
                    "zoom",
                    &format!(
                        "al 150 % el dibujo llega a {b:.0} y debería llegar a {:.0}: crece la \
                         ventana y no lo de dentro. Multiplica por `zoom` todas las medidas de \
                         `receta`, y las del modelo por `momento.zoom`",
                        a * 1.5
                    ),
                );
            }
        }
        let letras = |visto: &[Visto]| {
            let mut l: Vec<_> = visto.iter().filter_map(|v| v.texto.clone()).collect();
            l.sort_by(|a, b| a.0.cmp(&b.0).then(a.1.total_cmp(&b.1)));
            l
        };
        for ((texto, a), (_, b)) in letras(&uno).iter().zip(letras(&grande)) {
            if (a * 1.5 - b).abs() > 0.2 {
                self.fallo(
                    "zoom",
                    &format!(
                        "la letra de «{texto}» pasa de {a:.1} a {b:.1} al 150 %: multiplícala por \
                         `zoom`"
                    ),
                );
            }
        }
    }

    /// Cada dato de cada foto, ausente: ni pánico ni un cero inventado.
    pub fn sin_cada_dato(&self) {
        let ajustes = Settings::default_for(self.d.tipo);
        let nuevo = || estrenar(self.d, &ajustes, Preferences::default());
        for nombre in self.d.escenas {
            for (i, cruda) in crudas(nombre).iter().enumerate() {
                let Some(foto) = foto_de(cruda) else { continue };
                let mut todos = BTreeSet::new();
                datos(&cruda["state"], &mut vec!["state".into()], &mut todos);
                let entero = nuevo().modelo(&foto, en(0.0, 1.0));
                let dice =
                    textos(&self.ver("entero", &*nuevo(), 1.0, std::slice::from_ref(&entero)));
                for camino in &todos {
                    let ultimo = camino.last().map_or("", String::as_str);
                    if DERIVADOS.contains(&(self.d.tipo, ultimo)) {
                        continue;
                    }
                    for solo_primero in [false, true] {
                        if solo_primero && !camino.iter().any(|c| c == "*") {
                            continue;
                        }
                        let con = |cambio: &dyn Fn(&mut Value) -> bool| {
                            let mut otra = cruda.clone();
                            tocar(&mut otra, camino, solo_primero, cambio)
                                .then(|| foto_de(&otra))
                                .flatten()
                        };
                        let Some(vacia) = con(&vaciar) else { continue };
                        let caso = format!(
                            "{nombre} {i} sin {}{}",
                            camino[1..].join("."),
                            if solo_primero { " en el primero" } else { "" }
                        );
                        let sin = self.modelo(&caso, &mut *nuevo(), &vacia, en(0.0, 1.0));
                        // Después de haberlo tenido.
                        let mut w = nuevo();
                        w.modelo(&foto, en(0.0, 1.0));
                        self.modelo(&caso, &mut *w, &vacia, en(0.1, 1.0));
                        let cambia = sin != entero;
                        let queda = if cambia {
                            textos(&self.ver(&caso, &*nuevo(), 1.0, &[sin]))
                        } else {
                            dice.clone()
                        };
                        let mut antes = dice.clone();
                        for t in &queda {
                            if let Some(i) = antes.iter().position(|a| a == t) {
                                antes.swap_remove(i);
                            } else if es_cero(t) {
                                self.fallo(
                                    &caso,
                                    &format!(
                                        "enseña «{t}» como si lo hubiera medido. Un dato que \
                                         falta se enseña como «—» (`PLACEHOLDER`), no con \
                                         `unwrap_or(0.0)` ni `unwrap_or_default`"
                                    ),
                                );
                            }
                        }
                        // Si al cambiar el dato cambia un texto, es que lo enseña:
                        // sin él no puede decir lo mismo.
                        if queda == dice
                            && let Some(otra) = con(&alterar)
                        {
                            let m = self.modelo(&caso, &mut *nuevo(), &otra, en(0.0, 1.0));
                            // Que aparezca un texto nuevo no basta: con un 0 puede no
                            // enseñar nada, y sin dato tampoco.
                            let mut ahora = textos(&self.ver(&caso, &*nuevo(), 1.0, &[m]));
                            let lo_dice = dice.iter().any(|t| {
                                let sigue = ahora.iter().position(|a| a == t);
                                sigue.map(|i| ahora.swap_remove(i)).is_none()
                            });
                            if lo_dice {
                                self.fallo(
                                    &caso,
                                    "enseña este dato y, cuando falta, sigue diciendo lo mismo. \
                                     Enseña «—» (`PLACEHOLDER`)",
                                );
                            }
                        }
                    }
                }
            }
        }
    }

    /// Los ajustes de fábrica con cada opción cambiada, y todas a la vez.
    pub fn otros_ajustes(&self) {
        const PALABRAS: [&str; 24] = [
            "eficiencia",
            "vantare",
            "neo",
            "neutro",
            "red",
            "amber",
            "green",
            "white",
            "all",
            "sameClass",
            "compact",
            "standard",
            "expanded",
            "pill",
            "bar",
            "best",
            "optimal",
            "leader",
            "fuel",
            "virtual-energy",
            "imperial",
            "laps",
            "none",
            "no-existe",
        ];
        let fabrica = Settings::default_for(self.d.tipo);
        let base = serde_json::to_value(&fabrica).expect("ajustes");
        let mut variantes = Vec::new();
        for (clave, valor) in base.as_object().into_iter().flatten() {
            let opciones: Vec<Value> = match valor {
                _ if clave == "kind" => Vec::new(),
                Value::Bool(b) => vec![(!b).into()],
                Value::Number(n) if n.is_u64() => vec![0.into(), 1.into(), 7.into(), 200.into()],
                Value::Number(_) => vec![0.into(), 0.5.into(), 40.into()],
                Value::String(_) => PALABRAS.iter().map(|p| (*p).into()).collect(),
                _ => Vec::new(),
            };
            for opcion in opciones.into_iter().filter(|o| o != valor) {
                let mut otra = base.clone();
                otra[clave] = opcion.clone();
                if let Ok(s) = serde_json::from_value::<Settings>(otra) {
                    variantes.push((format!("ajuste {clave} = {opcion}"), s));
                }
            }
        }
        let fotos = escena(self.d.escenas[0]);
        for (caso, ajustes) in variantes {
            let mut w = (self.d.nuevo)();
            w.completar(true);
            // Nace con los de fábrica y se cambia en marcha, como desde Studio.
            w.ajustar(&fabrica, Preferences::default());
            w.modelo(&fotos[0], en(0.0, 1.0));
            w.ajustar(&ajustes, Preferences::default());
            let mut pausa = fotos[0].clone();
            pausa.state.source_state = SourceState::Paused;
            for foto in [&fotos[0], &fotos[fotos.len() - 1], &pausa] {
                let m = self.modelo(&caso, &mut *w, foto, en(0.1, 1.0));
                self.cabe(&caso, &*w, 1.0, &self.ver(&caso, &*w, 1.0, &[m]));
            }
        }
    }

    /// Diez minutos a su frecuencia: ni crece ni se congela.
    pub fn diez_minutos(&self) {
        let ajustes = Settings::default_for(self.d.tipo);
        let mut w = estrenar(self.d, &ajustes, Preferences::default());
        let hz = match Level::default().hz(self.d.tipo) {
            0 => 60,
            hz => u32::from(hz),
        };
        let mut fotos: Vec<_> = self.d.escenas.iter().flat_map(|e| escena(e)).collect();
        let mut e = Escena::nueva(w.receta(1.0).expect("receta").receta);
        let mut al_minuto = 0;
        for paso in 0..600 * hz {
            let t = f64::from(paso) / f64::from(hz);
            let segundo = (paso / hz) as usize;
            let cual = segundo / 5 % fotos.len();
            fotos[cual].sequence = u64::from(paso) + 1;
            let m = w.modelo(&fotos[cual], en(t, 1.0));
            if paso % hz != 0 {
                continue;
            }
            if let Err(error) = e.actualizar(&m, Instante(t), self.texto) {
                self.fallo(
                    "diez minutos",
                    &format!(
                        "a los {segundo} s el motor rechaza el modelo y el widget se queda \
                         congelado: {error}. Recorta la historia por tiempo (`momento.ahora` menos \
                         la ventana) en cada foto"
                    ),
                );
            }
            let mide = m.to_string().len();
            if segundo < 120 {
                al_minuto = al_minuto.max(mide);
            } else if mide > al_minuto * 3 / 2 + 256 {
                self.fallo(
                    "diez minutos",
                    &format!(
                        "el modelo no para de crecer: {al_minuto} bytes en los dos primeros \
                         minutos y {mide} a los {segundo} s. Lo que guardes de fotos pasadas \
                         necesita un tope"
                    ),
                );
            }
        }
    }
}

/// El primer lote parte de cero; los siguientes, de capas que ya existen.
fn validar_suelto_o_seguido(
    texto: &Texto,
    lote: &crate::escena::capas::Lote,
    turno: u32,
) -> Result<(), String> {
    if turno > 0 {
        return Ok(());
    }
    validar_suelto(texto, lote).map_err(|e| e.to_string())
}
