# Anfitrión del Hub web — ADR 0107 / VANTA-138

Proceso Rust que no compila ni enlaza GPUI y conserva la identidad `vantare-hub.exe` ante el núcleo.
Cargo produce `vantare-hub-host.exe` para evitar colisionar con el Hub congelado;
la preparación de QA lo copia como `bin/vantare-hub.exe`. Todavía no sustituye al
Hub distribuido. No cambia el núcleo, sus servicios ni sus derechos.

Electron se instala en `hub-ui/vantare-hub-ui.exe`, junto a `bin` dentro de la
generación. Solo en debug o con `qa-e2e` se admite `VANTARE_HUB_UI` con una ruta
absoluta de QA; `dev` usa el Electron local de `hub-web`. Release sin ese feature
exige la interfaz incluida en la generación instalada. El renderer no recibe
rutas, credenciales ni acceso directo al sistema de archivos.

## Puente y ciclo de vida

El experimento de stdio en Windows y la alternativa están conservados en
`D:/VantareServer/evidence/hub-web/stdio-probe`. Se usa el plan B: pipe privado,
nombre aleatorio, ACL del usuario actual, rechazo de clientes remotos, primer
servidor exclusivo y comprobación de PID e imagen del hijo. La autenticación
usa un valor aleatorio de un solo arranque que Electron elimina del entorno
antes de crear el renderer. No se registra el valor.

La constante [`VERSION`](src/protocol.rs) indica la versión actual del puente.
El formato es JSON precedido por longitud u32 little endian, máximo 1 MiB.
Cada pantalla aporta su contrato en `src/protocol/modules/<id>/`.
`build.rs` descubre los módulos y ensambla enums, modelos, estado y tabla de
despacho sin índices versionados. El exportador usa `ts-rs = 12.0.1` y escribe
un TypeScript y un corpus por módulo; los tests comparan esos archivos con Rust
(y rechazan módulos sobrantes), comprueban la cobertura del wire y un único
handler por solicitud. Los dos extremos validan los mensajes. Instrucciones y
firmas en [screen-contracts.md](../../hub-web/docs/screen-contracts.md).
El núcleo simulado comparte el contrato y solo se activa explícitamente en una
interfaz sin empaquetar o en la copia QA. `hello` y `ready` pertenecen al proceso
principal: el renderer solo puede enviar solicitudes, suscripciones y respuestas
de cierre. El corpus generado de todas las variantes se valida también en Vitest.
Las listas de métodos, temas, paletas, zoom y rangos proceden de Rust.
`ts-rs` solo se compila en tests o con el feature `bindings`.

El hijo nace dentro de un Job Object con `KILL_ON_JOB_CLOSE`, mediante el atributo
Win32 de creación de proceso. Si el supervisor termina al anfitrión, Windows
termina también Electron y sus descendientes. Una salida incluso correcta antes
de autenticar el pipe es un error de arranque, no un cierre limpio.

El anfitrión abre las fotos con demanda vacía, los derechos con `Feed` y los
servicios del supervisor con `Probe`. Con demanda vacía el pipe de fotos solo
entrega latidos (la fuente conectada usa la segunda suscripción descrita abajo):
Live se lee de `Policy.live` en el Feed autenticado, calculado por el núcleo con
el predicado oficial de dominio. Una desconexión retira la conexión y los
derechos de la vista; no concede permisos por ausencia de datos. Las operaciones
no idempotentes no se reenvían automáticamente. `--control-stdin` conserva el
cierre por EOF. Electron confirma el cierre cuando terminan las solicitudes
pendientes; un error de guardado solo puede cancelar el cierre por ventana. Live descarta
la intención pendiente y permite cerrar. En EOF el
anfitrión aplica un límite de dos segundos para un renderer bloqueado. Una
entrada en Live cierra el Hub. `hub-ready` solo se publica tras mostrar la ventana.

El código de salida del anfitrión decide qué hace el supervisor:

| Cierre | Salida | Sesión |
| --- | --- | --- |
| Reinicio para actualizar, aceptado | 10 | se para para reiniciar |
| Entrada en Live | 11 | sigue; solo se cierra el Hub |
| X de la ventana con la fuente conectada | 11 | sigue; solo se cierra el Hub |
| X sin fuente, o EOF del supervisor | 0 | se para |

