# runtime — adquisición y núcleo

## Grabación al arrancar el supervisor — G4b

`vantare` prepara los argumentos del Core una vez, antes del bucle de E/S del
supervisor. Por defecto añade `--series-dir <datos-del-Hub>/recordings`; solo
`general.grabacion: false` en `hub-settings.json` desactiva esa adición. El cambio
guardado aplica al siguiente arranque de Vantare, sin reiniciar el Core en pista.

Un `--series-dir <DIR>` explícito del Core tiene prioridad sobre el ajuste, incluso
si está desactivado: se conserva sin duplicarlo para usos de desarrollo. Con
`--replay` no se añade grabación automática; un directorio ya explícito se conserva.
El fichero ausente activa grabación sin reintentos. Otros errores de apertura o
lectura tienen hasta tres reintentos de 20 ms (cuatro intentos en total); si no
se recuperan, la grabación queda activada. Se admite BOM UTF-8 inicial y hasta
32 KiB de fichero incluidos esos bytes. JSON/campo inválido o fichero mayor activa
grabación. Si no se puede resolver la raíz para grabar, se avisa y continúa sin
grabación automática; el requisito de raíz de la instalación conserva su error.

Instalado usa `<base>/hub`, el mismo `--data-dir` que recibe el Hub; en desarrollo
usa `ipc::paths::Root::hub()`. Los nombres `HUB_SETTINGS_FILE` y `RECORDINGS_DIR`
se comparten desde `ipc::paths`. Un Hub no instalado lanzado a mano con otro
`--data-dir` no verá estas grabaciones: el supervisor no conoce ese override.

## Contrato vigente de licencias y supervisor

