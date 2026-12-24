//! Recortes que hace la compositora, sin repintar: el de una caja con lo que
//! lleva dentro y el de una barra, que se mueve. La barra se pinta entera y lisa
//! una vez: al crecer se estira su contenido (así su degradado ocupa siempre lo
//! que se ve) y el recorte, que va con él, le pone las esquinas sin deformar.
use super::{Error, Plataforma, Resultado, pintar, tiempo};
use crate::escena::capas::{CapaId, Dibujo, Lado, Propiedad, Rect};
use windows::Win32::Graphics::DirectComposition::{
    DCOMPOSITION_BORDER_MODE_SOFT, IDCompositionAnimation, IDCompositionDesktopDevice,
    IDCompositionRectangleClip, IDCompositionScaleTransform, IDCompositionVisual3,
};
use windows::core::Interface;

/// La animación que recorre `factor·curva + suma`.
pub(super) fn animacion(
    dispositivo: &IDCompositionDesktopDevice,
    programa: &tiempo::Programa,
    (factor, suma): (f32, f32),
) -> Resultado<IDCompositionAnimation> {
    let (fin, final_) = programa.fin.ok_or(Error::CurvaInvalida)?;
    // SAFETY: dispositivo vivo del hilo; el programa ya está validado.
    unsafe {
        let animacion = dispositivo.CreateAnimation()?;
        animacion.SetAbsoluteBeginTime(programa.comienzo_qpc)?;
        for &(desde, [a, b, c, d]) in &programa.cubicos {
            let [a, b, c, d] = [a * factor + suma, b * factor, c * factor, d * factor];
            animacion.AddCubic(desde, a, b, c, d)?;
        }
        animacion.End(fin, final_ * factor + suma)?;
        Ok(animacion)
    }
}

/// Un recorte nuevo, puesto en `visual`: va en sus coordenadas, antes de moverla.
fn poner(
    dispositivo: &IDCompositionDesktopDevice,
    visual: &IDCompositionVisual3,
) -> Resultado<IDCompositionRectangleClip> {
    // SAFETY: visual y recorte del mismo dispositivo y del mismo hilo.
    unsafe {
        let clip = dispositivo.CreateRectangleClip()?;
        visual.SetBorderMode(DCOMPOSITION_BORDER_MODE_SOFT)?;
        visual.SetClip(&clip)?;
        Ok(clip)
    }
}

fn ajustar(clip: &IDCompositionRectangleClip, r: Rect, radios: [f32; 4]) -> Resultado<()> {
    let [arriba, derecha, abajo, izquierda] = pintar::radios_que_caben(r, radios);
    // SAFETY: recorte vivo del mismo hilo.
    unsafe {
        clip.SetLeft2(r.x)?;
        clip.SetTop2(r.y)?;
        clip.SetRight2(r.x + r.ancho)?;
        clip.SetBottom2(r.y + r.alto)?;
        clip.SetTopLeftRadiusX2(arriba)?;
        clip.SetTopLeftRadiusY2(arriba)?;
        clip.SetTopRightRadiusX2(derecha)?;
        clip.SetTopRightRadiusY2(derecha)?;
        clip.SetBottomRightRadiusX2(abajo)?;
        clip.SetBottomRightRadiusY2(abajo)?;
        clip.SetBottomLeftRadiusX2(izquierda)?;
        clip.SetBottomLeftRadiusY2(izquierda)?;
    }
    Ok(())
}

/// Deja la barra con su largo: el de la curva mientras dure o el fijo.
fn alargar(
    dispositivo: &IDCompositionDesktopDevice,
    (clip, escala): (&IDCompositionRectangleClip, &IDCompositionScaleTransform),
    barra: &Dibujo,
    fijo: f32,
    curva: Option<&tiempo::Programa>,
) -> Resultado<()> {
    let Dibujo::Barra {
        rect: r,
        radios,
        crece,
        ..
    } = barra
    else {
        return Ok(());
    };
    let visto = match barra.con_largo(fijo) {
        Some(Dibujo::Rect { rect, .. }) => rect,
        _ => Rect { ancho: 0.0, ..*r },
    };
    ajustar(clip, visto, *radios)?;
    let a_lo_ancho = matches!(crece, Lado::Izquierda | Lado::Derecha);
    let total = if a_lo_ancho { r.ancho } else { r.alto };
    // El lado quieto, del que cuelga; el otro es `quieto + signo·largo`.
    let (quieto, signo) = match crece {
        Lado::Derecha => (r.x, 1.0),
        Lado::Izquierda => (r.x + r.ancho, -1.0),
        Lado::Abajo => (r.y, 1.0),
        Lado::Arriba => (r.y + r.alto, -1.0),
    };
    // SAFETY: recorte, escala y animaciones del mismo dispositivo y hilo.
    unsafe {
        let parte = (fijo / total).clamp(0.0, 1.0);
        if a_lo_ancho {
            escala.SetCenterX2(quieto)?;
            escala.SetScaleX2(parte)?;
        } else {
            escala.SetCenterY2(quieto)?;
            escala.SetScaleY2(parte)?;
        }
        let Some(programa) = curva else {
            return Ok(());
        };
        let estira = animacion(dispositivo, programa, (1.0 / total, 0.0))?;
        let lado = animacion(dispositivo, programa, (signo, quieto))?;
        if a_lo_ancho {
            escala.SetScaleX(&estira)?;
        } else {
            escala.SetScaleY(&estira)?;
        }
        match crece {
            Lado::Derecha => clip.SetRight(&lado)?,
            Lado::Izquierda => clip.SetLeft(&lado)?,
            Lado::Abajo => clip.SetBottom(&lado)?,
            Lado::Arriba => clip.SetTop(&lado)?,
        }
    }
    Ok(())
}

