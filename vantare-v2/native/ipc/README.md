# ipc — fotos versionadas

## Buzón del Launcher

`launcher::Action` define ALL, id/from_id y la representación serializada; sus
identificadores estables se usan en las decisiones y en `answer-v2`. Las etiquetas
solo se muestran en UI. Una acción desconocida no se acepta como una respuesta.
El estado local es versión 2, incluye running y comparte `launcher::is_fresh`
(3 s, sin aceptar fechas futuras). `launch-v1` conserva su formato. Hub y residente
pertenecen a la misma generación; este cambio del buzón efímero no modifica el
formato ni los campos antiguos de `launcher.json`, que sigue en versión 1.

## Recuperación de documentos — #1869, paso 5

`files::Doc<T>::open_or_quarantine` comparte la lectura acotada y la protección
ante documentos dañados de Hub-layout, Launcher, General y Apariencia.
Si el contenido no se puede decodificar/validar, toma el mismo lock del escritor,
comprueba los bytes y crea una copia durable exclusiva `<documento>.invalid`.
Si existe otra copia diferente usa `.1.invalid`, `.2.invalid`, etc.; una copia
regular idéntica se reutiliza. Nunca sigue un enlace al comprobar esas copias.
El original permanece intacto al arrancar. El documento en memoria usa valores
por defecto y un aviso con el nombre de la copia; al guardar comprueba los bytes
dañados originales con CAS. Si otro editor cambia el archivo, su edición gana.

Una versión desconocida es `Unsupported`, no corrupción: no se archiva ni se
reescribe. Un fallo de lectura, tamaño excesivo o copia fallida también permite
mostrar valores por defecto con aviso, sin habilitar la sobrescritura del archivo
presente. Los permisos y el contenido se pueden reparar fuera de la aplicación
y recargar. No se leen documentos que excedan su límite para intentar repararlos.
Esto no cambia el sondeo de los overlays: conservan el último layout válido.
No se modifica ningún protocolo ni se mueve ninguna raíz de datos.


## Documentos locales — #1869, paso 4

`files` comparte lectura acotada y guardado entre Launcher, layout, Engineer y
Workshop. Rechaza componentes `.env*`, toma el lock del SO, intenta retirar únicamente
temporales numéricos del mismo documento, escribe y sincroniza un temporal
exclusivo, lo cierra y renombra sin borrar primero el destino. `Observed`
compara los bytes antes y después (`None` solo permite crear); `Replace` conserva la espera entre guardados
de Workshop. Solo el layout pide `.bak`. Los nombres legacy de hermanos JSON
se conservan para extensiones personalizadas. Un editor externo debe respetar
el lock: la segunda comparación reduce la carrera, pero no puede excluirlo.
`Error` distingue conflicto, ocupado, tamaño, entorno e I/O. La fachada
`launcher::files` conserva los helpers String read/save y el límite por llamada: el documento
de Strategy del Hub admite sus archivos de migración de hasta 12 MiB.
El repositorio de Strategy conserva su escritor propio.

La limpieza de huérfanos es best effort: un error de borrado, enumeración o
inspección se registra y no impide intentar el guardado con otro temporal.
Los errores de lectura incluyen la ruta y el límite; Engineer conserva el aviso
«Engineer supera 64 KiB». `Kind` clasifica conflictos sin interpretar mensajes;
`Failure` conserva kind y texto al clonar un error para UI. Testing Center,
Ajustes, Launcher, Calendario, Strategy y Engineer mantienen ese tipo hasta el
diagnóstico/presentación. El diagnóstico sanitizado recibe solo el kind.
La fachada String sigue para consumidores que solo muestran el error;
`save_with_limit` devuelve el error tipado para quienes necesitan clasificarlo.
`Busy` significa guardado en curso y nunca se clasifica como `Conflict`; no ofrece
recargar ni descartar un borrador pendiente. `Failure` solo expone kind y Display,
sin Deref a texto. Los fallos de crear, bloquear y reemplazar incluyen el destino;
TooLarge incluye ruta y límite.

