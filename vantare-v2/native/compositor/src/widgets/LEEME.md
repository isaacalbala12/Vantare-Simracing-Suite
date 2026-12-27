# Cómo pasar un widget al motor

Trabaja solo en `widgets/<nombre>/` y añade dos líneas juntas en `widgets/mod.rs`:
`pub mod <nombre>;` y `<nombre>::DEFINICION` en `TODOS`; y su nombre en
`por_widget!` (`widgets/pruebas.rs`), que le pone sus pruebas. Si te falta algo de
`receta`, `escena`, `plataforma` o `anfitrion`, pídelo: no lo cambies. Copia la
forma de `relative/mod.rs`; el formato del diseño está en `../../RECETA.md`.

## Qué rellenar
| Método | Qué da |
|---|---|
| `ajustar` | Guarda los ajustes de Studio (`vantare_domain::widget_settings`, con `normalized()`). No borra lo que recuerdas: si está en pausa, la tabla congelada se rehace con ellos |
| `tamano` | Ancho y alto naturales en puntos, los del widget actual **con** los 22 del aviso de pausa. De aquí salen la ventana y el zoom |
| `receta` | El diseño para esos ajustes, con medidas y letra ya multiplicadas por `zoom` |
| `modelo` | Los valores de esta foto, ya formateados. `momento.ahora` es el único reloj; con `momento.reducido`, sin destellos |
| `sin_datos` | El mismo modelo sin datos, con un texto |
| `activo` | `true` si algo caduca sin foto nueva (un destello) |
| `tecla` | Solo si tiene una tecla de función que cambia su vista. Ejemplo: `car_damage_visual` |
| `version_de_receta` | Solo si el diseño cambia con la sesión: otro número y se te vuelve a pedir `receta` sobre la misma ventana. Ejemplo: `standings` |

Todo modelo lleva `en_garaje` (verdadero o falso) y toda receta,
`"visible": "!en_garaje"`: el anfitrión lo cambia para ocultar.

**Ya está hecho, no lo programes:** ventana, sitio, escala, opacidad, frecuencia,
«ocultar fuera de pista», sesiones, permisos, relevo con el programa actual,
gráfica perdida, pantallas, y qué se pide al núcleo (`native/ipc/src/widget_demand.rs`).
El sonido no es del widget: hay que pasar por `EnlaceMotor::toca_sonar`, para que
un aviso no suene también en el programa actual; pídelo si te toca.
Un pánico apaga solo tu widget, pero cuenta como fallo: un dato que falta se
enseña como «—», nunca `unwrap`.
Todos van en el mismo hilo, y lo que tarde el tuyo lo esperan los demás. Si se
retrasa (más de 0,1 s por foto) se avisa en el registro y se apaga a la segunda;
si pasa de 1 s, a la primera. Un bucle infinito no se puede cortar: el programa
actual cierra el motor entero a los 4 s y recupera todos los widgets. Si falla a
ratos, tras tres tropiezos se queda con el programa actual lo que dure la sesión.
Oculto no se te llama: al volver recibes la última foto en marcha y la de ahora.

El motor solo rehace lo que cambia: cada nodo recuerda qué campos del modelo leyó, y
una fila (un elemento de `lista`, por su `clave`) cuyos campos no cambian no cuesta
nada. Así que no cambies un campo que no se va a ver distinto, da `ancho` a los
textos que cambian mucho (no se miden), usa una `barra` para lo que se llena (no se
repinta; `../receta/DIBUJO.md`) y no metas listas ya hechas dentro de
`json!`, que las copia: `m["filas"] = Value::Array(filas)`.

Una lista admite 128 elementos y una escena,
512 capas. No leas ficheros ni la hora.

## Piezas ya hechas (`crate::comun`)
Úsalas antes de dibujar nada: así todos los widgets se ven iguales.
- `obra`: tokens de `native/ui/styles/vantare.json`, medidas con zoom, letra,
  `caja`, `texto`, `con`, `visible`. Escribe medidas y colores tal cual: al cerrar
  el diseño pasan solos a tokens.
- `obra`, además: `cuadro` (caja a píxel entero, como `efficiency::rect`), `partir` (un
  aviso en líneas) y degradados `lineal` o `radial` con sus colores tal cual.