El 11 de la **entrada en Live** se fija al pedir el cierre: vale aunque Electron
no conteste, salga antes de que se lea su respuesta o se rompa el pipe (#2934).
El EOF del supervisor lo sustituye por 0.

Ningún 11 sale con el supervisor ya parando, que lo ignoraría y esperaría a un
Hub que ya no está (#2940). Con `--control-stdin` el anfitrión vuelve a mirar el
EOF al acabar el bucle y otra vez tras liberar la sesión y Electron; si el
supervisor ya soltó stdin, sale con 0. Solo queda fuera el instante en que el
proceso termina.

El código de la **X** se decide al **confirmar** el cierre, no al pulsarla: al
aceptar el usuario, o al irse la interfaz antes de que se lea esa respuesta
(#2935). Un veto lo retira.

«Fuente conectada» es la regla del Hub GPUI: fuente real que no está en
`Waiting` ni `Lost` (incluye `Live`, `Paused` y `Stale`); también basta
`Policy.live`. El anfitrión la lee con una **segunda suscripción** de fotos,
aparte de la que Inicio enciende y apaga: pide solo `SessionInfo` a 1 Hz (un
cambio de estado llega al momento), ocupa una de las 8 plazas del núcleo y se
cancela al salir. Un pipe callado durante su plazo de E/S (5 s) cuenta como
fuente perdida **hasta la siguiente foto**: un latido no basta, porque puede
venir de un núcleo reiniciado sin juego, que no publica ninguna (#2940). Si el
pipe calla su plazo, el lector se reconecta solo; tras reconectar, un núcleo con
datos le manda una foto y vuelve a «conectada»; uno reiniciado sin juego no manda
ninguna. Si lo que se para es el hilo lector del anfitrión (N3, #2946), el pipe no
calla, no hay reconexión y sigue «perdida» hasta la siguiente foto. El silencio se
mide con el reloj de la sesión y solo mientras el anfitrión mira: un salto de 2 s
o más entre dos consultas (un PC suspendido) no cuenta.

## Arranque instalado y confirmación (P6, #2785)

Electron envía `ready` una sola vez, cuando se cumplen tres cosas: la ventana
ya se pintó (visible o minimizada), el renderer recibió el puerto con el `hello`
y el contenido real se montó. Lo último lo avisa `vantare:mounted`, que el
preload envía desde `HubMounted` y main solo acepta del marco principal de
confianza; una navegación lo olvida. `HubMounted` está en el Shell, en la pregunta de
privacidad, en la bienvenida y en la puerta de cuenta en cuanto tiene datos;
no en la carga de ajustes ni en los errores de privacidad o bienvenida. Si ese
contenido falla al montar, no hay confirmación y la raíz revierte al vencer su
minuto.

**Lo que no cubre.** La puerta de cuenta avisa en cualquier estado, también
«comprobando», cierre de sesión o error: si el núcleo responde tarde
(`Reply::Closed` no marca la sesión como comprobada) o con error, exigir otra
pantalla revertiría una versión buena, incluso en bucle. Como el anfitrión
empieza en «comprobando», en el caso habitual (usuario con sesión) la
confirmación llega antes de montar el Shell: **un Shell que falle en su primer
montaje no revierte la actualización**. Tampoco la revierte un fallo
posterior al primer montaje. Con una
versión de protocolo distinta no se envía nunca. El anfitrión rechaza `ready`
antes de un `hello` compatible y solo escribe `hub-ready` con el token de este
arranque (32 hex), una vez y de forma atómica. Si tras mostrarse la generación
sigue pendiente más de un minuto, el anfitrión se detiene; antes de mostrarse,
solo la raíz decide. No cambian el cable (v70), el minuto, el residente, los
servicios ni los derechos.

Un `vantare-hub.exe` instalado abierto a mano se redirige a
`Vantare.exe --root -Root <raíz>` con la raíz como carpeta de trabajo, sin
token, datos ni modo de arranque heredados; una segunda redirección se rechaza.
«Iniciar minimizado» solo se aplica cuando arranca Windows (`--background`).
Al terminar la sesión no queda ningún proceso de la interfaz: el Job Object
termina también los auxiliares que sobreviven al proceso principal.

Si la confirmación diera falsos rollbacks en máquinas lentas, se revierte el
cambio de `hub-web/src/main/index.ts` (volver a enviar `ready` en
`ready-to-show`) y sus tests; no hace falta tocar Rust ni el lanzador.

## Geometría de Studio (ADR 0109, v37)

`studio.geometry` acepta mover, redimensionar, anclar, volver al tamaño automático
y bloquear la proporción. `studio.canvas` elige monitor o resolución propia;
`studio.add.at` es una posición opcional de la esquina superior izquierda. Todas
las posiciones del contrato son locales al lienzo; el anfitrión las convierte a
las coordenadas globales del documento. La vista publica el lienzo, posición,
tamaño automático o explícito, proporción y si el rectángulo sale del lienzo.

Cada gesto terminado envía una sola orden con `baseRevision`: reutiliza el CAS,
el conflicto tipado y deshacer existentes. Una orden sin cambios no crea historia.
Live y los derechos se comprueban antes de editar. Las partes desconocidas del
documento se conservan; restablecer un componente con datos desconocidos devuelve
`Protected` antes de borrarlos. Las medidas conservan fracciones de píxel lógico.

El monitor sigue la selección del Hub congelado (primer widget visible, después
monitor principal), con su escala DPI; no se crea una ventana. Los tests inyectan
monitores y no consultan dispositivos gráficos. Falta comprobar la disposición
real de varios monitores y escalas en el PC de juego. Las funciones Rust del imán,
ocho tiradores, anclas y teclado exportan `studioGeometryCases` y límites para los
tests de Electron. Hasta que su UI incorpore esas funciones contrastadas, el mock
rechaza las nuevas órdenes con `Unsupported`, sin simular un guardado correcto.
Esta entrega no inicia ningún pintor ni implementa preview.

El monitor del lienzo queda fijado durante la sesión de Studio: mover el primer
widget a otro monitor no cambia el origen ni recoloca los demás. Resize rechaza
un tamaño que requiera corrección de límites o proporción, conservando así la
posición solicitada solo cuando el tamaño es válido. La tolerancia absoluta de
geometría es `studioGeometryLimits.epsilon` (1e-7 píxeles lógicos): evita escrituras
por deriva de coma flotante. Los aspectos extremos se llevan a la proporción
representable más cercana entre los límites de tamaño. Mover y empujar comparten
el límite local ±100000. El PR2 web DEBE contrastar `studioGeometryCases`, con
comparación exacta o esa tolerancia documentada; no basta con exportar los casos.

El monitor del lienzo permanece fijado durante la sesión. Cada lectura contrasta
sus límites y escala con la lista viva; si ya no está, Studio queda Protected en
vez de cambiar de monitor o conservar un origen desconectado. Un resize que solo
redondea el tamaño al pasar por f32 conserva los bytes y no añade deshacer.

## Monitor detectado en Studio (v41)

`StudioView.monitor` publica solo `{width, height}` del monitor fijado en la
sesión, separado de `canvas`. Elegir un lienzo personalizado no cambia esos
datos. Son las mismas unidades lógicas que el lienzo y los overlays, con el DPI
resuelto por Rust; el renderer no calcula la resolución desde el preset.
Si el monitor fijado desaparece o no hay observación válida, vale `null`; Studio
permanece Protected y no cambia a otro monitor ni conserva un tamaño viejo.
No se publican identificadores, nombres, rutas ni coordenadas globales.
`studioMonitorCases` contiene casos de monitor, preset, DPI y desconexión para
los tests de Electron. La lectura no escribe el diseño ni añade deshacer.

## Cola de servicios

D060 conserva el comentario de los cuestionarios: la vista publica `note` y
`testing.answer` acepta `note?: string` (máximo `testingAnswerNoteMaxChars`).
Una nota vacía borra el comentario por decisión del usuario. Si falta el campo,
se reutiliza el comentario observado del mismo cuestionario y generación de
cuenta; sin esa observación se rechaza, sin enviar un vacío supuesto. Requiere
el Services de esta entrega: las versiones anteriores forzaban una nota vacía
en el RPC. No se modifica el protocolo IPC ni el Hub GPUI congelado.
La nota observada puede quedar vieja si otro dispositivo la edita entre refrescar y responder; refrescar antes de responder reduce ese riesgo.

Un efecto activo, sin preempción ni reenvío automático. Logout y Cancel esperan
al activo; el transporte limita cada operación de E/S a 30 s. No se promete
cancelación instantánea ni un límite global de 30 s para Probe + reconexión +
comando. Un Logout con CoreUnavailable es INCIERTO: pudo ejecutarse y perderse
su respuesta. Acceso debe releer la sesión real; nunca afirmar que no se cerró.

Puede esperar una petición por nivel: Logout, Cancel, continuación interna de
importación, intención del usuario y fondo. Como máximo hay seis comandos vivos;
los fallos pendientes de notificar no ocupan esos huecos ni bloquean Logout.
Aceptar Logout/Cancel rechaza con Denied todas las esperas salvo Logout, y repite
la invalidación al acabar esa operación, incluso con respuesta incierta. Cambiar
la sesión observada o los derechos efectivos del Feed también invalida esperas; una revisión inocua conserva las intenciones pendientes.

`Session::request_remote(id, kind, command)` correlaciona por ID y rechaza un
RemoteKind idéntico aún pendiente, activo o en espera. `Core::request` es intención
del usuario; `request_background` es sondeo. El origen es explícito, también para
Status o refresco manual. No se cambia la autoridad del Feed ni se añade sondeo.

El instante de aceptación se conserva, con reloj inyectado en los tests. Antes
de iniciar una espera se exige que queden los 30 s de margen del plazo del renderer
(45 s): a los 12 s se rechaza con Busy SIN enviar, reservando 3 s de seguridad. El worker vuelve a comprobarlo
tras esperar en su canal y tras Probe/reconexión, inmediatamente antes del efecto.
No se vuelve a interpretar una espera vencida como petición nueva. Busy puede indicar hueco ocupado, operación/ID duplicado o plazo vencido: Acceso ofrece «inténtalo de nuevo», sin reintento automático. No cambia HostError.

Testing Center conserva una sola transacción de borrador y su instante original.
DraftSave tiene un hueco interno para continuar aunque otra intención espere;
solo responde y archiva tras su ACK. Cancelar elimina el guardado aún en espera,
conserva otros propietarios y reserva TODOS los IDs abandonados hasta retirar
sus respuestas, incluido el RemoteKind de Testing para impedir otro guardado. Las respuestas sin dueño se descartan sin volver a contestar.

#2057: `ReportDraftView.revision` es SHA-256 de la clave privada de idempotencia,
truncado a 16 bytes en hex; ausencia = null. No cambia el documento persistido.
`draft.save`/`draft.discard` envían `expectedRevision` (ausente equivale a null).
Services v21 compara y escribe en su despachador serial: conflicto devuelve
`DraftConflict`, que el host proyecta como `draftConflict { current }` solo para
esas dos órdenes, sin revelar la clave. No se reenvía una mutación: tras una
respuesta incierta se reconcilia mediante lectura. El renderer conserva la revisión
observada y la envía al guardar, descartar y preparar el guardado de cierre. Un
conflicto actualiza la observación sin reemplazar el texto local ni reenviar. Un
cliente sin revisión solo puede crear cuando aún no hay borrador.
Capturar/quitar capturas siguen fuera de este CAS y de esta entrega.


AccountPoll no es siempre rápido: sin callback, accept no bloqueante devuelve
enseguida; con callback, la lectura tiene plazo absoluto de 3 s y se ejecutan
secuencialmente token (HTTP 8 s), userinfo (8 s) y foto opcional (2 s): hasta 21 s
más trabajo/almacenamiento local. Con autorización por email pendiente, un canje
satisfactorio puede hacer token (8 s), userinfo (8 s), foto opcional (2 s) y cierre
FAPI de mejor esfuerzo (8 s): hasta 26 s de HTTP más trabajo local. Sin canje debido
al intervalo, el poll devuelve enseguida. Por separado, la primera inicialización
sin metadata guardada puede descubrir OAuth (HTTP 8 s). Son límites del código,
no una medición contra proveedores reales. Cancel debe contemplar esa espera y
luego reconciliar el estado; no se reduce el timeout del núcleo desde el Hub.

## Comprobaciones locales

Desde `vantare-v2`, usando los slots persistentes en D: del README nativo:

```powershell
$env:VANTARE_TARGET_ROOT='D:/VantareServer/targets'
$env:VANTARE_HUB_QA_ROOT='D:/VantareServer/qa/hub-host-check'
pwsh -NoProfile -File native/scripts/comprobar.ps1 hub-host
pwsh -NoProfile -File native/scripts/compilar.ps1 pwsh -NoProfile -File native/hub-host/check.ps1 -ArtifactDirectory "$env:VANTARE_HUB_QA_ROOT/tools"
```

Para regenerar tipos, sustituir el script final por `regenerate-and-check.ps1`.
Este actualiza los bindings y luego ejecuta las mismas comprobaciones.
La copia del ejecutable se hace dentro de la reserva: no se consume un binario
del slot después de liberarlo, porque otro checkout puede limpiarlo.
Para los smokes fijar `VANTARE_HUB_HOST_BINARY` a esa copia en QA,
`VANTARE_HUB_QA_ROOT` a una carpeta local absoluta reservada a estas pruebas y,
para el smoke con núcleo, `VANTARE_HUB_CORE_BIN_DIR` a sus binarios QA.
`VANTARE_HUB_EVIDENCE` permite elegir la salida; por defecto queda en
`hub-web/test-results`. Ningún smoke presupone una unidad o checkout concreto.
`check.ps1` usa `qa-e2e` para la automatización local: activa CDP de Chromium
solo en loopback. **Ese feature no se habilita en distribución.** No abre el
inspector de Node ni cambia los fuses cerrados.

Desde `hub-web`, tras compilar y empaquetar la interfaz con
`VANTARE_HUB_QA_BUILD=1` (copia separada `release/package-qa`):

```powershell
node --experimental-strip-types scripts/smoke-host.ts
node --experimental-strip-types scripts/smoke-core.ts
```

El primer smoke crea una generación nueva bajo `VANTARE_HUB_QA_ROOT`, verifica
el arranque sin núcleo, aislamiento, señal de listo y cierre por EOF. El segundo
requiere `vantare` y `vantare-core` compilados con el feature existente `qa-e2e`;
crea su propia raíz bajo `qa/licencias-e2e`, una captura local y endpoints HTTP
loopback que responden sin cuentas. No usa servicios reales. Su overlay auxiliar
solo conserva abierto stdin; la admisión se comprueba contra supervisor y núcleo
reales. Los resultados y capturas se escriben en la carpeta de evidencia elegida.

Windows 10 22H2 sigue pendiente de una máquina o VM de Isaac: ejecutar ambos
smokes, comprobar el foco y cierre nativo, cambiar escala al 125/150 % y guardar
las capturas junto con versión de Windows, SHA y resultados. No afirmar soporte
probado en Windows 10 a partir de la ejecución del servidor.


Ajustes I copia el almacén y las formas persistidas del Hub congelado, sin alterar
sus archivos. Exporta `SettingsView` y parches tipados mediante ts-rs. El descarte
recarga el documento actual; no guarda la intención que perdió un conflicto.
Para el movimiento ya presente en layout se usa un adaptador JSON mínimo propio,
con CAS. Solo interpreta versión, instancias y `reducedMotion`; conserva los otros
valores JSON sin normalizar sus bytes. Los documentos desconocidos o malformados
quedan protegidos. No depende de `vantare-ui`; un test comprueba el árbol Cargo
con todos los features y rechaza GPUI. Ctrl L reutiliza el documento y el buzón del residente del
Launcher y exige derechos frescos; el renderer no recibe rutas ni ejecutables.
El inicio con Windows llama al motor del instalador existente. En una build
`qa-e2e`, el motor solo admite contexto de registro/shell aislado explícito.

`hub-settings.json` conserva los campos desconocidos (en la raíz, `general` y
`appearance`): se leen sin rechazar el documento, no cuentan para la lógica y se
reescriben al guardar tras los conocidos. Así un usuario puede volver a un canal
anterior, cuyo build no conoce un campo nuevo (`grabacion`, `analisisBeta`), sin
entrar en modo protegido ni perder ese ajuste. Un campo conocido con tipo erróneo y
una `version` mayor que la soportada siguen protegiéndose; los parches del cable
siguen siendo estrictos y el TS generado no incluye los desconocidos. El residuo
se guarda ordenado recursivamente (`docs/json-order.md`). El espejo `appearance.json`
(`StoredAppearance`), `layout` y la migración v1 siguen siendo estrictos.


## Evidencia del endurecimiento

Los tests normales del crate incluyen pipes Win32 reales: token y PID erróneos,
trama de 1 MiB + 1, EOF, hijo que sale antes de conectar y cierre del supervisor.
Otro test termina al propietario del Job Object y comprueba la terminación del
hijo y su descendiente. Usan señales del kernel y procesos auxiliares, sin sleeps.
El caso ignorado `peer_process` es exclusivamente el ejecutable auxiliar que esos
tests invocan; no es una comprobación pendiente. Release prueba además que una
ruta de desarrollo no se admite. Estos tests entran en el job nativo existente.

En el servidor, `comprobar.ps1 hub-host`, cuatro jobs y slots en D:, pasó de
439,9 s (20 tests, base c18f78724 con GPUI) a 180,4 s (34 tests, sin GPUI).
Es una observación con las cachés del servidor, no una comparación controlada de
compilación en frío. Logs y medidas: `evidence/hub-web/endurecer-before-*` y
`endurecer-after-*` en la carpeta externa de evidencia del servidor.

**Condición de empaquetado de #1995:** todos los archivos de `hub-ui/**`, incluidos
Electron, DLL, recursos y `app.asar`, deben estar cubiertos por tamaño y SHA-256
en el manifiesto de integridad, igual que `bin/`. No integrar en el instalador
hasta completar esa cobertura y mantener en verde los tests de pipes reales.
Este cambio no integra ni publica el instalador.


El adaptador conserva los bytes de los valores JSON opacos, incluida su precisión,
pero al guardar ordena las claves superiores y compacta ese objeto. No conserva
la presentación original del objeto superior. Los documentos protegidos no se
reescriben.

El test de arquitectura cubre la construcción aislada `-p vantare-hub-host`, con
todos sus features. Cargo unifica features de dependencias compartidas cuando se
construye `--workspace`: otros binarios activan `installer/ui`, y esa compilación
conjunta puede volver a compilar GPUI también en la instancia compartida del
instalador. No se promete aislamiento de features en `--workspace`; para producir
el anfitrión sin GPUI hay que compilarlo por separado con `-p vantare-hub-host`.
No se han modificado el instalador ni la topología de los overlays.


Review #2015: un layout ausente solo se observa; el anfitrión nunca lo crea ni
lo inicializa. El núcleo conserva la siembra de starter_layout y el criterio
layout_preexisted del onboarding. Rendimiento/ocultar esperan al documento;
reducedMotion mantiene exclusivamente su fallback en los ajustes del Hub.
La cadencia y la validación del adaptador se comparan con el código productivo de
UI en un test unitario de UI, que depende del host solo en dev-dependencies.

Los tests de privacidad con CAS y bloqueo real son Windows: usan las garantías
Win32 del adaptador de ficheros y del consent lock. El corpus de privacidad y la
validación de proyecciones se comprueban también en Vitest, sin esa restricción.
La corrupción después de un permiso afirmativo borra la proyección anterior y
muestra valores denegados/protegidos sin reescribir el documento dañado.


## Contrato modular: cobertura portable

Cada módulo aporta sus variantes y muestras; `build.rs` rechaza los ids reservados
`contract`/`validators`, renombres duplicados de Request/Reply y desajustes entre
variantes y líneas de renombre. `wire.rs` acaba con el submódulo `bindings` bajo
`#[cfg(any(test, feature = "bindings"))]`. Los archivos propios incluidos desde
OUT_DIR no son recorridos por cargo fmt: el test `wire_source_tests` los comprueba
explícitamente con rustfmt (wire, bindings, dispatch y tick).

`dispatch_contract_tests` compila los mismos dispatch de producción con un pipe
en memoria y un núcleo desconectado: ejecuta cada muestra UI de cada pantalla,
por el handler real y por la tabla agregada. Usa exclusivamente ficheros temporales
y consentimiento aislado; no lanza servicios ni aplicaciones. Se ejecuta en la CI
Windows existente y en el workflow Linux `Hub contract portable`. La dependencia
del instalador ya existente también se declara en dev-dependencies, sin defaults,
para compilar la proyección de Actualizaciones en estos tests portables; no añade
GPUI ni soporte productivo a macOS/Linux. La doble compilación intencional de los
mismos fuentes contra ambos tipos de pipe lleva una excepción localizada de
`clippy::duplicate_mod`, sin omitir los demás lints.

El exportador Rust escribe solo módulos/corpus propios; el índice agregado tiene
un único generador: `hub-web/scripts/contract-index.ts`. La guía y migración están
en `hub-web/docs/screen-contracts.md`.

La auditoría de escritores y los oráculos de bytes con ambos mapas de serde_json
están en [docs/json-order.md](docs/json-order.md).

## Lanzamientos comprobados · protocolo Hub v32

`core.accountGeneration` es una generación opaca de sesión, no una identidad,
credencial ni permiso. Puede faltar con un núcleo antiguo o desconectado. Calendario
captura generación, perfil y revisión AL ARMAR. `launcher.launchChecked` exige
esos tres valores (`armedGeneration`, `profile`, `baseRevision`); el helper nunca
sustituye la generación armada por la observación al disparar. Solo una acción
explícita «Lanzar ahora» toma la última observación para crear su intención.
La política actual debe satisfacer `Policy::permits_launch`, además de coincidir
la generación. El residente vuelve a validar al consumir.

El envío exige Status fresco con `RevisionCheckedLaunch`, genera RequestId
aleatorio de32 hex y devuelve `{kind:"queued",request}`. Significa encolado;
no significa aceptado, completado ni «aplicaciones listas». No hay fallback a v1.
Los consumidores legacy (incluido el método previo, favorito, CLI y atajos)
conservan v1; los lanzamientos del Calendario usan exclusivamente el método comprobado.

`launcher.resident.get` y sus eventos incluyen `execution` opcional: instancia,
soporte comprobado, primer cursor retenido y el anillo cerrado de eventos.
Los IDs de ejecución y secuencia son strings decimales exactos, también sobre
2^53. Solo Received con el RequestId propio correlaciona la ejecución; Finished
se atribuye usando el run de ese Received y la misma instancia. Started de otro
consumidor no confirma una intención del Hub. Failed/Cancelled nunca son éxito.
La lectura no consume. Los rechazos ocupan huecos del mismo anillo de 32 y pueden
desalojar recibos/terminales. Falta de extensión, hueco, reinicio o ausencia de
recibo al vencer el plazo significa **Unknown**, jamás éxito supuesto ni reenvío.
No hay ACK ni persistencia. Se reservan16KiB en el presupuesto de registros para
la extensión cerrada de32 eventos. No salen rutas, argumentos, documentos,
identidades personales ni mensajes libres por esta superficie nueva.

Calendario permite armar/cancelar y descarta intenciones/correlaciones
al cambiar de cuenta. Cancelar deja de tener efecto tras el envío; una cadena
aceptada no se mata. Ask/confianza puede esperar hasta2min y acabar
DecisionExpired: avisar al armar. Sin agenda con el Hub cerrado.

El anfitrión v2 conserva una primera lectura para rechazar pronto revisiones
obsoletas (LauncherConflict), perfiles ausentes/vacíos y documentos Protected.
No hace una segunda relectura justo antes de enviar. La garantía final procede
del residente al consumir: lee una sola instantánea, valida revisión/cuenta y
arranca con esos bytes por valor. La primera comprobación del anfitrión no la sustituye.
La consulta de cuenta tiene un plazo total de 2 s y corre en un hilo separado:
no retrasa la actualización de permisos habituales ni la primera respuesta del Feed.
Ante TimedOut, Interrupted, ConnectionAborted o WouldBlock, conserva la cuenta
anterior solo si aún no han vencido sus 2 s y sigue siendo la misma autoridad.
Si la consulta agota los 2 s, la cuenta pasa a None. Una respuesta legacy fresca
no renueva la generación de cuenta. Ok(None) también la borra inmediatamente.
Cerrar el Feed cancela y recoge ambos hilos. El residente mantiene 750 ms al consumir.

Calendario v32: `calendar.launchArm` / `calendar.launchCancel` y tema
`calendarLaunch`. El host fija perfil, revisión, generación e instancia del
residente; el tick consume una sola vez la intención. Los recibos siguen
correlacionándose al entrar en pista; solo la pérdida de cuenta/derechos/conexión
invalida su alcance. Sin persistencia ni reenvío de resultados desconocidos.
## L53 · respuestas comprobadas (v33, tras #2259/v32)

launcher.resident.answer recibe target con instance, accountGeneration, run,
revision de la instantánea en ejecución, decision y action cerrada. El host crea
request y devuelve Queued; el residente publica OrderReceived Accepted/Rejected
en el mismo anillo de 32. Accepted compromete una respuesta a una pregunta viva:
solo Finished termina la ejecución. Hueco, reinicio o falta de recibo = Unknown,
sin reenvío automático ni fallback a answer-v2.

La capability checkedAnswer y execution.question delimitan la pregunta comprobada.
La cuenta se captura al arrancar; una cadena legacy sin ámbito observable no
admite respuestas nuevas. Editar launcher.json no cambia la revisión de la cadena.
Las acciones que continúan lanzamientos exigen permisos actuales; cancelar/parar
o resolver el cierre requiere la misma cuenta observable, sin inventar permiso
para lanzar. El residente revalida y Chain arbitra selección/caducidad bajo un lock.

Trust queda rechazado con residentAnswerRejected / trust-requires-editor.
El consumidor debe mostrar: «Para confiar en este perfil, usa su editor».
La revisión segura tiene issue #2274; no enviar rutas/argumentos al renderer.
No se habilitan cancelar cadena, ensayo, reintentos ni propiedad viva (L54–L56).

El lector antiguo puede descartar solo la extensión nueva, conservando Status
legacy; las órdenes nuevas requieren capability y no se degradan a v1/v2.
L53 no modifica supervisor, rights, Services, Hub GPUI ni dependencias.

El consumidor de L53 usa residentOrderReceiptTimeoutMs, exportada desde la misma
política Rust de 5 s que Calendario: sin recibo al vencer = Unknown, nunca
Finished ni un reenvío automático. El plazo solo espera OrderReceived.

## L54 · cancelar y ensayar sin LMU (v34)
`launcher.resident.cancel` recibe target {instance,accountGeneration,run,revision};
`launcher.resident.rehearse` recibe {instance,accountGeneration,profile,revision}.
Requieren checkedControl y una instancia fresca. Cancel toma el alcance de
execution.active, incluso sin pregunta: run, revisión de arranque y cuenta.
No relee el documento al cancelar. Ensayar conserva la primera lectura del host
para rechazar temprano revisión obsoleta, perfil ausente y Protected, sin una
segunda relectura preventiva antes de enviar. El residente valida al consumir.

Ambas devuelven Queued{request}. Solo OrderReceived con ese request confirma
Accepted{run} o Rejected; Accepted no es Finished. Misma cuenta e instancia son
obligatorias al correlacionar. Se comparte residentOrderReceiptTimeoutMs (5 s):
sin recibo, hueco o reinicio = Unknown, sin reenvío ni fallback legacy. Los
rechazos también ocupan el anillo de 32. ResidentOrderRejection amplía los
motivos comunes; el error RPC de L53 conserva ResidentAnswerRejection.
El consumidor L53 debe tratar motivos de otras órdenes como Unknown.

La cancelación exige la misma cuenta observable; puede reducir actividad tras
revocación sin autorizar nuevos lanzamientos. Ensayar exige permits_launch y
selecciona en el residente los pasos distintos de LMU. No se envían índices,
rutas, comandos, argumentos ni PID desde el renderer. La UI corresponde a D;
L55/L56, supervisor, derechos, GPUI y distribución quedan fuera.

En las órdenes L54 se comprueba primero el Status y su capability fresca. Un
residente ausente, viejo o con Status vencido devuelve Unsupported antes de
validar cuenta/permisos. Con soporte fresco, una cuenta no observable devuelve
CoreUnavailable. Se evita que un Denied por TTL o Live oculte la falta de soporte.

## L55 · resultados y reintento (v35)
Capability nativa StepResultsRetry. execution.results es una unión cerrada:
Unsupported (sin soporte), Unknown (sin foto fiable) o Known{value:resumen}.
Unknown nunca significa cero fallos ni historial vacío.
El resumen contiene run, profile, revision, accountGeneration, mode
(profile/rehearsal), outcome opcional, retryFailed y hasta 128 steps {index,state}. Los índices
son posiciones originales, también cuando la misma app aparece varias veces.
No incluye rutas, argumentos, documentos ni mensajes. Solo hay un resumen en
memoria; al iniciar otra cadena se sustituye, y un reinicio lo pierde.

launcher.resident.retry recibe target
{instance,accountGeneration,run,profile,revision,scope:"failed"|"all"}.
El renderer no manda índices. All se presenta «Repetir los mismos pasos» y el
residente reconstruye la selección ORIGINAL, también si el último run era un
reintento parcial de un ensayo. No reconstruir esa selección a partir de
NotSelected del resumen actual: esos pasos pueden pertenecer al ensayo original.

El host comprueba capability fresca primero, luego cuenta/permisos, run terminado
con terminal retenido y una primera lectura del documento. El residente relee
una sola instantánea, exige el hash original, consulta a la autoridad y arranca
por valor. No se vuelve al documento cacheado ni a métodos legacy. UnknownRun,
NoFailedSteps y los demás rechazos son cerrados. Estado incompleto o panic no
produce una foto completa inventada. El resumen describe la pasada final;
retryFailed refleja por separado el criterio legacy de reintento. No deducirlo
de los estados visibles ni convertir Cancelled/NotRun en fallos.

Queued y OrderReceived Accepted siguen separados de Finished. Se usa el plazo
exportado de 5 s; hueco, reinicio o falta de recibo = Unknown y no se reenvía.
El resumen no sustituye la correlación de recibo/terminal con cuenta e instancia.
No hay ACK, historial persistido, propiedad viva L56 ni cambios del supervisor.

## L56 · propiedad por perfil y borrado coordinado (v36)
ResidentView.ownership distingue unsupported, unknown y known. Known contiene
instance, accountGeneration, revision y hasta 128 profiles {profile,ownedLive}.
La foto nativa cubre los handles del residente, independientemente de la cuenta
que los inició; el anfitrión la vincula a la observación autenticada actual del
Feed, con su TTL estricto. No renueva cuentas desde el Read legacy ni añade un
RPC o hilo al bucle residente. Sin cuenta observable/permisos, Known no se publica.

launcher.profile.removeChecked recibe target
{instance,accountGeneration,profile,revision}; responde Queued{request}. No recibe
PID, ruta, comandos, argumentos, decisiones ni documentos. El residente vuelve
a consultar la autoridad al consumir, comparte el lease de arranque y mantiene
el bloqueo de handles hasta CAS y actualización de caché. Atajos, inicio de
Windows y la publicación única del estado se ejecutan después de liberar ambos
bloqueos. El anfitrión hace una primera
lectura para rechazo temprano; no borra tras recibir una foto ni relee por segunda
vez para fingir la garantía final. launcher.profile.delete legacy queda Unsupported.

RemovalReceived{request,receipt:accepted|rejected} y
RemovalFinished{request,outcome:removed{revision}|failed} usan el mismo anillo de
32. No crean una ejecución; Accepted no equivale a Removed. D debe correlacionar
request, instancia y generación capturadas, invalidar al cambiar cuenta/revisión,
y usar residentOrderReceiptTimeoutMs; hueco/reinicio/sin recibo = Unknown, sin reenvío.
Los rechazos también consumen huecos. Unknown no significa que no haya procesos.
Núcleo anterior => Unsupported sin fallback. Lectores anteriores pueden descartar
la extensión nueva conservando Status legacy; no reciben la garantía de borrado
comprobado. No se modifica GPUI ni se promete coordinación con escritores antiguos.

Known también exige que la revisión del documento observado coincida con la del residente. Un documento protegido o un registro de handles no reconciliado produce Unknown.

La entrega del núcleo no se fusiona de forma aislada: debe acompañarla la UI L56
de D, que cambia Launcher.tsx a removeChecked y retira el éxito ficticio de
profile-actions.ts. El orden autorizado es núcleo primero y UI inmediatamente
después; hasta entonces el PR del núcleo permanece en revisión.

## D029 · preparar una copia antes de guardarla (v38)

`launcher.profile.prepareDuplicate { id, baseRevision }` devuelve
`{ baseRevision, draft }`, con identidad nueva y las reglas de copia del modelo
nativo (nombre de copia; sin favorito, atajo, inicio de Windows ni estadísticas).
Solo reserva en la sesión las capacidades opacas de los pasos y su instantánea
privada: preparar o cancelar no modifica `launcher.json` ni crea otro archivo.
Los argumentos nunca viajan a la interfaz. La marca de importado se conserva;
preparar una copia no concede confianza para lanzarla.

D abre su editor con el borrador recibido y guarda mediante
`launcher.profile.save { draft, baseRevision }`. La revisión es la huella de TODOS
los bytes del documento; si cambia, incluso por otro perfil, se responde Rejected
sin escribir la instantánea anterior. La escritura conserva el CAS del editor.
La preparación exige discovery de esa misma revisión; si el lector va por detrás,
responde Busy antes de reservar nada. Un cambio de generación de cuenta, cierre de
sesión o pérdida de observación invalida las claves y el perfil reservado.
Una nueva lectura/preparación sustituye las capacidades previas. Cada intento de
guardado las consume, incluido Busy: hay que volver a abrir/preparar explícitamente,
y nunca reenviar un guardado incierto. El método duplicate anterior se conserva
para sus consumidores; prepareDuplicate no hace fallback a esa escritura inmediata.
`profileDuplicateCases` exporta ejemplos nativos de reinicio de opciones y pasos
repetidos con capacidades; la interfaz debe usar la respuesta del host, sin copiar
los pasos por su cuenta. No se toca el supervisor, rights ni el residente.
La preparación se pide una sola vez al pulsar Duplicar; no debe convertirse en una
consulta que se repite al refrescar o recuperar el foco. D inicia el formulario
con `value.draft` y usa `value.baseRevision` como revisión del editor. No debe pedir
`profile.get` para el ID nuevo: aún no existe y esa lectura revocaría las capacidades
recién preparadas. Las claves se conservan al reordenar pasos; los pasos nuevos
usan key=null. La vista solo indica si hay argumentos propios, nunca su contenido.

## D106 · ajustes del inspector nativo (v39)

Los 14 widgets restantes ya tienen `WidgetSettings` tipado; `settings: null` no se
usa para simular valores por defecto. Se reutiliza `studio.instance` con `id`,
`baseRevision` y `patch: { field: "settings", value: { kind, ...campos } }`.
El catálogo completo comparte los datos y normalizadores puros de domain; UI
reexporta esos tipos y conserva sus métodos de pintado, teclas y demanda.
La extracción no cambia la serialización ni el comportamiento de los overlays.

Los patches nuevos solo ofrecen los 48 controles del inspector GPUI documentados
por D106. Se rechazan campos desconocidos, nulls, límites o elecciones inválidos,
campos de otro tipo de widget y falta de derechos. Una revisión vieja devuelve
StudioConflict sin reenvío; un documento protegido permanece sin editar. Un
cambio crea un único CAS y paso de deshacer; un no-op no escribe. Solo se guardan
los campos seleccionados, conservando los internos, los no soportados y los
miembros desconocidos con sus bytes originales. Las opciones de apariencia
«próximamente» no se activan; los campos nativos extra son solo lectura.

`session-alerts` recibe `threshold: { index, minutes }` (índice 0–4, minutos
0–60; 0 desactiva), nunca un array arbitrario. Ejecuta el `set_threshold` nativo,
que ordena y deduplica: una segunda orden al mismo índice podría cambiar otro
umbral. No reintentar ni reenviar una orden incierta. `companionFor` no es editable.
`starts` y `miniStart` conservan su limitación de señal pendiente.

D recibe `studioAdditionalOptions` (rangos/listas; WHEELS sale del dominio,
color ASCII #RRGGBB) y `studioAdditionalCases` con los 48 controles y su resultado
nativo para contrastar UI/mock. Hz por instancia (D108) va en el siguiente PR;
este contrato no cambia el nivel global ni el scheduler. Preview queda después.


### D108 · frecuencia por instancia (protocolo v40)

`OverlayInstance.frequency` devuelve `level`, `overrideHz` (nullable), `appliedHz`
y `source` (`level`, `override` o `snapshot`). Se calcula en Rust con la política
nativa: las cuatro tablas son Standings, Relative, MulticlassRelative y
BroadcastTower. Banderas usa cada foto, incluso si conserva un override antiguo.
`0` significa cada foto, nunca desactivado; ausencia significa usar el nivel.
Los valores antiguos 0 y40 se leen y conservan, aunque no sean botones del editor.

`studio.instance {id, baseRevision, patch:{field:"frequency", value}}` admite
1/4/5/10/15/20/30/60 o un `null` explícito para retirar solo ese override. Omitir
`value`, mandar un float/string, elegir otra frecuencia o editar Banderas falla
cerrado. Conserva el nivel global y los overrides de las otras instancias, con
sus límites existentes (256 entradas y128 bytes UTF-8 por id). No cambia el
scheduler ni el formato que leen GPUI y Rune.

Studio y Ajustes reciben el mismo `args.layout`: la revisión de Studio es la
huella de todos esos bytes observados, incluidos `performance`. No se reutiliza
la revisión agregada de Ajustes. Cada orden usa el CAS existente; un conflicto
requiere refrescar y una nueva decisión, **sin reenvío automático**. Un no-op no
escribe ni añade deshacer. Undo/redo comprueba los derechos actuales antes de
restaurar un override de un widget que se ha quedado bloqueado.

D recibe `studioFrequencyOptions` y380 vectores `studioFrequencyCases` de Rust,
incluidos los cinco niveles,19 familias, herencia y overrides0/40/60. El mock
consume esos vectores y enlaza sus fotos con el nivel de Ajustes, con conflictos
por revisión en ambos sentidos. La interfaz del selector sigue en el PR de D.

## Última exploración de aplicaciones (D031)

`CatalogView.lastScan` es `null` hasta recoger una exploración completada. Después
publica `{completedAtMs, warningCount}`: milisegundos Unix como número entero seguro de JavaScript y
recuento exacto de avisos. La fecha se toma al terminar el worker, no al consultar
la vista. Reiniciar el anfitrión vuelve a dejarla desconocida; no se persiste.
Mientras empieza otra exploración, se conserva el último resultado terminado,
separado de `scanning` y de la disponibilidad del documento actual.

Solo salen fecha y recuento: los diagnósticos libres pueden contener rutas y se
quedan dentro del lector. La UI muestra un aviso genérico y no reconstruye detalles
ni categorías. Una finalización publica un evento aunque no cambie la lista de
aplicaciones, para que la UI pueda consultar el catálogo actualizado. Un reloj
fuera del rango de fechas representable devuelve una observación desconocida.

## Edición de bandas existentes (D048)

`calendar.alertsSave` permite modificar una banda ya guardada por `seriesId`,
aunque no haya horario vigente. Cambiar franja, días o modo conserva su identidad.
Crear o renombrar una serie sigue exigiendo horario activo; las tandas puntuales
no cambian. Se mantienen validación, revisión/CAS y rechazo sin escritura ni
reenvío automático. `calendarBandScheduleCases` comparte esta regla con el mock.

## Duplicar widget seleccionado (D111)

`studio.duplicate {id, baseRevision}` devuelve `{value, added}` tras una única
escritura CAS. El host copia los miembros internos y el override de Hz, genera
el id y ajusta +20/+20 al borde con la misma regla de geometría. El renderer no
manda ajustes, documentos ni posiciones. Conflicto o resultado incierto requieren
consultar `studio.get`, sin repetir la orden automáticamente. Un deshacer revierte
la copia completa. `studioDuplicateCases` comparte los cálculos con el mock.

SessionAlerts copia solo la instancia seleccionable: el normalizador canónico
crea su mini al leer, igual que GPUI. Se reserva también `<id>-mini`; no se
normaliza ni reescribe el resto del documento. Los Hz heredados 0/40 se conservan
al copiar; `FrequencyChange` sigue rechazándolos como nuevas selecciones de UI.

## Formatos de columnas (D022)

`studio.instance` conserva su revisión y respuesta. El patch de formato permite
`display: "normal" | "compact" | null` y `decimals: 0..3 | null` en Standings,
solo lastLap/bestLap, en las tres listas de sesión. Omitir conserva el campo;
null restablece. También `mode: null` restablece el modo nativo: el cable rechaza
la cadena vacía. Relative conserva los valores guardados sin habilitar su edición
de tiempos (el pintor los declara no soportados). `studioColumnFormatCases` sirve
como vector compartido del host y los tests web. No se añaden métodos ni cambios
en ipc/domain. La raíz asignó v44 antes de fusionar, con el bump en un commit
separado del cambio funcional.

## Monitor no disponible (#2380)

StudioView.state distingue monitorUnavailable de Missing/Protected. El primero
solo indica que no se puede usar el monitor fijado o detectar uno utilizable;
no afirma desconexión física. canvas y monitor son null, sin elegir otro monitor
ni modificar el documento. Los demás errores conservan su clasificación y el
primer fallo confirmado: un documento ilegible no se diagnostica como monitor
ausente. Las mutaciones siguen devolviendo Protected para este bloqueo; ocultar
sigue disponible. No se añaden métodos, hilos, estado persistente ni cambios en
ipc/domain. Contrato v45, con bump separado sobre nightly v44.

Handoff aprobado para Sol-Hub (#2362), sin implementación de UI en este PR:
- monitorUnavailable: «Vantare no detecta el monitor de este lienzo» y
  «Conéctalo y pulsa Volver a cargar.»; selector de resolución oculto.
- Protected/Missing: «No se puede abrir este diseño» y «Vuelve a cargar. Si sigue
  igual, el archivo puede estar dañado o no ser compatible.».

studioMonitorCases incluye los motivos con las mismas dimensiones null. El mock
los consume mediante studio-monitor-<nombre>. Los eventos usan el sondeo existente;
las pruebas inyectan monitores y reloj, sin esperas ni adaptador gráfico.

## Validación del lanzamiento en el anfitrión (#2184)

Los métodos de envío `launcher::launch` y `checked::launch_inner` exigen
un escaneo terminado para `baseRevision` y que todos los pasos del perfil estén
disponibles. Una revisión antigua da `LauncherConflict`; un escaneo pendiente o
de otra revisión da `Busy`; los pasos ausentes o no disponibles dan `Denied`.
Los rechazos no escriben el documento ni el buzón. La revisión y la autoridad
se vuelven a validar en los caminos existentes; no hay reenvío automático.
No cambia el protocolo ni la interfaz.

La validación vive dentro de esos métodos y usa el Reader de la sesión, también
al disparar el Calendario (`launch_for_instance`). El despacho no la duplica.
La autoridad precede al documento y la revisión precede al escaneo pendiente.

## Preview Rune por foto · v46 / VANTA-138 / #2481

**Desde #3049** (anfitrión en Go, `core-go/internal/hubhost/preview`) la foto la
hace `vantare-motor-overlays.exe` con la misma orden, por software. Rune queda de
reserva: si el motor no está, falla o pasa de 5 s, se repite con Rune en otra
carpeta y con sus 15 s, y se anota en el registro. Qué widgets tiene lo dice el
motor (código 7, `UNSUPPORTED_WIDGET`); el Hub lo recuerda hasta que se reinicia.

Una instancia o un widget del catálogo se pintan con datos de ejemplo del paquete
(`<widget>-default.scene.json`, o lo que diga `example.go`); los elige el
anfitrión. Las fotos hechas se guardan en memoria (48 u 8 MB) por widget, ajustes
y datos, y hasta cuatro peticiones esperan turno en vez de recibir Busy.
Lo de abajo sigue valiendo en lo demás.

`preview.render` recibe un destino cerrado: `instance { id, baseRevision }` o
`catalog { widget }`, `scene: "demo"` y escala `"1" | "1.25" | "1.5"`.
Responde una sola vez con `{width, height, pngBase64}` o un error tipado;
no hay acuse de aceptación, caché, reenvío ni modo interactivo. La interfaz no
forma parte de esta entrega. #2025 sigue aparcada y studioEditOnScreen=false.

El host exige cuenta observada, permisos del widget y ausencia de Live. Lee los
ajustes privados con el lector existente y revisión; nunca recibe rutas, JSON
de ajustes, fotos o argumentos del renderer. Ejecuta únicamente el hermano
`vantare-overlays-rune.exe`, junto al anfitrión, sin buscarlo en PATH ni shell.
Cada llamada usa un directorio propio, entradas create_new y salida nueva;
el PNG create_new y los assets/cierre/release son responsabilidad del PR B de
captura. El protocolo consume los códigos y primer token de stderr de #2474;
ningún detalle humano de ese archivo se transmite al Hub.

Sin snapshot/sequence la CLI actual devuelve NO_DEMO para todos los widgets:
no incorpora escenas implícitas. Se devuelve `NoDemo`, sin inventar una foto.
La captura con datos canónicos la prepara F; B aporta el pintor único.
Flags y CLI no se duplican ni se cambia la vía de captura. La UI posterior deberá
mostrar los estados y errores que aprueben Opus, el orquestador e Isaac.

Solo una captura activa; otra devuelve Busy. Se observa desde el tick existente,
sin nuevos hilos ni temporizadores. Plazo total 15 s. Cambio de cuenta/permisos,
Live, cierre y Drop terminan el Job, recogen el hijo y retiran los archivos.
PNG máximo 512 KiB, dimensiones 1..4096; se comprueba la envoltura PNG y el
mensaje JSON completo contra 1 MiB. No se decodifican ni repintan píxeles;
una imagen transparente/uniforme sigue siendo válida. La codificación usa
base64 0.22.1 ya en el lock, MIT OR Apache-2.0, sin paquetes nuevos.

Errores propios: InvalidInput, NoDemo, GpuUnavailable, CaptureFailed,
GraphicsDisabled, Timeout, TooLarge y Unavailable; permisos/revisión/ocupación
usan Denied/StudioConflict/Busy existentes. Ejecutable ausente: Unavailable.
Servidor y CI solo usan pintor falso sin ventana/GPU. La medida real de tamaños
(Standings ampliado, Delta history y Fuel 460x440, escala1.5), latencia, CPU y
memoria se hace en PC de juego autorizado mediante el script de medición.
No se sube el tope de 512 KiB sin revisar los resultados con la raíz.

Medición (no ejecutada en servidor):
`pwsh -NoProfile -File native/hub-host/scripts/measure-preview.ps1 -Executable <Rune aprobado> -SceneRoot <escenas F> -OutputDirectory <evidencia nueva>`.
Cada subcarpeta standings-expanded/delta-history/fuel-460x440 contiene layout.json
con una instancia y snapshot.json XOR sequence.tsv. El script registra duración,
CPU del hijo, pico de RAM, bytes y dimensiones; aborta al superar 512 KiB o 15 s.
No mide la carga GPU: esa aceptación y los píxeles corresponden a la campaña del
PC de juego. No se ejecuta el binario de Rune en los tests de este crate.

### Restos de una caída y stderr

Antes de la primera captura de cada State se barre únicamente su root de preview.
Se rechaza un root redirigido y las junctions/reparse points descendientes se
retiran como enlaces, sin recorrer su destino. Un fallo impide empezar la captura.
Cada poll comprueba stderr: hasta64KiB permitido, por encima CaptureFailed,
terminación del hijo y retirada de los archivos. No cambia la versión del contrato.
Antes del barrido se fija la DACL protegida al SID actual, heredable por archivos
y subdirectorios, con el MISMO helper private_acl que usa services::storage::Store.
No se confía en las ACL de --data-dir: no se heredan grants a otros usuarios.
Si no se puede fijar la DACL, devuelve Io sin lanzar el hijo. API reutilizada
mediante pub use cfg(windows), autorizada por raíz; sin algoritmo Win32 nuevo.

## Grabación activa y bloqueo de analysis (C2b-2)

El catálogo marca `AnalysisRow.recording=true` (el Hub la muestra «Grabando
ahora») cuando `recording-status.json` del mismo directorio nombra en `file` esa
DB, el estado admite que se siga escribiendo y **el Core que la creó sigue en
marcha** (#2916):

| `state` | `cause` | Con su Core en marcha | Sin su Core |
|---|---|---|---|
| `recording` | cualquiera | viva | `stopped`, se puede abrir |
| `degraded` | ninguna, poda, cuota u otra | viva | `stopped`, se puede abrir |
| `degraded` | `writer caído` | se puede abrir | igual |
| `stopped` | cualquiera | se puede abrir | igual |

El archivo de la grabación no se toca para decidirlo. Mientras su Core vive puede
necesitar la base en escritura (storage caído o relanzándose, o la caída aún sin
publicar): una apertura del Hub se lo impediría aunque nadie la retenga ahora.

`status::core_alive` lee el PID y la época del nombre
`series-<época>-<pid>.duckdb`. Cuenta como muerto si el PID no existe, si ese
proceso ya terminó (aunque otro conserve su acceso) o si nació más de 60 s
después de la época (PID reutilizado), o si el programa de ese PID no se llama
`vantare-core.exe` (solo el nombre de archivo, sin distinguir mayúsculas: otro
programa que heredó el PID en el primer minuto). Cualquier duda cuenta como
vivo: nombre sin época o PID, proceso que no se deja consultar (acceso denegado:
lado seguro, no se abre una grabación que quizá siga escribiendo, y la fila queda
bloqueada hasta que ese proceso acabe) u otro sistema que no sea Windows. El
código de salida 259 de un proceso es ambiguo (`STILL_ACTIVE`); el Core no sale
con él, así que no se trata aparte. `analysis.status` aplica la misma regla y, sin Core, dice `stopped` sin
causa en la siguiente consulta. Un archivo de estado ilegible o un `file` que no
corresponde a la fila no la marcan.

Límites: si el Core vive pero no puede escribir el estado (disco lleno), el Hub
sigue mostrando lo último publicado; y la regla supone que el Core publica la
caída de storage, que sin juego detecta con la sonda de #2945.

**Riesgo para quien conecte `SessionIndex`** (índice del Calendario, hoy solo lo
usan los tests): abre todas las grabaciones sin mirar si están en curso. Antes de
usarlo en producto hay que excluir la grabación viva con esta misma regla, o
puede impedir un relanzamiento de storage.

`analysis.inspect` sobre una fila `recording` responde al error
`analysisLocked`, igual que `analysis.open`. Un archivo bloqueado por otro
programa responde a inspect con éxito y `state: "locked"`; el Hub debe tratar
ambas formas de bloqueo. Esto no añade campos ni modifica la versión del wire.

`analysis.cancel` sin trabajo activo conserva la sesión abierta y devuelve
`cancelled: false`. Cancelar o agotar el plazo de un inspect cancela su lector
temporal y conserva el Reader de la sesión; cancelar un open cierra esa apertura.
La pérdida de derecho/feed y el cierre del host siguen invalidando todo.

Cancelar o agotar el plazo de `analysis.compare` invalida la sesión abierta y
cierra su Reader. El Hub debe volver a abrir la grabación con `analysis.open`
antes de intentar otra comparación; el token anterior devuelve `analysisNotFound`.

## Carpeta de grabaciones: `--recordings-dir` (ADR 0111, #2758)

Análisis lee las grabaciones de la carpeta que devuelve `Args::recordings()`:

- **Con `--recordings-dir <carpeta>`**, esa carpeta. La sesión instalada lo pasa
  siempre con `<raíz de instalación>/recordings`, la misma carpeta que le da al
  núcleo con `--series-dir`
  ([ADR 0111](../../docs/adr/0111-grabaciones-carpeta-unica-por-instalacion.md)).
- **Sin el argumento**, `recordings` dentro de `--data-dir`, como hasta ahora:
  desarrollo, los scripts de `hub-web` y cualquier lanzador que no lo conozca
  siguen funcionando igual.

El argumento se valida al arrancar y, si no cumple, el anfitrión no arranca
(igual que con un argumento desconocido o una ruta relativa):

- ruta absoluta de un disco local (`C:\…`): se rechazan las rutas de red
  (`\\servidor\…`), las de dispositivo (`\\?\…`, `\\.\…`), las relativas y las
  que contienen `..`;
- **exactamente `<raíz>\recordings`** (#2777): el nombre es `recordings` y su
  carpeta madre es la raíz de instalación. No valen otra carpeta de la
  instalación, `recordings:algo`, `recordings.` ni `NUL`. La raíz no viene de
  ningún argumento ni variable: se deduce del propio ejecutable
  (`<raíz>/generations/<id>/bin/vantare-hub.exe`). Las dos rutas se comparan
  como las nombra el disco, así que valen las mayúsculas distintas y los
  nombres cortos de Windows;
- la carpeta madre está en una unidad local (no una unidad de red asignada) y
  no cuelga de ningún enlace;
- un anfitrión que no está instalado (ejecutado desde `target/`) rechaza el
  argumento: fuera de una instalación no hay carpeta única.

Un rechazo deja una línea en `installer-log.txt`, sin la ruta: la salida de
este programa no llega a ningún sitio. Solo puede ocurrir con un lanzamiento
roto o manipulado, porque la sesión construye el argumento desde su raíz.

**Lo que sea la carpeta en sí nunca impide arrancar.** No se mira al arrancar:
puede no existir (catálogo vacío, no es un error), o ser un enlace, una unión
o un archivo. En esos tres casos Vantare no la usa: Análisis no lee nada
(«Directorio no regular») y `analysis.status` responde «detenida, carpeta no
válida» (`stopped` + `invalidDirectory`, valores que ya estaban en el
contrato). La interfaz lo muestra con un texto propio que explica cómo
arreglarlo. La pareja es solo del anfitrión: el núcleo cierra como `stopped`
con la causa «directorio inválido» una grabación que no pudo empezar en una
carpeta normal (un fallo pasajero), y el anfitrión lo traduce a «causa
desconocida» para que el aviso de la carpeta no salga sin motivo. La interfaz
sigue sin ver rutas y el protocolo no cambia.

## Parada anterior y motivo de pérdida en Análisis (#2933, v74)

El puente Hub–Electron añade dos campos opcionales. Sin valor no se escriben:

| Respuesta | Campo | Significado |
|---|---|---|
| `analysis.status` | `status.previous?: { startedAtMs, cause: "writerDown" } \| null` | La grabación anterior se paró porque cayó el guardado, y está confirmado. Ausente o `null`: no hay ninguna parada así confirmada. |
| `analysis.open` | `lossCause?: "captureBackpressure" \| "writerDown" \| "mixed" \| "unknown" \| null` | Motivo de `lostBlocks` y `lostTailBlocks`. `mixed` exige pruebas de las dos causas; si queda alguna pérdida sin causa confirmada es `unknown`. Con pérdidas, ausente o `null` se lee como desconocido. |

`lossCause` (#2916) sale de lo que `storage` tenga anotado en la grabación (el
sexto elemento de `["summaries"]`): sin pérdidas no se escribe; con pérdidas y
sin un motivo legible —grabación anterior al dato, helper anterior o texto
desconocido— es `unknown`. Nunca se deduce del estado de la grabación, y la
grabación en curso no se abre, así que no aporta nada. La interfaz solo dice
«el PC iba muy cargado» con `captureBackpressure` o `mixed`, y «falló el
guardado» con `writerDown` o `mixed`; esto último no lo repite si el mismo panel
ya dice «Motivo · falló al guardar».

`previous` (#2916) lo copia `analysis.status` del campo del mismo nombre de
`recording-status.json`, junto a los demás:

```json
"previous": { "startedAtMs": 1700000000000, "cause": "writerDown" }
```

Se lee solo con esa forma exacta: un objeto con esos dos campos y ninguno más,
`startedAtMs` entero entre 0 y 2^53−1 (la hora de inicio de la grabación
anterior) y `cause` literal `writerDown` (no el texto interno `writer caído`).
Ausente, `null` o con cualquier otra forma no se publica `previous` y el resto
del estado se lee igual. No depende del estado de la grabación actual ni de que
su Core siga en marcha.

Al iniciar una grabación, el Core lee el estado que dejó la anterior antes de
sustituirlo (#2916). El campo sigue estas reglas:

- `previous` nombra **solo la grabación inmediatamente anterior**, y solo si se
  paró porque cayó el guardado (`writerDown`);
- va en **todas** las escrituras del estado de la grabación nueva, no solo en la
  primera;
- no se arrastra a sesiones posteriores: la web recuerda solo el último
  descarte.

La UI y el anfitrión exigen la misma versión. Una interfaz v73 muestra
«Componentes incompatibles» ante un anfitrión v74, y si llegara a saludar con 73
el anfitrión responde `incompatible` y cierra. El aviso de grabación para los
overlays no pasa por este puente: viaja en las fotos de `ipc`.

## Motivo del bloqueo en la revisión (#2881, v73)

`launcher.resident.get` publica `decision.review` como una cadena cerrada. Además
de `available`, `unavailable` y `too-long`, la revisión que bloquea la ruta de un
programa (#2579) sale con su motivo:

| Valor | Origen en `ipc` |
|---|---|
| `blocked-lookalike` | `ReviewError::Blocked(BlockedReason::Lookalike)` |
| `blocked-unusual-path` | `ReviewError::Blocked(BlockedReason::UnusualPath)` |

Antes los dos casos salían como `unavailable`. La clasificación vive en
`ipc::launcher::review`; el anfitrión solo la traduce, con las mismas condiciones
que ya exigía para revisar (pregunta de autorización, cuenta y permiso vigentes,
residente con `checkedAnswer`). Sin ellas sigue siendo `unavailable`. Viaja el
código, nunca la ruta.

No cambia qué se bloquea. `reviewOpen`, el contenido y la confianza siguen
rechazando un perfil bloqueado y no escriben ninguna orden; el residente no cambia
de comportamiento (rechaza ante cualquier error de la revisión). El perfil no se
borra ni se modifica. Un cliente v72 saluda con su versión y el anfitrión v73 lo
rechaza al negociar, así que nunca recibe un valor que no conozca.

Desde #2903 (sin protocolo nuevo) el motivo sale aunque otro paso falle antes;
las reglas están en `ipc` («El bloqueo gana a los demás errores»). La pregunta
puede llevar a la vez `blocked-*` y un `reviewOutcome` anterior (`changed`,
`expired`, `unavailable`) de la revisión que estaba abierta: la interfaz muestra
el bloqueo.