Cambios intencionados del paso 4: `layout.show.json.bak` ya no se escribe
(la solicitud es estado derivado); hide sigue retirando copias antiguas.
Freshness recupera la carpeta temporal del sistema (`%TEMP%` en Windows)
para `Vantare/native/logs` solo si falta la base. Una raíz relativa o la falta
de override QA en tests siguen siendo errores y no usan ese fallback.

## Rutas locales — #1869

`paths::Root` posee el cálculo de base, native, Hub por defecto, layout,
Engineer, Launcher, Services, rights y logs. Sus métodos solo producen rutas;
los dueños de documentos conservan lectura, guardado y flags explícitos.
Errores tipados distinguen base ausente, ruta relativa, plataforma y guard QA;
la conversión a `io::Error` conserva su clase. La política de plataforma y la
defensa de tests están en [native](../README.md#rutas-locales--1869-paso-3).
No cambia ningún DTO ni la raíz física del Hub del paso 10.

## Registro de frescura — #1868, paso 5

`freshness.log` conserva una línea por transición de estado/capacidades.
El motivo usa el vocabulario neutral de domain y `detail` contiene el diagnóstico
opcional del adaptador. La UI no inventa detalles que no recibe por el pipe.
La raíz del registro y la política de fallos de escritura se conservan.

## Contrato vigente de acceso

Tres versiones independientes: servicios v19, control v7 y fotos v11. Se comprueba
la versión antes del esquema estricto, también la Policy anidada. Desajuste es
VersionMismatch/transitorio, sin revocar; un peer antiguo que cierra sin responder
puede dar desconexión genérica. El launcher usa services de su misma generación;
mezcla nuevo-services/viejo-núcleo no soportada. Instalador valida conjunto/hashes.
No se negocian permisos ni se distribuyen EXE sueltos. [ADR 0102](../../docs/adr/0102-modelo-acceso-nativo.md).

Control v7 publica Policy.state: Active/Grace permiten catálogo y módulos; los
demás estados deniegan. Gratis puede seguir Active al vencer Pro. signed_until_ms
y grace_until_ms separan firma/margen efectivo; TTL 2s. Policy.error es diagnóstico;
Policy::denied es el constructor conservador. ClockBehind.until_ms está en pared
(lápida efectiva menos forward_millis) y el aviso manual muestra fecha local.

Solo runtime::rights verifica firma y claims. InstallOnline transporta credencial
HTTP fresca; Install se conserva por compatibilidad de control, nunca como replay
de services desde disco. Imagen, nonce, secuencia y permisos de mutación se
mantienen. Rechazos firma/subject/device: rights-credential-invalid, clasificado
InvalidCredential y Version/Transient en services. REJECTED conserva lápida,
denegación y caducidad; iat conserva UNAVAILABLE/Clock. El lector v7 congelado
trata la etiqueta nueva como UnknownLegacy/Transient; su SHA-256 se verifica.

Services v19 no tiene TransferRights. Un peer anterior se rechaza antes del comando
retirado/esquema; declarar v19 con ese comando es Protocol, sin revocar. Solo los
actos explícitos Logout, cambio de identidad y DeviceReset invalidan derechos.
Account.session es enum cerrado SignedOut/SignedIn/NeedsSignIn/Pending; no concede
permisos. AccountCancel abandona OAuth/FAPI y conserva cuenta/derechos. Reply no
transporta tokens; AccountEmail/LoginLink redactan Debug.

LicenseStatus es local al supervisor: Policy, última Session observada y aviso,
sin arrancar helper. null no implica SignedOut. Aviso definitivo/DeviceLimit vive
en memoria hasta Verified, cierre o login confirmados. Transient/lectura/pérdida
de respuesta no lo consumen. Policy conserva diagnóstico tras reiniciar supervisor.
Solo Feed fresco confirma derechos/compra; scheduler único en
[runtime](../runtime/README.md#contrato-vigente-de-licencias-y-supervisor), presentación
[Hub](../hub/README.md#contrato-vigente-de-acceso-y-cuenta).

No cambian formatos activos de cuenta/binding/authority/guardias. Los restos
candidate/pending se apartan sin leer al arrancar, conservando rollback aislado
v17/pre-NeedsSignIn (`scripts/license-generation-rollback.ps1`). La compatibilidad
se conserva por la posible RC9; no se retiran lectores de disco ni fixtures aquí.
Historial/versiones anteriores: Git y [evidencia](../../docs/vantare-program/license-simplification-evidence.md).


DTO explícito, transporte autenticado y demanda; la versión de foto es independiente de servicios y control.

MailConsent confirma el endpoint native-mail-consent, nunca un flag local.
El protocolo de MailConsent no transporta correo, identidad ni tokens.
BillingProduct incluye Founders y CatalogAccess distingue su catálogo; ningún
mensaje transporta tokens ni negocia permisos con una generación anterior.

## #1562 · Ocultar fuera de pista

DTO v10 añade `state.driving_situation` a fotos completas y parciales, también
con demanda vacía. Campo ausente se lee Unknown; valor desconocido se rechaza.
En la entrega original el pipe live admitía v10; #1638 lo eleva a v11.
Los lectores guardados aceptan v7/v8/v9/v10/v11
sin reescribir originales. Servicios y control mantienen sus versiones propias.
Ver [contrato y señales](../runtime/README.md).

## #1638 · Avisos de sesión

DTO v11 añade los siete campos de `Session.timing` al grupo `SessionInfo`.
El cable solo negocia v11: hay que recompilar Core, Hub y overlays juntos.
Los lectores explícitos de datos guardados aceptan v7–v10 y convierten estos
campos a `Unavailable`; no cambian los archivos originales. Los tests y la
geometría demo usan ese lector de fixtures, nunca el pipe productivo.
Contrato, relojes, límites y conexión con #1653:
[`session-alerts-contract.md`](../../docs/telemetria/session-alerts-contract.md).

## #2933 · Aviso de grabación en la foto con demanda

`Message::DemandSnapshot` admite `recordingEvent?: { startedAtMs: number,
state: "degraded" | "stopped" | "notStarted" }`, en la envoltura y fuera de
`SnapshotDto`. El cable sigue en v11 y, sin aviso, los bytes son los de antes.

`degraded` es una grabación que sigue con tramos perdidos; `stopped`, una que se
ha parado; `notStarted` (#2953), una que se pidió, ha fallado del todo y no ha
guardado ni un bloque. Es un estado propio porque cambia lo que se le puede decir
al piloto: un lector anterior lo descarta en vez de afirmar que lo guardado se
conserva. Los overlays Rune ya lo pintan; el Core todavía no lo emite.

Canal (#2932): `Publisher::set_recording_event` fija el aviso vigente, que viaja
con cada foto publicada desde entonces; el consumidor lo recibe en
`Photo::recording`, foto a foto. `Photo::full`, la foto sin demanda y las copias
locales de silencio o incompatibilidad llevan `None`. El emisor es el Core
([grabación](../runtime/src/flows/README.md)); el consumidor son los overlays
Rune (los GPUI no lo pintan). `startedAtMs` es la época de la grabación, que no
siempre coincide con la hora del nombre del archivo: no sirve para emparejar el
aviso con las filas del catálogo.

La lectura es tolerante, porque no subir la versión solo funciona si cada lector
acepta lo que no conoce:

| Lo que llega | Lo que lee este lector |
| --- | --- |
| Campo ausente o `null` | Sin aviso |
| Campo nuevo dentro del aviso | Se ignora; el aviso se conserva |
| Estado desconocido | Se descarta el aviso; la foto se conserva |
| `startedAtMs` ausente o inválido, u otra forma | Se descarta el aviso; la foto se conserva |
| Campo `recordingEvent` repetido; un número fuera de rango (`1e400`, 401 dígitos); más de 128 niveles de anidamiento | **Se rechaza la foto entera** (#2952) |

La última fila es una excepción conocida: el lector pasa por `serde_json::Value`
y esos cuatro marcos fallan antes de poder descartar el aviso. Ningún productor
serde los emite y el Core es de confianza; el lector de nightly sí los aceptaba.
No merece tocar el código ni activar `raw_value` para tres de los cuatro casos.
Cubierto por `v11_four_odd_recording_event_frames_still_reject_the_whole_photo`.
Si un campo futuro cambia el significado de `state`, hace falta un estado nuevo o
pasar a IPC v12.

Un aviso descartado equivale a uno ausente. **La ausencia no afirma nada**: quien
consuma el aviso no puede deducir de ella que la grabación va («Grabando») o que
está entera («Completa»).

Para el emisor (#2932): el aviso solo viaja en las fotos de suscriptores con
demanda y el suscriptor conserva solo la última foto, así que debe repetirlo en
cada foto mientras dure la situación.

## #1868 · Caracterización y frontera compartida (pasos 0–1)

Las fronteras actuales no son equivalentes. Los tests conservan esta tabla
antes de consolidarlas; «reinicia» significa descartar memoria anterior:

| Cambio | Trackers | Retención en pausa / situación | Journal SessionChanged | Hidratación IPC |
| --- | --- | --- | --- | --- |
| SessionId | reinicia | reinicia | sí | reinicia |
| Coche jugador | reinicia | reinicia | no | si se entrega identidad |
| Circuito / tipo | conserva | reinicia | no | conserva |
| Fuente | conserva | reinicia | no | conserva |
| Situación | conserva | conserva | no | reinicia |

El orden de coches no cambia la frontera IPC; cambiar sus IDs sí, cuando se
entregan. El test de pipe `driving_situation_changes_keep_the_demanded_pipe_connected`
reproduce la reconexión en el commit previo de tests del paso 0. El paso 1 lo
activa como regresión: `Boundary` compartida fuerza toda la demanda al cambiar
de situación, también si la fuente sigue en Live. No cambia el DTO v11.
Usa demanda de 16/250 ms y una señal centinela a 5 s para observar reconexiones
sin inferirlas de un umbral de latencia. El test puro fija la cadencia a 16 ms.
La revisión P3 añade Flags a 0 ms como barrera: se espera la revisión exacta
antes de publicar otra, sin sondeos de 16 ms ni fotos rezagadas. Un emisor
`test-support` con máscaras explícitas comprueba completa→parcial después de
rehidratar: llega el reloj nuevo y se conserva la señal lenta de la nueva
situación. Usa el codec/suscriptor reales y cierra su hilo y pipe al terminar.
La pausa se prueba con pipe real hasta `Overlay::project_snapshot`, llamada
desde `Overlay::ingest`; no acredita una ventana GPUI ni una sesión física.

## #1868 · Conversión y reparto únicos (paso 3)

`signal_fields!` en dto.rs declara una sola vez qué campos lleva cada señal.
Genera la selección, la restauración y la presencia de datos de coche/jugador.
Las identidades y metadatos del sobre siguen viajando siempre. La conversión
completa usa la misma selección con toda la demanda; la lectura por valor
pide prestado el DTO al único decodificador, sin clonarlo entero. Se conservan
los tipos y atributos serde de v11, los lectores guardados y los bytes del cable.
La compilación impide omitir o repetir un campo al construir cada DTO; los tests
comparan las cuatro calidades con el original y ejercitan rehidratación y JSON.

## Seguimiento #1869, paso 6

`files::future_version` centraliza la comprobación de versión desconocida de
Launcher, layout del Hub, Apariencia y el documento agregado. No determina la
validez del resto del esquema. Un número desconocido se conserva como Unsupported;
un tipo inválido es InvalidInput. Los errores CAS incluyen la ruta del documento
y siguen clasificados como Conflict, sin comparar mensajes.

Hasta el paso 8, un campo nuevo con igual version puede ser rechazado por un
lector estricto y archivado como corrupción. Por este riesgo de rollback,
reducedMotion NO se añade al layout en 6. Store v2 publica appearance.json como
espejo temporal solo al guardar Apariencia por acción del usuario.

## Series compartidas — #1974, paso 3

`ipc::series` posee LapSample/LapBlock, SeriesChunk, codec v1 y SeriesAnalysis.
Es código puro movido desde runtime sin cambios de formato, topes ni cálculo.
`runtime::flows` conserva los nombres públicos mediante reexports; adquisición,
feed y procesos siguen en runtime. `serde_json/float_roundtrip` se activa aquí
para conservar los f64 del golden LMU, incluido el caso de un ULP.

## Observación opt-in de cuenta (#2089)

`Feed::connect` y los sobres de control v7 permanecen iguales. Solo
`Feed::connect_account` consulta además `ReadAccountSession`, en el mismo hilo
existente, y recibe `account_session::ControlResponse`. La generación aleatoria
procede de Owner, no de Services, de la cuenta presentada o de Policy.revision.
No concede derechos ni persiste entre reinicios. Ausencia/fallo retira la
observación; un núcleo antiguo se consulta una vez por época y conserva Read.
`AuthorityLink` solo contiene pipe e imagen, nunca el nonce mutador.
Los DTO congelados en tests verifican los bytes legacy de control y Services.

## Lanzamiento comprobado (opt-in)

`launch-v2` fija request aleatorio, instancia del residente, ID de perfil, SHA-256
completo de launcher.json y generación capturada al armar. El residente consume
una vez el buzón, deduplica mientras el recibo siga en el anillo y comprueba la
instantánea y cuenta/política al aceptar. `launch-v1`, control v7 y Services v20
mantienen sus sobres. Solo RevisionCheckedLaunch permite usar el camino nuevo;
no hay fallback. Received(Accepted/Rejected) y Finished comparten el anillo de 32;
hueco o reinicio implica Unknown, nunca éxito supuesto.

La consulta al aceptar usa un único RPC con plazo total monotónico de unos
750 ms, también ante lecturas parciales. No usa connect_ready, retries, nonce ni
un hilo nuevo. El Feed opt-in conserva su caché por época contra autoridades
antiguas; consumir una petición no inicia un sondeo ni un bucle de diagnóstico.

Los rechazos launch-v2 también consumen huecos del único anillo de 32 eventos. La lectura no consume; una ráfaga de rechazos puede desalojar recibos o terminales. Sin recibo retenido (también tras reinicio o descarte sin extensión) significa **Unknown**, nunca éxito. El anfitrión debe conservar esta semántica.

## Revisión de confianza de perfiles importados (#2579)

`launcher::review` arma las páginas que se firman al confiar. Host y residente las
calculan igual, así que su hash coincide. Los invisibles y las letras o signos que
imitan a los latinos se muestran como `[U+XXXX]`, con un aviso en la cabecera.
El marcado vive en `review/confusables.rs`, con tablas cortas y sin dependencias.

`review_pages` devuelve `Err(ReviewError::Blocked(motivo))` y no se ofrece
«Confiar» si la ruta del programa:

- no tiene una **extensión ASCII alfanumérica**. La extensión es lo que va tras el
  último punto ASCII del **último segmento** (tras el último `\` o `/`). Bloquea si
  falta (`steam·exe`, `steam。exe`, `steam`), si está vacía o si tiene algo que no
  es ASCII alfanumérico (`steam.ехе`). `.exe`, con punto inicial, sí es extensión.
  Una barra final deja el segmento vacío, así que también bloquea. Lo mismo pasa
  con una unidad o un recurso compartido sin archivo (`C:`, `C:\`, `D:x`,
  `\\servidor\carpeta`). Una ruta vacía sigue siendo «no disponible»;
- lleva un punto o una barra que imitan a los ASCII;
- termina en espacio (cualquier blanco Unicode) o en punto, o lleva `:` fuera de la
  unidad (`C:`, `\\?\C:`). Windows recorta lo primero y `::$DATA` abre el mismo
  archivo.

Consecuencias:

- Un programa sin extensión, o con extensión no ASCII o con símbolos, bloquea
  siempre, también uno legítimo: `игры.рф`, `game.café`, `app.appref-ms` o
  «Сезон 1.Этап 2» como último segmento.
- `CreateProcess` ejecuta un programa se llame como se llame. Por eso no basta con
  marcar: `steam·exe` (U+00B7) se ve como `steam.exe` y no tiene extensión.
- Las páginas que se firman solo existen si ningún paso se bloquea.
- Un nombre corto 8.3 (`STEAM~1.EXE`) pasa, aunque sea el alias de un nombre largo
  que sí bloquearía.
- Las carpetas con nombre no ASCII o con punto no bloquean (`C:\Игры\game.exe`,
  `C:\Games\café.v2\x.exe`).
- No se recorta nada por el final antes de mirar la extensión: recortar nunca
  añadiría un bloqueo y sí quitaría alguno. Por ejemplo, `steam.exe` seguido de
  U+200B es otro archivo, que Windows ejecuta igual, y bloquea porque su extensión
  no es ASCII.

### Programas ya abiertos (#2584)

La política efectiva se aplica a todo el perfil y se muestra en cada paso:

| Política | Línea de la revisión |
| --- | --- |
| Reiniciar | Si ya está abierta: la reinicia si la abrió Vantare |
| Usar | Si ya está abierta: la usa |
| Preguntar | Si ya está abierta: te pregunta |

El mensaje privado lleva el valor de la política. Los mensajes antiguos sin
ese campo conservan sus páginas y su digest. Un valor nulo equivale a un
campo ausente. Si llega un valor desconocido, la revisión queda no disponible
y no se puede confiar. Las rutas bloqueadas se comprueban primero.

La línea cuenta en el presupuesto de 76 columnas, 26 líneas y tres páginas.
En los mensajes nuevos se reserva también el salto en blanco entre la
cabecera y los pasos, que el cálculo anterior omitía. En el caso de prueba
con rutas cortas, 12 pasos llenan la última página justo hasta la línea 26 y
una línea más da `TooLong`. Trece pasos cortos que cabían sin el aviso dejan
de caber. El documento sigue admitiendo hasta 128 pasos. Si el perfil excede
la capacidad de la revisión, el Hub avisa y no ofrece «Confiar».

El host liga el ticket al digest de las páginas y vuelve a calcularlo antes de
entregarlas y al confirmar. Si cambia, invalida el ticket. El residente también
recalcula el digest y rechaza una aprobación que corresponda a otras páginas.
La huella que guarda Launcher al confiar es la del perfil y sus comandos
efectivos. Los perfiles ya confiados para esa misma huella siguen confiados.

### Motivo del bloqueo (#2881)

El error dice por qué, con una lista cerrada (`BlockedReason`):

| Motivo | Cuándo | Ejemplos |
|---|---|---|
| `Lookalike` | La ruta lleva, en cualquier parte, un punto o una barra que imitan a los normales o uno de los **puntos que explican** (ver abajo), o el **nombre del archivo** (el último segmento) tiene una letra marcada como imitación. | `steam․exe` (U+2024), `steam·exe` (U+00B7), `C:\Juegos∕steam.exe`, `steam.ехе` |
| `UnusualPath` | Todo lo demás que bloquea. | `steam`, `app.appref-ms`, `game.café`, `игры.рф`, espacio o punto final, `::$DATA`, barra final |

- La letra del nombre se mira dos veces: dentro de la ruta y con el nombre solo.
  Así `C:\Users\Иван\steam.ехе` sigue siendo una imitación aunque la carpeta esté
  en ruso, y `C:\Games\АСС` también, porque el texto latino de la ruta la delata.
  La contrapartida: un nombre hecho entero de letras que imitan junto a algo
  latino («хор.appref-ms») cuenta como imitación aunque la carpeta esté en ruso.
- Una letra que imita en una carpeta, con un nombre limpio, no basta. Un guion que
  imita no es un punto, una barra ni una letra.
- **Puntos que explican** (#2903): U+00B7, U+0387, U+2027, U+22C5, U+FF61, U+3002
  y U+30FB. Se usan en nombres legítimos (kana, chino, el «l·l» catalán), así que
  **ni bloquean ni se marcan**: `ゲーム・ランチャー.exe` sigue limpio. Solo cambian
  el motivo de una ruta que ya se bloquea. La contrapartida: una ruta legítima
  que se bloquea por otra cosa y lleva uno de ellos también sale como imitación.
  U+0323 (punto combinable bajo una letra) no cuenta: es un acento vietnamita y la
  letra precompuesta no lo lleva, así que la misma ruta daría dos motivos.
- El motivo **no cambia** qué se bloquea, las páginas, el hash que se firma ni el
  residente, que rechaza la confianza ante cualquier error. El perfil no se borra
  ni cambia.

### El bloqueo gana a los demás errores (#2903)

Si algún paso está bloqueado, `review_pages` devuelve `Blocked` con el motivo del
**primer paso bloqueado**, aunque antes (o en el mismo paso) haya una ruta vacía,
una ruta o unos argumentos demasiado largos, demasiados pasos o un mensaje de más
de 64 KiB. Así quien prepara el perfil no elige qué explicación se ve. Solo ganan
al bloqueo los casos en los que no hay una ruta que juzgar:

| Caso | Resultado | Por qué |
|---|---|---|
| Mensaje de más de 128 KiB (`MAX_STATUS_BYTES`) | `TooLong` | No cabe en el estado del residente; no se lee. |
| Mensaje que no se puede leer (JSON roto, campos de más, ruta `null`) | `Unavailable`, o `TooLong` si pasa de 64 KiB | No hay rutas. |
| La única ruta sospechosa mide más de 260 caracteres | `TooLong` | Nunca se ha juzgado: juzgarla cambiaría qué se bloquea. |
| Ruta vacía y ningún otro paso bloqueado | `Unavailable` | No es una ruta bloqueada. |

En el anfitrión sigue por delante lo que ya exigía para revisar: sin cuenta,
permiso o `checkedAnswer` la pregunta sale como `unavailable`. En ningún caso se
ofrece «Confiar».

## Documento y fotos de overlays — ADR 0110, PR 3 (#2333)

`layout` posee Layout/Instance, demanda del documento, normalización, Document y
Presentation. Los campos, versiones, serialización y escritura CAS se conservan;
`Document::initialize_with` recibe el diseño inicial calculado por cada renderer.
La fachada UI conserva `Document::initialize(monitor)` y los tamaños GPUI actuales.
`widget_demand::SettingsDemand` posee las señales de cada familia, reexportadas
desde UI. Standings ya pedía en la unión base todas las señales de sus columnas;
se conserva esa unión y los mismos pies sin depender de la configuración GPUI.
Un oráculo del camino anterior compara la demanda; el esquema del escritor anterior
compara bytes en fixtures y todas las familias, también con preserve_order.
`source` conserva transporte, plazos, cola latest-wins y escenas sintéticas;
flume 0.12 se mueve con ese código (ya estaba en UI y Cargo.lock).
El lock aislado Rune añade flume/futures-sink/spin en las versiones existentes
del producto; no se añade ni actualiza ninguna biblioteca del repositorio. `motion_policy` lee la apariencia legada. Nada crea ventanas ni GPU.
