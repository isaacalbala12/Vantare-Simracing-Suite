//! Busca fugas de handles y memoria con la capa real de `DirectComposition`
//! (solo con gráfica: abre su ventana). Falla si tras el calentamiento suben.
//!
//! `cargo run --release --example fugas -- [demo|pintar|tamanos|capas|animar] [vueltas]`
//!
//! `demo` es la que reproducía la fuga (superficies del panel que cambia de alto).
//! Con gráfica, unos 80 s; los demás modos aíslan un tipo de cambio.

#[cfg(not(windows))]
fn main() {
    eprintln!("fugas requiere Windows");
}

#[cfg(windows)]
fn main() -> Result<(), Box<dyn std::error::Error>> {
    fugas::ejecutar()
}

#[cfg(windows)]
mod fugas {
    // Contadores pequeños y medidas para imprimir.
    #![allow(
        clippy::cast_precision_loss,
        clippy::cast_possible_truncation,
        clippy::cast_sign_loss,
        clippy::default_trait_access
    )]

    use vantare_compositor::{
        datos::{
            demo::{self, Demo},
            disposicion,
            modelo::Memoria,
            recursos,
        },
        escena::{
            Escena,
            capas::{
                Alineacion, CapaId, Color, Curva, Dibujo, Fuente, Instante, Lote, Operacion,
                Pintura, Propiedad, Rect, Tramo,
            },
        },
        plataforma::{Bucle, Modo, Plataforma, Suceso},
    };
    use windows::Win32::{
        Foundation::RECT,
        System::{
            ProcessStatus::{K32GetProcessMemoryInfo, PROCESS_MEMORY_COUNTERS_EX},
            Threading::{GetCurrentProcess, GetProcessHandleCount},
        },
    };

    fn proceso() -> Result<(u32, f64), Box<dyn std::error::Error>> {
        let mut handles = 0;
        let mut m = PROCESS_MEMORY_COUNTERS_EX::default();
        let tamano = u32::try_from(std::mem::size_of_val(&m))?;
        // SAFETY: pseudo-handle propio y salidas locales del tamaño declarado.
        unsafe {
            GetProcessHandleCount(GetCurrentProcess(), &raw mut handles)?;
            K32GetProcessMemoryInfo(GetCurrentProcess(), (&raw mut m).cast(), tamano).ok()?;
        }
        Ok((handles, m.PrivateUsage as f64 / 1_048_576.0))
    }

    fn texto(n: u32, ancho: f32) -> Vec<Dibujo> {
        texto_libre(format!("vuelta {}", n % 100), ancho)
    }

    fn texto_libre(contenido: String, ancho: f32) -> Vec<Dibujo> {
        let blanco = Color {
            r: 1.0,
            g: 1.0,
            b: 1.0,
            a: 1.0,
        };
        vec![
            Dibujo::Rect {
                rect: Rect {
                    x: 0.0,
                    y: 0.0,
                    ancho,
                    alto: 30.0,
                },
                radios: [4.0; 4],
                relleno: Some(Pintura::Solido(Color {
                    a: 0.8,
                    r: 0.1,
                    g: 0.1,
                    b: 0.1,
                })),
                borde: None,
            },
            Dibujo::Texto {
                caja: Rect {
                    x: 4.0,
                    y: 3.0,
                    ancho: ancho - 8.0,
                    alto: 24.0,
                },
                texto: contenido,
                fuente: Fuente {
                    familia: "Inter".into(),
                    peso: 500,
                    tamano: 16.0,
                    interletra: 0.0,
                    interlinea: 24.0,
                    tabulares: true,
                    mayusculas: false,
                },
                color: blanco,
                alineacion: Alineacion::Inicio,
            },
        ]
    }

    /// Un solo tipo de cambio por vuelta, sobre una capa que ya existe (1).
    fn lote(modo: &str, n: u32, ahora: Instante) -> Vec<Operacion> {
        let id = CapaId(1);
        let caja = |ancho| Rect {
            x: 0.0,
            y: 0.0,
            ancho,
            alto: 30.0,
        };
        match modo {
            "pintar" => vec![Operacion::Pintar {
                id,
                dibujos: texto(n, 200.0),
            }],
            "tamanos" => {
                let ancho = 120.0 + f32::from(u16::try_from(n % 37).unwrap_or(0)) * 7.0;
                vec![
                    Operacion::Colocar {
                        id,
                        rect: caja(ancho),
                    },
                    Operacion::Pintar {
                        id,
                        dibujos: texto(0, 100.0),
                    },
                ]
            }
            "capas" => {
                let hija = CapaId(2 + n);
                let mut ops = vec![
                    Operacion::Crear {
                        id: hija,
                        padre: Some(id),
                        orden: 0,
                    },
                    Operacion::Colocar {
                        id: hija,
                        rect: caja(160.0),
                    },
                    Operacion::Pintar {
                        id: hija,
                        dibujos: texto(n, 160.0),
                    },
                ];
                if n > 0 {
                    ops.push(Operacion::Quitar { id: CapaId(1 + n) });
                }
                ops
            }
            _ => vec![Operacion::Animar {
                id,
                propiedad: Propiedad::Opacidad,
                curva: Curva {
                    inicio: ahora,
                    tramos: vec![Tramo {
                        desde: 0.0,
                        a: 0.5,
                        b: 2.0,
                        c: 0.0,
                        d: 0.0,
                    }],
                    fin: 0.25,
                    final_: 1.0,
                    repetir: None,
                },
            }],
        }
    }

    pub fn ejecutar() -> Result<(), Box<dyn std::error::Error>> {
        let mut args = std::env::args().skip(1);
        let modo = args.next().unwrap_or_else(|| "demo".into());
        let vueltas: u32 = args.next().map_or(Ok(6000), |v| v.parse())?;
        let fuentes = std::env::temp_dir().join("vantare-fugas-fuentes");
        recursos::volcar_fuentes(&fuentes)?;
        let region = RECT {
            left: 100,
            top: 100,
            right: 700,
            bottom: 600,
        };
        let mut p = Plataforma::nueva(Modo::Monitor, region, &fuentes)?;
        let bucle = Bucle::nuevo()?;
        let demo = Demo::nueva()?;
        let ajustes = disposicion::ajustes(&Default::default());
        let mut escena = Escena::nueva(recursos::receta()?.receta);
        let mut memoria = Memoria::default();
        if modo != "demo" {
            p.aplicar(&Lote {
                operaciones: vec![
                    Operacion::Crear {
                        id: CapaId(1),
                        padre: None,
                        orden: 0,
                    },
                    Operacion::Colocar {
                        id: CapaId(1),
                        rect: Rect {
                            x: 0.0,
                            y: 0.0,
                            ancho: 200.0,
                            alto: 30.0,
                        },
                    },
                    Operacion::Pintar {
                        id: CapaId(1),
                        dibujos: texto(0, 200.0),
                    },
                ],
            })?;
        }
        // Una foto de la demo cada 10 ms: diez veces más deprisa que la carrera.
        let ciclo = (demo::DURACION_S / demo::PASO_S) as u32;
        let marca = (vueltas / 12).max(1);
        let mut base = None;
        let mut ultima = (0, 0.0);
        for n in 0..vueltas {
            let ahora = p.ahora()?;
            let lote = if modo == "demo" {
                if n % ciclo == 0 {
                    memoria = Memoria::default();
                }
                let foto = demo.foto(f64::from(n % ciclo) * demo::PASO_S);
                let modelo = memoria.pintar(&foto, &ajustes, ahora.0);
                escena.actualizar(&modelo, ahora, &p.texto)?
            } else {
                Lote {
                    operaciones: lote(&modo, n, ahora),
                }
            };
            p.aplicar(&lote)?;
            let limite = Instante(ahora.0 + 0.01);
            loop {
                let refresco = escena.requiere_refresco();
                match bucle.esperar_hasta(&p, refresco, Some(limite))? {
                    Suceso::Fotograma(t) => {
                        let lote = escena.avanzar(t)?;
                        p.aplicar(&lote)?;
                        if t.0 >= limite.0 {
                            break;
                        }
                    }
                    Suceso::Cerrar => return Ok(()),
                    _ => {}
                }
            }
            if (n + 1) % marca == 0 {
                ultima = proceso()?;
                println!(
                    "vuelta {}: handles {} privada {:.1} MB",
                    n + 1,
                    ultima.0,
                    ultima.1
                );
                // Las dos primeras marcas son calentamiento.
                if n + 1 == marca * 2 {
                    base = Some(ultima);
                }
            }
        }
        let (handles, privada) = base.ok_or("pocas vueltas")?;
        if ultima.0 > handles + 4 || ultima.1 > privada + 4.0 {
            return Err(format!(
                "fuga: handles {handles} -> {}, privada {privada:.1} -> {:.1} MB",
                ultima.0, ultima.1
            )
            .into());
        }
        println!("sin fuga");
        Ok(())
    }
}
