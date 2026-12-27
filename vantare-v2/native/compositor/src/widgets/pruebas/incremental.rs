//! Lo que se conserva de una foto a otra, contra hacer cada foto de cero: con
//! cualquier widget, los mismos planos en cada paso. Lo incremental falla
//! enseñando un dato viejo.
use serde_json::Value;
use vantare_domain::widget_settings::{Kind, delta::DELTA_TEMPLATE_CAPSULE};
use vantare_domain::{Car, Gap, Quality, SessionKind};

use super::*;
use crate::escena::Medidor;
use crate::escena::capas::Fuente;

/// Azar repetible.
pub(super) struct Azar(pub u32);

impl Azar {
    pub fn hasta(&mut self, n: u32) -> u32 {
        self.0 ^= self.0 << 13;
        self.0 ^= self.0 >> 17;
        self.0 ^= self.0 << 5;
        self.0 % n.max(1)
    }
    fn segundos(&mut self) -> Quality<f64> {
        match self.hasta(8) {
            0 => Quality::Unavailable,
            1 => Quality::Stale(f64::from(self.hasta(200_000)) / 1000.0),
            _ => Quality::Reliable(f64::from(self.hasta(200_000)) / 1000.0),
        }
    }
    fn gap(&mut self) -> Quality<Gap> {
        match self.hasta(6) {
            0 => Quality::Unavailable,
            1 => Quality::Reliable(Gap::Laps {
                count: self.hasta(3),
            }),
            _ => Quality::Reliable(Gap::Time {
                seconds: f64::from(self.hasta(90_000)) / 1000.0,
            }),
        }
    }
    fn coche(&mut self, c: &mut Car) {
        match self.hasta(12) {
            0 | 1 => c.gap_class_leader = self.gap(),
            2 => c.gap_class_ahead = self.gap(),
            3 => c.gap_leader = self.gap(),
            4 => c.relative_s = self.segundos(),
            5 => c.last_lap_s = self.segundos(),
            6 => c.best_lap_s = self.segundos(),
            7 => c.in_pits = Quality::Reliable(self.hasta(2) == 0),
            8 => c.pit_stops = Quality::Reliable(self.hasta(5)),
            9 => c.laps = Quality::Reliable(self.hasta(40)),
            10 => {
                c.driver.name = ["", "Ana Uno", "Un Nombre Larguísimo de Verdad"]
                    [self.hasta(3) as usize]
                    .into();
            }
            _ => c.number = self.hasta(100).to_string(),
        }
    }
    /// Unos cuantos cambios sobre la foto anterior: nada, una celda, varias,
    /// adelantamientos, coches que entran y salen, pausa, banderas, sesión.
    pub fn cambiar(&mut self, foto: &mut Snapshot) {
        let cuantos = [0, 1, 1, 2, 30][self.hasta(5) as usize];
        for _ in 0..cuantos {
            let coches = u32::try_from(foto.state.cars.len()).expect("pocos");
            if coches > 0 {
                let cual = self.hasta(coches) as usize;
                self.coche(&mut foto.state.cars[cual]);
            }
        }
        let coches = u32::try_from(foto.state.cars.len()).expect("pocos");
        let (a, b) = (self.hasta(coches) as usize, self.hasta(coches) as usize);
        match self.hasta(24) {
            0..=3 if coches > 1 => {
                let (pa, pb) = (foto.state.cars[a].position, foto.state.cars[b].position);
                (foto.state.cars[a].position, foto.state.cars[b].position) = (pb, pa);
                let clase = foto.state.cars[a].class_position;
                foto.state.cars[a].class_position = foto.state.cars[b].class_position;
                foto.state.cars[b].class_position = clase;
            }
            4 if coches > 3 => {
                foto.state.cars.remove(a);
            }
            5 | 6 if (1..110).contains(&coches) => {
                let mut nuevo = foto.state.cars[a].clone();
                nuevo.id = CarId(10_000 + self.hasta(1_000_000));
                foto.state.cars.push(nuevo);
            }
            7 => {
                foto.state.source_state = [
                    SourceState::Live,
                    SourceState::Paused,
                    SourceState::Stale,
                    SourceState::Lost,
                ][self.hasta(4) as usize];
            }
            8 | 9 => foto.state.source_state = SourceState::Live,
            10 => {
                foto.state.session.id.0 += 1;
                foto.state.session.kind = Quality::Reliable(
                    [
                        SessionKind::Practice,
                        SessionKind::Qualifying,
                        SessionKind::Race,
                    ][self.hasta(3) as usize]
                        .clone(),
                );
            }
            11 => foto.state.session.remaining_s = self.segundos(),
            12 => foto.state.session.weather.track_temperature_k = self.segundos(),
            _ => {}
        }
        foto.sequence += 1;
    }
}

/// Las fotos de todas sus escenas, estén o no en `DEFINICION`.
fn secuencias(d: &Definicion) -> Vec<Snapshot> {
    let carpeta = Path::new(env!("CARGO_MANIFEST_DIR")).join("../ui/fixtures");
    let prefijo = d.escenas[0].split_inclusive('-').next().expect("nombre");
    let mut nombres: Vec<String> = std::fs::read_dir(carpeta)
        .expect("escenas")
        .filter_map(|e| {
            let nombre = e.ok()?.file_name().into_string().ok()?;
            let nombre = nombre.strip_suffix(".scene.json")?;
            nombre.starts_with(prefijo).then(|| nombre.to_owned())
        })
        .collect();
    nombres.sort();
    // Y las que un widget guarda en su carpeta, con la ruta en el nombre.
    let propias = d.escenas.iter().filter(|e| e.contains('/'));
    nombres.extend(propias.map(|e| (*e).to_owned()));
    nombres.iter().flat_map(|n| escena(n)).collect()
}

