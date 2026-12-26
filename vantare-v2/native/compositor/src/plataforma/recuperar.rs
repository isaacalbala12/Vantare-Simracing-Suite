use super::{Error, Resultado};

fn reintentar_perdida<T>(
    estado: &mut T,
    hacer: impl Fn(&mut T) -> Resultado<()>,
    reconstruir: impl FnOnce(&mut T) -> Resultado<()>,
) -> Resultado<()> {
    match hacer(estado) {
        Err(Error::DispositivoPerdido) => {
            reconstruir(estado)?;
            hacer(estado)
        }
        otro => otro,
    }
}

impl super::Plataforma {
    pub(super) fn ejecutar_recuperable(
        &mut self,
        hacer: impl Fn(&mut Self) -> Resultado<()>,
    ) -> Resultado<()> {
        let estado = self.guardar_escena(self.ahora()?);
        reintentar_perdida(
            self,
            |p| {
                // Otra ventana ya ha rehecho la gráfica: esta la sigue.
                if !p.grafica.al_dia(p.version) {
                    return Err(Error::DispositivoPerdido);
                }
                hacer(p)
            },
            |p| p.reconstruir(&estado),
        )
    }

    fn guardar_escena(&self, instante: super::Instante) -> super::Lote {
        use super::{Lote, Operacion};
        let mut operaciones = Vec::new();
        let mut pendientes = vec![None];
        while let Some(padre) = pendientes.pop() {
            let mut hijas: Vec<_> = self
                .capas
                .iter()
                .filter(|(_, c)| c.padre == padre)
                .collect();
            hijas.sort_by_key(|(_, c)| c.orden);
            for (id, capa) in hijas {
                pendientes.push(Some(*id));
                operaciones.push(Operacion::Crear {
                    id: *id,
                    padre,
                    orden: capa.orden,
                });
                operaciones.push(Operacion::Colocar {
                    id: *id,
                    rect: capa.rect,
                });
                if let Some(radios) = capa.recorte {
                    operaciones.push(Operacion::Recortar { id: *id, radios });
                }
                if !capa.dibujos.is_empty() {
                    operaciones.push(Operacion::Pintar {
                        id: *id,
                        dibujos: capa.dibujos.clone(),
                    });
                }
                for (&propiedad, &valor) in &capa.valores {
                    if !capa.curvas.contains_key(&propiedad) {
                        operaciones.push(Operacion::Fijar {
                            id: *id,
                            propiedad,
                            valor,
                        });
                    }
                }
                for (&propiedad, curva) in &capa.curvas {
                    if instante.0 >= curva.inicio.0 + curva.fin {
                        operaciones.push(Operacion::Fijar {
                            id: *id,
                            propiedad,
                            valor: curva.final_,
                        });
                    } else {
                        operaciones.push(Operacion::Animar {
                            id: *id,
                            propiedad,
                            curva: curva.clone(),
                        });
                    }
                }
            }
        }
        Lote { operaciones }
    }

    fn reconstruir(&mut self, estado: &super::Lote) -> Resultado<()> {
        use windows::Win32::Foundation::COLORREF;
        use windows::Win32::UI::WindowsAndMessaging::{
            GetLayeredWindowAttributes, LWA_ALPHA, SetLayeredWindowAttributes,
        };
        // Conserva también la opacidad que el anfitrión fijó directamente en el HWND.
        let opacidades: Vec<_> = self
            .salidas
            .iter()
            .filter_map(|(id, salida)| {
                let mut alfa = 255;
                unsafe {
                    GetLayeredWindowAttributes(salida.ventana.hwnd, None, Some(&raw mut alfa), None)
                }
                .ok()
                .map(|()| (*id, alfa))
            })
            .collect();

        self.capas.clear();
        self.salidas.clear();
        ((self.d2d, self.dispositivo), self.version) = self.grafica.renovar(self.version)?;
        if self.modo == super::Modo::Monitor {
            self.salida(None, self.region)?;
        }
        self.aplicar_preparado(estado)?;
        for (id, alfa) in opacidades {
            if let Some(salida) = self.salidas.get(&id) {
                unsafe {
                    SetLayeredWindowAttributes(salida.ventana.hwnd, COLORREF(0), alfa, LWA_ALPHA)?;
                };
            }
        }
        Ok(())
    }
}

#[cfg(test)]
#[test]
fn perdida_reconstruye_y_repite_el_lote_una_vez() -> Resultado<()> {
    let mut estado = (false, 0, 0);
    reintentar_perdida(
        &mut estado,
        |(dispositivo, intentos, _)| {
            *intentos += 1;
            if *dispositivo {
                Ok(())
            } else {
                Err(Error::DispositivoPerdido)
            }
        },
        |(dispositivo, _, reconstrucciones)| {
            *reconstrucciones += 1;
            *dispositivo = true;
            Ok(())
        },
    )?;
    assert_eq!(estado, (true, 2, 1));
    let resultado = reintentar_perdida(
        &mut estado,
        |_| Err(Error::RectInvalido),
        |_| panic!("un lote inválido jamás se reintenta"),
    );
    assert!(matches!(resultado, Err(Error::RectInvalido)));
    Ok(())
}