[ADR 0102](../../docs/adr/0102-modelo-acceso-nativo.md) fija dueños y compatibilidad;
[services](../services/README.md#contrato-vigente-de-acceso-cuenta-y-store) describe cuenta/Store,
e [ipc](../ipc/README.md#contrato-vigente-de-acceso) los sobres y permisos.
El historial de entregas/gates vive en Git y el handoff; aquí rige este contrato.

`rights::authority`, `catalog` y `verifier` son los dueños únicos. La verificación
y autoridad puras se prueban también en Unix; Owner/host son Windows. Solo
Ed25519 v1 concede derechos; JWS/v2 y su clave Installation están retirados.
Pro/Plus vence en paid_through firmado, Founders/perpetuos carecen de sobre exp.
Los roles temporales se acotan desde emisión: tester 14d, nightly tester 72h,
owner 30d, o antes si termina su asignación. Una v1 sin grants conserva Gratis.

Binding, autoridad y marcador son guardas: el núcleo verifica antes de conceder
y persiste antes del ACK. Daño de binding/clave retirada/formato/firma se aparta
sin reiniciar reloj ni lápida; E/S real se propaga. F4 conserva marcador ilegible
como barrera, sin reescribir una autoridad sana ni repetir diagnóstico; compara
bytes tras dos reinicios. Solo una emisión online verificada puede recuperar.
Una huella local vacía es indisponibilidad, no evidencia contra la caché sana.
El decode de credencial guardada se reutiliza al verificar: no se parsea dos veces.
Los wrappers de comodidad de fixtures no forman parte del producto.

Policy.state es la autoridad: Active/Grace permiten catálogo/módulos; NoCredential,
RecoveryRequired, ClockBehind, Expired, Revoked, Unavailable, UpdateRequired y Unconfigured no
conceden. Gratis puede seguir Active al vencer Pro. signed_until_ms y
grace_until_ms separan firma y margen efectivo, con TTL de dos segundos.
Policy.error es diagnóstico. ClockBehind.until_ms expresa la frontera en pared
(lápida efectiva menos forward_millis), con fecha local para la vía manual.
No se baja una lápida sana ni se reutiliza un candidate para recuperarla.

La actividad Live se decide con `vantare_domain::is_live`, compartido con el
Hub: sólo fuente Live en estado Live; sin cambiar pausa, gracia ni renovación.

Gracia: una hora solo para derechos vigentes al entrar a una sesión Live reconocida.
Se conservan identidad estable, hora original, reloj anti-retroceso y tolerancia
±300s. Paused y Stale de la misma carrera conservan la gracia; no la crean ni
amplían. Salir, cambiar sesión, replay o Logout la descartan. Pausa larga sigue
consumiendo plazo; restaurar exige confirmar la misma identidad de carrera.

El único scheduler es Renewal, con pared y monotónico inyectados. Solo una Session
SignedIn observada admite HTTP automático; Pending/NeedsSignIn/SignedOut no reinician
backoff. Tras renovación se relee AccountPoll, incluso si refresh falló, sin inferir
sesión de errores, expires_at ni Policy. Un login confirmado arma una comprobación.

- Sin plazo firmado: arranque y cada 24h monotónicas desde Verified para cualquier
  catálogo; no hay chequeo inicial duplicado. Reiniciar helper/reconectar Hub no
  reinicia Renewal. Reiniciar supervisor comprueba una vez; no añade persistencia.
- Con plazo: ventana urgente de una hora. Reintentos transitorios 1/2/4/8/15min;
  suelo 1min en los últimos cinco minutos firmados, backoff normal después.
  Verified sin nuevo margen sigue Verified y espera 15min en ventana urgente.
- Compra: ventana 10min con suelo 1min, mismo backoff. Solo Feed fresco confirma.
  Live permite renovación urgente, recuperación o compra; fuera de ellas cierra
  servicios. El helper autorizado durante carrera baja prioridad al fondo; fallo
  deja services-priority-unavailable sin bloquear recuperación.
- ClockBehind frena el automático hasta su frontera. Rechazo definitivo lo frena
  hasta recuperación del usuario; transporte conserva binding y reintentos. Un
  poll pendiente no elimina el suelo. Se registra motivo de omisión solo al cambiar.

La admisión usa Read autenticado del núcleo, sin transferir/installar credenciales
de disco. Consultas requieren Policy fresca; recuperación y Logout siguen
accesibles en denegación con canal autenticado. Abrir helper no concede derechos.
No existe TransferRights. InstallOnline exige una respuesta HTTP nueva y ACK
durable; perderlo olvida esa emisión y pide otra cuando toque, sin repetir acción.
Probe reconecta antes del envío; fallo transitorio/versión no revoca derechos.
Sin Hub, consulta núcleo como máximo cada 30s y cierra helper tras renovar.
El timer conserva la admisión de un login concurrente. Helper termina ante EOF
entre tramas o 5min sin trama; conexión inicial espera al padre, trama parcial falla.

LicenseStatus local devuelve Policy, última Session observada y aviso sin arrancar
helper. null no implica SignedOut. Aviso definitivo/DeviceLimit persiste en memoria
hasta Verified, cierre confirmado o login confirmado; lectura/respuesta perdida
no lo consume y Transient no lo sustituye. Tras reiniciar supervisor desaparece
el aviso remoto; el diagnóstico de Policy permanece. Hub consulta cada 5s y solo
Feed fresco decide derechos. No hay otro bucle HTTP en Hub/helper.


Adaptadores LMU/ACC privados, validación y derivaciones centrales; publicación neutral y supervisor.
El supervisor `vantare.exe` embebe ICON1 desde `build-support`, igual que Hub/UI;
los accesos apuntan al propio EXE también para su icono. `tests/windows_icon.rs`
verifica el recurso ID1 y los bytes de cada tamaño del ICO compartido sin ejecutarlo.

QA #1638: `vantare-grabar-lmu-completo` graba SHM íntegro y REST descubierto en
`.lmu.gz`; `open_replay` admite ese archivo y `vantare-verificar-lmu` produce
DTOs/informe offline por el mismo adapter y Core. [Kit, formato y límites](../../docs/telemetria/grabacion-completa-lmu.md).
Son herramientas de QA privadas; no se incorporan al instalador de producto.

## #1562 · Ocultar fuera de pista

El núcleo publica `state.driving_situation` (Unknown/OnTrack/Garage/Paused/Replay)
por DTO v10, también con demanda vacía. Una grabación `SourceKind::Replay` no
significa replay del juego. Ocultar exige 250 ms de evidencia continua; un status congelado se confirma por
el reloj del núcleo dentro de su vigencia, sin nueva muestra para series/journal. Estado OnTrack explícito,
señal ausente/caducada, silencio de 500 ms y cambio de sesión restablecen visibilidad.
Garage exige una señal explícita de garaje/stall vigente del simulador. Pits,
velocidad <=0,5 m/s y parada nativa no bastan: servicio en carrera y colas paradas
del pit lane permanecen visibles. Señal ausente nunca se infiere del movimiento.

LMU lee mInGarageStall (scoring +507) y la pausa ya confirmada por SHM detenido + REST
reciente/proceso vivo. Un cero borrado en fixtures legacy sin reloj de telemetría
conservado es ausencia, no false. No existe señal de replay del juego verificada en este adapter;
no se infiere de `inRealtime` ni del transporte. ACC usa graphics.status: 1 replay,
2 Live, 3 pausa, con su frescura propia. Sin una señal de garaje verificada no se
oculta ACC por estar parado en pits; physics/graphics/UDP no sustituyen esa señal.
Sin evidencia positiva el resultado es Unknown y nunca oculta.

Ajustes ofrece un único opt-in global, `Layout.hideOffTrack` (false por defecto).
Studio → En pista → Fuera de pista ofrece heredar / siempre visible / ocultar.
`Instance.offTrack` usa inherit/always_visible/hide y participa en el documento,
guardado atómico, conflictos, Deshacer/Rehacer y recarga de overlays. Los layouts v1
anteriores se leen con defaults; binarios anteriores pueden rechazar los nuevos campos.
La política solo afecta LiveScreens; previews Studio/Workshop y entidades permanecen
vivas. No cambia demanda, derechos, adquisición ni posiciones de ventanas.

El pipe live solo acepta v10; lectores guardados siguen aceptando v7/v8/v9/v10.
Las fixtures UI migran únicamente la etiqueta 9→10. Los goldens v9 originales y sus
hashes se conservan: la comparación elimina exclusivamente la nueva metadata y
restablece esa etiqueta, manteniendo cada byte del resto. Tests independientes
protegen situación, transiciones, política y preview. No certifica juego/OBS físicos.

## #1638 · Relojes para avisos

Pulido posterior a #1664: después de caducar, cada bloque LMU necesita dos
avances de su propio reloj separados por menos de 500 ms. Las lecturas
duplicadas no cuentan y un reloj ausente interrumpe esa confirmación. Un tick
aislado seguido de otro congelamiento conserva `Stale`; no se exige la antigua
ventana continua de 2 s. Scoring y telemetría se recuperan por separado.

El lector `.lmu.gz` limita el historial XOR a **64 MiB agregados**, incluyendo
las claves. Rechaza antes de reservar el cuerpo si no cabe; no expulsa fuentes
porque se perdería la base del siguiente delta. Sigue admitiendo hasta 16 MiB
por cuerpo, 256 KiB de metadatos y 512 claves. Los temporales de reconstrucción
y el consumidor son memoria adicional a ese historial; no es una promesa de
RSS total de 64 MiB. Al reducir una fuente libera su reserva anterior.

La energía virtual admite los tokens ASCII de clase Hyper, Hypercar, LMH y
LMDh, sin distinguir mayúsculas y con separadores/sufijos numéricos. La detección
no crea un `String` por frame. Una clase desconocida no hereda energía solo
porque REST incluya `veFraction`; se mantiene `Unavailable`.

El contrato live vigente es DTO v11 (recompilar todos los consumidores).
LMU publica `session.timing.scheduled_end_s` desde mEndET válido y la distancia
longitudinal estimada a la próxima línea de salida/meta desde mLapDist y
la longitud de pista. En boxes o sin geometría válida no hay distancia.
Se conserva el número nativo de sesión en su identidad: cambiar entre dos
prácticas también invalida el REST anterior, aunque avance el reloj.
Las capturas disponibles NO acreditan inicio/final real, fase de salida ni
agenda de próxima sesión; esos campos permanecen `Unavailable`, también ACC.
No se deducen de remaining_s, movimiento, boxes ni llegada de un coche.

## Oráculo de telemetría (#1868, paso 2)

La vista del DTO para el oráculo se construye con `serde_json::Value`, mediante
`ipc::test_support::snapshot_value`. La normalización conserva las excepciones
LMU existentes y elimina por claves los campos posteriores a v9. La feature
`preserve_order` de la dependencia existente se activa solo para tests;
`shift_remove` conserva el orden de los campos restantes y los bytes congelados.
No se regeneran fixtures ni corpus. La prueba con comas y comillas en textos
vecinos caracteriza la retirada de campos anidados sin recortar texto JSON.

## #1881 · Guardas del arnés REST

Los servidores de tests acotan accept, lectura/escritura y espera de finalización
con una guarda de cinco segundos. El join se hace solo tras is_finished; los
sondeos acotados suplen la ausencia de accept/join con plazo en std. El test de
servidor parado mantiene Client::new y sus 750 ms reales y exige que el servidor
espere liberación explícita después del resultado None. Si vence la guarda del
servidor, el test falla; cerrar por guarda no puede hacerlo pasar.

Desde #2514 ese test no exige haber leído la línea GET: el plazo global del
cliente cubre conectar y enviar, así que un hilo sin CPU más de 750 ms hace que
ureq venza antes de escribir y el servidor lea EOF. El banco exige conexión
aceptada por el servidor, socket mudo y abierto durante la espera, resultado
None y plazo agotado; la petición GET la comprueban los bancos de respuesta,
que no llevan plazo global.


## Diagnóstico de frescura — #1868, paso 5

El núcleo usa `domain::freshness::Reason`, sin ramas por simulador. LMU y ACC
aportan el detalle mediante `Adapter::freshness_detail`, también en replay.
El bucle lo añade al registro local junto al motivo neutral; no cambia la foto,
el DTO, la caducidad por bloque, la recuperación, la retención o el plazo Lost.
El presupuesto de alineación del scoring LMU y el TTL SHM de ACC comparten
la constante de 500 ms; conservan sus comparaciones inclusivas/exclusivas.

## Firma de sesión LMU durante silencio — #1868

Un circuito/tipo conocido nuevo solo cambia SessionId cuando vuelve a ser
fiable tras dos avances del reloj. Durante el hueco permanece Stale; REST
compatible con ese circuito nuevo no confirma una pausa de la sesión anterior.
La misma firma conocida permite la pausa confirmada habitual. La ausencia de
metadata no contradice por sí sola una firma anterior. El diseño usa
`Scope::of(Source, &State)`; los lectores guardados v7–v10 se conservan.

## Banco de medición — #1868, paso 10

Las ablaciones normal/no-flows/no-validation/no-both y sus tests viven en
core/bench.rs. El ejecutable de banco requiere la feature opt-in bench; las
pruebas de ablación también se compilan con cfg(test), de modo que siguen en
los gates normales de CI. El Core de producto no contiene
sus dos flags; valida y alimenta journal/series en el recorrido de producto.
El binario normal rechaza VANTARE_MEASUREMENT_MODE antes de abrir derechos o
flujos, en lugar de aceptar una ablación. En el build de banco se conserva el
rechazo de recording y los controles de modo y UTF-8.

Compilar el banco explícitamente por compilar.ps1 con --features bench.
Los tests measurement_modes_* se mantienen en la suite normal de tests y se
repiten junto a la admisión del modo en el build bench. Los goldens y lifecycle
de producto se ejecutan sin la feature bench.
No se añaden dependencias ni cambia el DTO o la política de capacidades.

## Grabación de series (G3 / #1975)

`vantare-core --live --series-dir <DIR>` (también con `--replay`) crea el
directorio y una DB nueva `series-<epoch>-<pid>.duckdb` por arranque. El helper
`vantare-storage` debe estar junto al Core; usa exclusivamente `--create`,
con tres reintentos de nombre si devuelve 3. Sin el flag no hay suscripción.
La cola de 32 chunks nunca espera ready, ACK ni SQL al adquirir; saturación
pierde chunks y deja huecos visibles. Fallos desactivan esa grabación con un
diagnóstico, sin reiniciarla ni parar fotos. Al salir del bucle, incluso con
error, hace flush y finish manteniendo Core vivo. El cierre espera por progreso
(#2871, #2966). Cada respuesta del helper y cada arranque efectivo de un
reemplazo tras pedir el cierre reinician el margen. La espera vence tras 10 s
sin avance o a los 15 s en total (el supervisor da 16 s al Core, #2873).
Una reapertura que supere los 10 s sin responder mantiene la grabación incompleta
con los bloques confirmados intactos (#2948). Con `finished` confirmado, el estado se
publica en ese momento y sin causa, aunque luego haya que matar al helper al
cerrar la base. Si el helper ya ha salido al ir a enviarle `stop`, el fallo
solo se anota por stderr y la grabación cuenta como terminada: `finished`
estaba en disco y `stop` no guarda nada (#2884). Hueco aceptado: si el helper
muere entre guardar `finished` y responder (microsegundos), el Core no puede
saberlo y el estado dice «writer caído» aunque la base esté finalizada.
`finished` solo confirma el cierre si su watermark llega al menos al último ACK
y sus `attempted` son los pedidos (#2905); si no, la respuesta es ilegible:
«writer caído» con el último ACK.
Sin confirmar, solo el prefijo ACK es conocido durable y el
estado lo dice. EOF al morir Core cierra stdin del helper y su conexión;
apagar o cerrar la sesión de Windows puede terminar al Core antes de esos
plazos (ver `series_close.rs`). No modifica el journal `--recording`.

La ruta del helper solo se resuelve cuando hay `--series-dir`; un fallo al
resolverla desactiva únicamente la grabación. Si el helper falla al arrancar
tras suscribir, el muestreo continúa: no se desuscribe el feed. El cierre recupera el proceso incluso si su Mutex
quedó envenenado, para poder matar y recoger al hijo antes de unir el hilo.


### Resumen de sesión y vueltas (D8a-2)

`--series-dir` captura session-open/lap/session-close mediante el tracker puro y
la cola acotada de eventos documentados en [flows](src/flows/README.md#captura-del-resumen-de-sesión--d8a-2--1974).
La posición guardada es la **posición al cerrar la sesión (no acredita el
resultado oficial)**. Si el jugador cambia de coche dentro de una sesión, el
resumen describe el primer coche; los valores de cierre proceden del último.

El tiempo oficial (best_lap_s/last_lap_s del juego) está PENDIENTE DE VERIFICAR
con LMU real; medición en el PC de juego con Isaac. No se capturan Safety Rating,
posición de salida ni X/Y. Un helper lento no bloquea las fotos; cola llena o
el plazo de finish de 1 s pueden dejar vueltas ausentes o una sesión sin sellar.