/// Lo que mueve una barra: el estirado de su contenido.
fn escala(dispositivo: &IDCompositionDesktopDevice) -> Resultado<IDCompositionScaleTransform> {
    // SAFETY: dispositivo vivo del mismo hilo.
    unsafe {
        let escala = dispositivo.CreateScaleTransform()?;
        escala.SetScaleX2(1.0)?;
        escala.SetScaleY2(1.0)?;
        Ok(escala)
    }
}

impl Plataforma {
    /// Pasa el contenido de píxeles a DIP y, si es una barra, le pone su estirado.
    pub(super) fn escalar_contenido(&mut self, id: CapaId, dpi: f32) -> Resultado<()> {
        let c = self.capas.get_mut(&id).ok_or(Error::Capa(id))?;
        if c.estira.is_none() && matches!(c.dibujos[..], [Dibujo::Barra { .. }]) {
            c.estira = Some(escala(&self.dispositivo)?);
        }
        // SAFETY: interfaces de contenido del mismo dispositivo y del mismo hilo.
        unsafe {
            let a_dip = self.dispositivo.CreateScaleTransform()?;
            a_dip.SetScaleX2(96.0 / dpi)?;
            a_dip.SetScaleY2(96.0 / dpi)?;
            if let Some(estira) = &c.estira {
                let juntas = [Some(a_dip.cast()?), Some(estira.cast()?)];
                c.contenido
                    .SetTransform(&self.dispositivo.CreateTransformGroup(&juntas)?)?;
            } else {
                c.contenido.SetTransform(&a_dip)?;
            }
        }
        Ok(())
    }

    /// Recorta la capa a su rectángulo. Se repite si cambia de tamaño.
    pub(super) fn recortar(&mut self, id: CapaId, radios: [f32; 4]) -> Resultado<()> {
        let clip = self.clip(id)?;
        let c = self.capas.get_mut(&id).ok_or(Error::Capa(id))?;
        c.recorte = Some(radios);
        let local = Rect {
            x: 0.0,
            y: 0.0,
            ..c.rect
        };
        ajustar(&clip, local, radios)
    }

    fn clip(&mut self, id: CapaId) -> Resultado<IDCompositionRectangleClip> {
        let c = self.capas.get_mut(&id).ok_or(Error::Capa(id))?;
        if let Some(clip) = &c.clip {
            return Ok(clip.clone());
        }
        let clip = poner(&self.dispositivo, &c.visual)?;
        c.clip = Some(clip.clone());
        Ok(clip)
    }

    /// Si la capa es una barra ya pintada, la deja con su largo de ahora.
    pub(super) fn poner_largo(&mut self, id: CapaId) -> Resultado<()> {
        let c = self.capa(id)?;
        let ([barra @ Dibujo::Barra { .. }], Some(estira)) = (&c.dibujos[..], &c.estira) else {
            return Ok(());
        };
        let (barra, estira) = (barra.clone(), estira.clone());
        let clip = self.clip(id)?;
        let c = self.capa(id)?;
        let fijo = c.valores.get(&Propiedad::Largo).copied().unwrap_or(0.0);
        let (fijo, programa) = match c.curvas.get(&Propiedad::Largo) {
            Some(curva) => {
                // SAFETY: estadísticas del dispositivo vivo: la frecuencia del QPC.
                let f = unsafe { self.dispositivo.GetFrameStatistics()? }.timeFrequency;
                (curva.final_, Some(self.opciones.programar(curva, f)?))
            }
            None => (fijo, None),
        };
        alargar(
            &self.dispositivo,
            (&clip, &estira),
            &barra,
            fijo,
            programa.as_ref(),
        )
    }
}