- `vantare`: `panel` (con el aviso de pausa), `panel_con` (con otro margen debajo, o
  ninguno), `frenada` (los tiempos de las barras), `franja`, `cabecera`, `marca`,
  `resalte`, `punto_de_clase`, `cifras`, `dorsal`, `pildora`, `filas`,
  `esqueleto`, `pie` y sus variantes, `diseno`. Ejemplo: `datos/diseno.rs`.
- `eficiencia`: `panel`, `cabecera`, `estado`, `mensaje`, `filas`, `par`,
  `linea_de_pie`, `diseno`. Ejemplo: `datos/eficiencia.rs`.
- `pausa::Pausa`: congela lo último **visto** (aunque fuera «sin coche»), lo rehace si
  cambian los ajustes y caduca con otra sesión o 30 s sin fuente. Le das tu función
  de cálculo y dice si es lo de la pausa; `letrero` y `en_pausa` ponen el texto.
- `Diseno::cargar`: valida la receta. `Preferences::dice(es, en)`: el texto en su idioma.
  `vantare::clase_de`, `obra::ajustado` (a píxel entero) y `obra::lineas`.

Cada pieza dice en su comentario qué campos del modelo lee: usa esos nombres. Si
una casi te sirve, pide el cambio; no la copies.

## Cómo probar
Siempre por la cola, desde `vantare-v2/native`, con `VANTARE_SIN_GRAFICOS=1`:

    pwsh -NoProfile -File scripts/compilar.ps1 cargo test -p vantare-compositor --lib widgets

Al registrarlo, `widgets/pruebas.rs` ya le exige esto; cada fallo dice qué hacer:
- se oculta del todo con `en_garaje` y enseña entero el texto de `sin_datos`;
- lo pintado cabe en `tamano()` (con la pausa) y al 150 % crece todo por igual;
- **sin cada dato de la foto, uno a uno y en todas tus escenas:** ni pánico, ni un
  cero inventado, ni el mismo texto que con él. Por eso tus `escenas` tienen que
  traer todos los datos que enseñas: lo que no esté en ninguna no se comprueba;
- foto vacía, pausa, sin fuente, 100 coches, dos idiomas, tres zooms, movimiento
  reducido y cada opción de sus ajustes cambiada en marcha (las listas de
  columnas, no: pruébalas tú);
- **foto a foto, lo mismo que haciéndola de cero:** todas las escenas de su nombre y
  mil cambios al azar (`pruebas/incremental.rs`);
- diez minutos a su frecuencia sin que el modelo crezca ni el motor lo rechace.

El tope de tiempo lo exige `exigir_tope` (`widgets/pruebas.rs`), que espera a que
la prueba se quede sola. Pasa la foto en un `Arc`, como el anfitrión: la pausa la
guarda sin copiarla. Ejemplo: `cien_coches_a_tiempo` de `standings`.

Con el pintado se mide aparte: `coste_con_pintado` (`plataforma/varios.rs`, ignorada).

Solo tus pruebas y las exigencias: `cargo test --release ... --lib widgets`
(unos 30 s).
En tu `pruebas.rs` van **una prueba por opción** de sus ajustes, los valores
antiguos, los datos raros propios y la pausa. En el servidor no se abre ninguna
ventana ni se usa la gráfica: solo WARP.

## Cómo comparar con el actual
`referencias/` tiene 342 fotos de los 19 widgets de hoy, en sus dos aspectos. Saca
las mismas con el motor y compáralas (`E` = `D:/VantareServer/evidence/isa-3048`):

    $env:VANTARE_FOTOS_WIDGET = '<widget>=E/referencias/lote.json=E/widgets/<widget>/motor'
    pwsh -NoProfile -File scripts/compilar.ps1 cargo test --release -p vantare-compositor --lib referencia_en_png
    python E/referencias/comparar.py <widget>

Con las rutas enteras. Como mucho un **0,2 %** de píxeles distintos en cada foto;
deja el lado a lado y el mapa de diferencias en `E/widgets/<widget>/comparativas`.
`VANTARE_SOLO=<texto>` saca solo las fotos con ese nombre.

Para ver tus escenas con otros ajustes, sin referencia:
`VANTARE_CAPTURAS_WIDGET=<widget>=<carpeta>`, `VANTARE_AJUSTES=<ajustes.json>` y
la prueba `escenas_en_png`.