/// Los de fábrica y, si los tiene, los dos aspectos, el tamaño ampliado (sus
/// barras) y la cápsula del Delta (su recorte).
pub(super) fn aspectos(d: &Definicion) -> Vec<Settings> {
    let fabrica = Settings::default_for(d.tipo);
    let mut todos = vec![fabrica.clone()];
    let mut cambios = vec![
        vec![("designSystem", "vantare")],
        vec![("designSystem", "eficiencia")],
        vec![("designSystem", "vantare"), ("size", "expanded")],
    ];
    if d.tipo == Kind::Delta {
        cambios.push(vec![("templateId", DELTA_TEMPLATE_CAPSULE)]);
    }
    for cambio in cambios {
        let mut otro = serde_json::to_value(&fabrica).expect("ajustes");
        for (campo, valor) in cambio {
            otro[campo] = valor.into();
        }
        if let Ok(s) = serde_json::from_value::<Settings>(otro)
            && !todos.contains(&s)
        {
            todos.push(s);
        }
    }
    todos
}

/// Pasa las fotos por una sola escena, a `cada` segundos, y comprueba cada paso.
#[allow(clippy::many_single_char_names)] // Definición, widget, escena, tiempo, modelo.
fn seguir(
    d: &Definicion,
    ajustes: &Settings,
    (zoom, cada): (f32, f64),
    texto: &Texto,
    fotos: impl IntoIterator<Item = Snapshot>,
) {
    let mut w = estrenar(d, ajustes, Preferences::default());
    let mut e = Escena::nueva(w.receta(zoom).expect("receta").receta);
    let mut version = w.version_de_receta();
    for (i, foto) in fotos.into_iter().enumerate() {
        let t = f64::from(u32::try_from(i).expect("pocas")) * cada;
        let mut m = w.modelo(&foto, en(t, zoom));
        m["en_garaje"] = Value::Bool(i % 41 == 40);
        if std::mem::replace(&mut version, w.version_de_receta()) != version {
            e = Escena::nueva(w.receta(zoom).expect("receta").receta);
        }
        e.actualizar(&m, Instante(t), texto)
            .unwrap_or_else(|error| panic!("{:?}, paso {i}: {error}", d.tipo));
        e.comprobar(&m, texto);
    }
}

pub(super) fn cada_foto(d: &Definicion) {
    let texto = Texto::nuevo(Fuentes::Paquete).expect("DirectWrite");
    let fotos = secuencias(d);
    assert!(!fotos.is_empty(), "{:?}: sin escenas", d.tipo);
    for ajustes in aspectos(d) {
        for zoom in [1.0, 1.3] {
            let ida_y_vuelta = fotos.iter().chain(fotos.iter().rev()).cloned();
            seguir(d, &ajustes, (zoom, 0.25), &texto, ida_y_vuelta);
        }
    }
}

/// Mide con Inter, que tiene todos los pesos.
struct SinPeso<'a>(&'a Texto);

impl Medidor for SinPeso<'_> {
    fn medir(&self, texto: &str, fuente: &Fuente) -> (f32, f32) {
        // Lo que importa es que con otro peso mida otra cosa.
        let (ancho, alto) = self.0.medir(
            texto,
            &Fuente {
                familia: "Inter".into(),
                ..fuente.clone()
            },
        );
        (ancho + f32::from(fuente.peso) / 100.0, alto)
    }
}

/// Otro sistema de diseño (otra letra) o una foto rechazada no dejan nada de lo
/// conservado.
#[test]
fn al_cambiar_de_sistema_o_fallar_se_empieza_de_cero() {
    let texto = Texto::nuevo(Fuentes::Paquete).expect("DirectWrite");
    for d in todos() {
        let foto = escena(d.escenas[0]).remove(0);
        let mut w = estrenar(d, &Settings::default_for(d.tipo), Preferences::default());
        let m = w.modelo(&foto, en(0.0, 1.0));
        let receta = w.receta(1.0).expect("receta").receta;
        let mut otro = receta.datos.sistema.clone();
        for letra in otro.tipo.values_mut() {
            letra["peso"] = 700.into();
        }
        let mut e = Escena::nueva(receta);
        e.actualizar(&m, Instante(0.0), &texto).expect("primera");
        e.cambiar_sistema(otro, Instante(1.0), &SinPeso(&texto))
            .expect("otra letra");
        e.comprobar(&m, &SinPeso(&texto));
        assert!(
            e.actualizar(&Value::Null, Instante(2.0), &SinPeso(&texto))
                .is_err()
        );
        let mut otro = m.clone();
        otro["en_garaje"] = true.into();
        for m in [&otro, &m] {
            e.actualizar(m, Instante(3.0), &SinPeso(&texto))
                .expect("otra");
            e.comprobar(m, &SinPeso(&texto));
        }
    }
}

/// Mil cambios al azar en diez minutos y por aspecto, con coches que entran y salen: ni
/// un dato viejo ni un nodo sin soltar.
pub(super) fn mil_cambios(d: &Definicion) {
    let texto = Texto::nuevo(Fuentes::Paquete).expect("DirectWrite");
    for (semilla, ajustes) in (1_u32..).zip(aspectos(d)) {
        let mut azar = Azar(semilla.wrapping_mul(0x9E37_79B9));
        let mut foto = escena(d.escenas[0]).remove(0);
        let fotos = std::iter::repeat_with(|| {
            azar.cambiar(&mut foto);
            foto.clone()
        });
        seguir(d, &ajustes, (1.0, 0.6), &texto, fotos.take(1000));
    }
}