#[cfg(test)]
#[allow(clippy::float_cmp)] // Valores de reposo, exactos.
mod pruebas {
    use super::*;
    use crate::escena::{
        Escena,
        capas::{Instante, Lote, Operacion},
    };
    use crate::plataforma::{CapturaSoftware, Fuentes};
    use serde_json::{Value, json};

    /// Sin ventana y por software: que la compositora acepta el recorte y sus curvas.
    #[test]
    #[ignore = "necesita un escritorio: solo en el PC de juego, no por SSH"]
    fn la_compositora_acepta_barras_y_recortes() -> Resultado<()> {
        use crate::escena::{animacion as curvas, capas::Instante};
        use windows::Win32::System::Com::{COINIT_APARTMENTTHREADED, CoInitializeEx};
        // SAFETY: COM STA del hilo de la prueba.
        unsafe { CoInitializeEx(None, COINIT_APARTMENTTHREADED).ok()? };
        let (_d2d, dispositivo) = super::super::crear_dispositivos(true)?;
        // SAFETY: árbol suelto, sin ventana, del mismo dispositivo.
        let visual: IDCompositionVisual3 = unsafe { dispositivo.CreateVisual()?.cast()? };
        let clip = poner(&dispositivo, &visual)?;
        let estira = escala(&dispositivo)?;
        let frenada = crate::receta::Transicion::Bezier {
            duracion: 0.15,
            retardo: 0.0,
            puntos: [1.0 / 3.0, 1.0, 2.0 / 3.0, 1.0],
        };
        let curva = curvas::transicion(&frenada, Instante(1.0), 10.0, 60.0, None).expect("curva");
        let programa = super::super::Opciones::default().programar(&curva, 10_000_000)?;
        for crece in [Lado::Derecha, Lado::Izquierda, Lado::Arriba, Lado::Abajo] {
            let barra = Dibujo::Barra {
                rect: Rect {
                    x: 0.0,
                    y: 0.0,
                    ancho: 80.0,
                    alto: 80.0,
                },
                radios: [4.0; 4],
                relleno: crate::escena::capas::Pintura::Solido(crate::escena::capas::Color {
                    r: 1.0,
                    g: 1.0,
                    b: 1.0,
                    a: 1.0,
                }),
                crece,
            };
            for curva in [None, Some(&programa), None] {
                alargar(&dispositivo, (&clip, &estira), &barra, 60.0, curva)?;
            }
        }
        // SAFETY: dispositivo vivo; no hay ventana a la que llegue.
        unsafe { dispositivo.Commit()? };
        Ok(())
    }

    fn escena(nodo: &Value) -> Escena {
        let receta = json!({
            "receta": 1, "tipo": "overlay", "nombre": "prueba", "modelo": "prueba/1",
            "raiz": {
                "tipo": "caja", "estilo": { "ancho": "$medida.lado", "alto": "$medida.lado" },
                "hijos": [nodo],
            },
        });
        let sistema = json!({
            "sistema": 1, "nombre": "prueba", "fuentes": [],
            "color": { "a": "#ff000080", "b": "#00ff00" },
            "medida": { "lado": 80, "medio": 40, "alto": 8, "radio": 4 },
            "mov": { "barra": { "duracion": 150, "curva": [1.0 / 3.0, 1, 2.0 / 3.0, 1] } },
        });
        let modelo = json!({ "modelo": "prueba/1", "campos": { "v": "numero" } });
        let (receta, sistema, modelo) =
            (receta.to_string(), sistema.to_string(), modelo.to_string());
        Escena::nueva(
            crate::receta::cargar_con_fuentes(
                ("receta.json", &receta),
                ("sistema.json", &sistema),
                ("modelo.json", &modelo),
                &[],
            )
            .expect("receta")
            .receta,
        )
    }

    fn barra(crece: &str) -> Value {
        json!({
            "tipo": "barra", "crece": crece,
            "estilo": {
                "ancho": "$medida.lado", "alto": "$medida.lado", "radio": "$medida.radio",
                "largo": "{v}",
                "fondo": { "lineal": { "angulo": 90, "paradas": [["$color.a", 0], ["$color.b", 1]] } },
            },
            "transiciones": { "largo": "$mov.barra" },
        })
    }

    /// 150 ms con frenada; a mitad, 7/8 del camino. Una foto nueva a mitad sigue
    /// desde donde está y a la misma velocidad, no se repinta nada y con
    /// movimiento reducido llega de golpe.
    #[test]
    fn la_barra_se_desliza_y_una_foto_a_mitad_no_salta() {
        let texto = crate::plataforma::Texto::nuevo(Fuentes::Paquete).expect("DirectWrite");
        let mut e = escena(&barra("derecha"));
        let mut foto = |v: f64, t: f64| {
            e.actualizar(&json!({ "v": v }), Instante(t), &texto)
                .expect("escena")
        };
        let primera = foto(8.0, 0.0);
        assert!(
            !primera
                .operaciones
                .iter()
                .any(|o| matches!(o, Operacion::Animar { .. })),
            "aparecer no se anima"
        );
        let id = primera.operaciones.iter().find_map(|o| match o {
            Operacion::Fijar {
                id,
                propiedad: Propiedad::Largo,
                ..
            } => Some(*id),
            _ => None,
        });
        let id = id.expect("barra");
        let ida = foto(72.0, 1.0);
        assert!(
            matches!(ida.operaciones[..], [Operacion::Animar { .. }]),
            "{ida:?}"
        );
        let quieta = crate::datos::conducta::sin_movimiento(ida);
        assert!(
            matches!(quieta.operaciones[..], [Operacion::Fijar { valor, .. }] if valor == 72.0)
        );
        foto(72.0, 1.075);
        let en = |e: &Escena, t: f64| e.valor(id, Propiedad::Largo, Instante(t)).expect("barra");
        assert!((en(&e, 1.075) - 64.0).abs() < 0.1, "{}", en(&e, 1.075));
        let (antes, paso) = (en(&e, 1.075), en(&e, 1.075) - en(&e, 1.074));
        e.actualizar(&json!({ "v": 20.0 }), Instante(1.075), &texto)
            .expect("escena");
        assert!((en(&e, 1.075) - antes).abs() < 0.01, "salta");
        assert!(
            (en(&e, 1.076) - en(&e, 1.075) - paso).abs() < 0.05,
            "cambia de golpe"
        );
        // Vaciarse deprisa no la deja en negativo.
        e.actualizar(&json!({ "v": 0.0 }), Instante(1.1), &texto)
            .expect("escena");
        for ms in 0..200 {
            assert!(en(&e, 1.1 + f64::from(ms) / 1000.0) >= -0.01);
        }
        assert_eq!(en(&e, 1.3), 0.0);
        assert!(
            e.actualizar(&json!({ "v": -1.0 }), Instante(2.0), &texto)
                .is_err()
        );
    }

    fn alfa(lienzo: &CapturaSoftware, lote: &Lote) -> Vec<u8> {
        lienzo.pixeles(lote, (80, 80), 1.0).expect("captura")
    }

    /// La barra se ve como un rectángulo de ese tamaño: con sus esquinas y con el
    /// degradado entero.
    #[test]
    fn la_barra_se_ve_como_una_caja_de_ese_largo() {
        let lienzo = CapturaSoftware::nueva(Fuentes::Paquete).expect("WARP");
        let mut e = escena(&barra("izquierda"));
        let lote = e
            .actualizar(&json!({ "v": 30.0 }), Instante(0.0), &lienzo.texto)
            .expect("escena");
        let mut caja = barra("derecha");
        caja["tipo"] = json!("caja");
        for sobra in ["crece", "transiciones"] {
            caja.as_object_mut().expect("nodo").remove(sobra);
        }
        let estilo = caja["estilo"].as_object_mut().expect("estilo");
        estilo.remove("largo");
        estilo.insert("ancho".into(), json!("{v}"));
        estilo.insert("x".into(), json!(50));
        let mut e = escena(&caja);
        let igual = e
            .actualizar(&json!({ "v": 30.0 }), Instante(0.0), &lienzo.texto)
            .expect("escena");
        let distintos = alfa(&lienzo, &lote) != alfa(&lienzo, &igual);
        assert!(!distintos, "se ve otra cosa");
    }

    /// Una caja que recorta tapa también las capas que lleva dentro, con sus
    /// esquinas, aunque se muevan.
    #[test]
    fn la_caja_recorta_lo_que_se_mueve_dentro() {
        let lienzo = CapturaSoftware::nueva(Fuentes::Paquete).expect("WARP");
        let mut e = escena(&json!({
            "tipo": "caja", "recorta": true,
            "estilo": { "ancho": "$medida.medio", "alto": "$medida.medio", "radio": "$medida.radio" },
            "hijos": [{ "tipo": "caja", "estilo": {
                "ancho": "$medida.lado", "alto": "$medida.lado", "encoger": 0,
                "fondo": "$color.b", "x": "{v}",
            } }],
        }));
        let lote = e
            .actualizar(&json!({ "v": 10.0 }), Instante(0.0), &lienzo.texto)
            .expect("escena");
        let p = alfa(&lienzo, &lote);
        let en = |x: usize, y: usize| p[(y * 80 + x) * 4 + 3];
        assert_eq!(
            (en(9, 20), en(10, 20), en(39, 20), en(40, 20)),
            (0, 255, 255, 0)
        );
        assert_eq!((en(20, 39), en(20, 40)), (255, 0));
        assert!(en(39, 0) < 64, "la esquina es redonda");
    }
}
