# Medición de overlays · #2365 / VANTA-144

Herramientas del operador, sin cambios de motor, licencia, transporte ni producto.
No iniciar nada en el PC de juego hasta tener permiso con hora de Isaac.

## Inventario CPU

`qa_inventario <captura.bin|corpus.tar.gz|sesion.lmu.gz> [build-LMU]`
usa `runtime::adapter::open_replay`, `Core` y las 17 proyecciones existentes de
`domain`, con el reloj inyectado del evento. No interpreta memoria cruda ni
inicializa UI/ventanas/GPU. Un `.bin` necesita su build LMU explícita.
La presencia de datos no certifica una transición: candidato de vuelta rápida
no implica récord nuevo; entrada de sesión no implica aviso mostrado. Sin agenda
ni geometría externas no se certifican calendario ni Mapa. Los JSON resultantes
son evidencia local, no fixtures nuevas ni datos para publicar en el repositorio.

Ejemplo de `vantare-runtime` dentro del workspace nativo; usa `serde_json` ya existente, sin Cargo.toml ni lockfile nuevos.
Compilar desde `vantare-v2`, por la cola:

```powershell
if(Test-Path D:\VantareServer\qa\captura.lock){throw 'Esperar captura.lock'}
$env:RUSTUP_TOOLCHAIN='1.99.1'
$env:VANTARE_SIN_GRAFICOS='1'
pwsh -NoProfile -File native/scripts/compilar.ps1 cargo build --manifest-path native/Cargo.toml --release -p vantare-runtime --example qa_inventario -j 2
```

El ejecutable queda en release/examples/qa_inventario.exe del slot. Los targets los asigna la cola en D:. No ejecutar cargo directamente ni crear
targets por rama. La ejecución del analizador ya compilado es solo CPU.

## OBSERVAR: adjuntar al PID del host real

Importar `OBSERVAR.ps1` es inerte. No lanza hosts ni el juego, no cambia sus
datos/ajustes, no cierra procesos ajenos y no necesita ningún flag nuevo del host.
Usa `native/pruebas-rune/muestreador/MUESTREAR.ps1 -ProcessOnly`: CPU/memoria de la
familia y PresentMon oficial 2.6.0. Conserva su guard de servidor y su limpieza ETW.
`ProcessOnly` no abre PDH/GPU térmica; el modo anterior del kit sigue disponible.
La corrección PDH de la pasada del 16/11 está en el mismo sampler, no en una copia.

El operador usa un layout QA explícito con un widget del registro y verifica
su estado, derechos y datos. GPUI y Rune usan el núcleo real y la sesión Owner
legítima del PC; nunca se copian credenciales ni se altera identidad. En
`4625463bc` Rune ya figura en `Consumers.readers` (#2345).

V1 autorizada: corpus original a velocidad 1, 60 s brutos y tramo QPC 5–55
(50 s), sin reinicio, extensión ni ralentización. El operador anota el QPC
de lanzamiento del núcleo en `ReplayStartQpc`, prepara el host antes y adjunta
el sampler a tiempo. Si los CSV no cubren ambos extremos se invalida la ronda;
no se recorta a un tramo más corto ni se sustituye por Waiting. Guardar también
el hash de grabación y layout con la evidencia. El estado es declarado por el
operador: OBSERVAR no demuestra por sí mismo que el widget recibió datos.

Ejemplo para el operador en la próxima cita autorizada, no para Isaac:

```powershell
. ./tools/qa-overlays/OBSERVAR.ps1
Invoke-VantarePidObservation -RootProcessId $pidHost -Motor rune -Widget relative `
  -State replay -ReplayStartQpc $qpcInicioTramo -PresentMon $presentMon `
  -OutputDirectory $carpetaNueva
```

Para Waiting, núcleo real sin simulador y host ya estable, usar `-State waiting`
sin `ReplayStartQpc`: el tramo es 5–55 respecto a la captura. No abrir LMU.
La salida incluye identidad PID/inicio/SHA antes y después; CPU ms/s y % de un
núcleo, privada/WS mediana y máximo MiB, Presents y Presents/s. No suma DWM/core/
sampler. Los hijos que no cubren toda la ventana invalidan esta v1 conservadora.

`Get-VantareObservationOrder` genera GPUI/Rune para el primer widget y Rune/GPUI
para el siguiente, tanto replay como Waiting. Recibe los 17 Kind del plan; no
incluye Standings/Delta futuros por suposición. El operador aplica ese orden y
mantiene la misma grabación, settings, frecuencia y tramo para ambos motores.

## Validación sin gráficos

`pwsh -NoProfile -File tools/qa-overlays/PROBAR_OBSERVAR.ps1`
prueba orden, guard, identidad falsa, CSV, recorte, errores y no-events válido.
`PROBAR_PDH.ps1` usa callbacks falsos: no construye `Counters` ni llama PDH.
No se ejecuta PresentMon, un host, un pintor, ETW o una API de GPU en el servidor.
Las pruebas no acreditan consumo ni paridad real: eso queda para la cita.

Opcional en cita 1, si Isaac lo decide: unos 10 min con el grabador LMU existente
para conseguir una grabación más larga/variada con multiclase, banderas y boxes.
No modifica ni bloquea la medición actual. Capturas visuales: fixtures y ruta de B.

## Precisiones de la revisión de medición

Cada ronda arranca el host en frío: cerrarlo y volverlo a abrir por el camino
real para cada widget/motor/estado. El orden A/B alterna ese coste y evita
heredar cachés/historia de una ronda anterior. No iniciar el siguiente mientras
el anterior siga vivo; el prefijo del replay reconstruye la misma historia.

Inventario: `frames_5_55s_desde_primer_evento` cuenta fotos entre 5 y 55 s
desde el primer evento grabado. NO es una ventana de medición de procesos.
El operador registra QPC de arranque del núcleo, QPC del primer evento y su
desfase en segundos, además de t0 y QPC de inicio efectivo del tramo que pasa
como ReplayStartQpc. No asumir desfase cero ni equiparar ambos orígenes.
Waiting rechaza ReplayStartQpc y se ancla a CAPTURA-LISTA.

PresentMon reutiliza agregar.presentmon(count_only=True): valida PID/cadena,
CPUStartQPC y MsCPUBusy y cuenta envíos en la ventana; acepta cero Presents
con CSV válido. No interpreta TimeInQPC como CPUStartQPC ni estima pantalla.
La cabecera de fixtures/presentmon-2.6-header.csv se copió, sin filas privadas,
de evidence/rune-vs-gpui/rapida-20261115/resultados/09-gpui_fast/muestreo/presentmon.csv.
El parser completo del kit conserva su comportamiento y sus columnas requeridas.

## Kit autónomo de la tanda (17-nov)

Fuentes de binarios congeladas en fb2e2e520be96b59066e2a69c3899cf9842a0752
(19 tipos; cinco con Vantare/Eficiencia, incluido Standings Eficiencia E6 y sRGB #2496).
El worktree de compilación permanece limpio; estos scripts tienen SHA propio.
No editar el handoff vivo: estado/evidencia van en el cuerpo del PR.

`preparar_tanda.py` exige el SHA y los hashes de binarios.json, copia PresentMon
2.6.0 con su digest oficial fijado, corpus LMU47 con hash, locks y fuentes de
fixtures exactas. Conserva fotos/orden/sequence/epoch; no interpreta memoria
LMU ni genera datos. Produce prefijos de todas las escenas cortas y los cortes
1/3/10/121/197/final de las historias largas. Escala de paridad base 1, misma
configuración Vantare/Eficiencia; tamaño natural de cada motor, sin reescalar.
Los tamaños del plan se rotulan como orientativos; el resultado guarda los
IHDR reales y el diff rechaza dimensiones diferentes.

Una sola entrada: TANDA.ps1, cuyo modo por defecto SOLO valida. La ejecución
se hace desde el servidor, con una ventana UTC expresamente autorizada:

```powershell
pwsh -NoProfile -File <kit>/TANDA.ps1 -Modo Servidor -Kit <kit> `
  -NoAntesUtc <ISO-UTC-autorizada> -LimiteUtc <ISO-UTC-fin-autorizada>
```

No ejecutarlo para preparar el kit. No hay cita implícita ni reinicio automático.
El servidor verifica que Machine contiene VANTARE_LICENSE_PUBLIC_KEYS sin
imprimirlo; el núcleo debe llevarlo compilado. No se copia la variable al PC,
no se extraen claves de otros sitios y no hay identidad/licencia sintéticas.
Después de configurar Machine hay que reconstruir el núcleo y regenerar hashes.
La ausencia de esa configuración impide lanzar/apagar el PC, pero permite el
ensayo gráfico deshabilitado, que queda rotulado como NO listo para derechos.

El coordinador copia a una carpeta QA nueva y registra una tarea /IT con el
usuario ya conectado, sin contraseña. El trabajador y las capturas/lifecycle usan Limited; no hay ninguna tarea Highest (el sampler elevado es el controlador de más abajo). El trabajador exige sesión única esperada,
token limitado, GPU física, diez minutos de inactividad y ningún juego/Vantare
ajeno abierto. Nunca cierra procesos de Isaac. Crear ventanas/capturar no está
autorizado hasta la cita; el modo Trabajador se rechaza en el servidor incluso
si alguien olvida VANTARE_SIN_GRAFICOS. Una sesión bloqueada puede impedir la
captura GDI de GPUI: se conserva el error, no se publica una aprobación falsa.

Por ronda: host nuevo, núcleo real, pipe nuevo, mismo corpus sin extensión ni
ralentización, 5 s descartados y 50 centrales; Waiting sin simulador también.
El QPC procede del PRIMER span observe real del núcleo, mediante su feature
paint-stats existente. La traza del núcleo se guarda en memoria y se vuelca al
cerrar fuera de la ventana; nunca se infiere el reloj de la llegada de stderr.
Se valida frecuencia, fin y ausencia de overflow. Una captura tardía se invalida,
no desplaza el tramo. La instrumentación solo del núcleo es idéntica en ambos
brazos y se excluye de la familia CPU/memoria del overlay; tiene coste de memoria
propio y no acredita latencia de presentación ni una campaña A/A completa.

Se empaqueta además vantare-services.exe de la MISMA base exclusivamente para
LicenseStatus/Read local antes/después de cada ronda: política vigente Pro o
Founders, nunca renovación/login ni transferencia de credenciales. El nonce de
ese enlace efímero vive solo en memoria y no se registra. Unconfigured,
NoCredential, caducidad o versión incompatible invalidan la ronda. Esto impide
medir en silencio una capa vacía por derechos. El núcleo necesita además el binding con la credencial legítima: la clave pública verifica, no concede Owner. Núcleo, host y Services quedan en QA; no se vuelve automáticamente al perfil real. Como defensa adicional se conserva una foto de los directorios Vantare/VantareNative reales (solo nombres y hashes) antes/después: cualquier cambio fuera de logs aborta ANTES del análisis y sin apagar. El núcleo normal persiste authority fuera de logs; no se usa como fallback ni se revierte su reloj. El ensayo de denegación usa un almacén QA vacío aislado.

Capturas: todas usan fotos explícitas; NO_DEMO no tiene fallback. GPUI recibe
exactamente el mismo prefijo que Rune. Para el modo asentado, el TSV entrega
fotos con empates t=0 en el mismo orden y motion=false. No acredita fases de
animaciones. GPUI no ofrece wall-ms: Avisos conserva esa limitación explícita.
PNG original con alfa, pareja GPUI|Rune a tamaño real, diff de píxeles <5 % con
umbral por canal 8 y revisión de texto separada PENDIENTE. Completar la ejecución
no aprueba la paridad ni el texto automáticamente.

Al cerrar, solo termina procesos propios. Se conserva cada código/token Rune
0/2/3/4/5/6 y cada error. GPU ausente, sesión/actividad inesperada, derechos o
CSV inválidos abortan sin apagado. PresentMon temporizado termina su sesión ETW.
La evidencia se copia al servidor en destino nuevo, se verifica el archivo y
cada hash y SOLO ENTONCES se autoriza una segunda tarea interactiva a comprobar
otra vez la sesión/inactividad y ejecutar shutdown /s /t 60. Copia fallida o
actividad final dejan el PC encendido. Las tareas temporales propias se retiran.

Ensayo permitido en el servidor, sin dispositivo gráfico:

```powershell
pwsh -NoProfile -File <kit>/TANDA.ps1 -Modo Ensayo -Kit <kit> -Salida <salida-nueva>
```

Usa una salida nueva fuera del repo. Fija `VANTARE_SIN_GRAFICOS=1` y valida
rutas, hashes y TSV. En los kits CI visual y de medición exige las dos guardas:
Rune debe devolver `6 / GRAPHICS_DISABLED` y el lote GPUI de una escena debe
devolver `1 / GRAPHICS_DISABLED` sin generar PNG ni recibo.
GPUI solo se lanza tras cotejar el ejecutable con el recibo CI y comprobar en
Git que el SHA fuente contiene #2909. Si el checkout de verificación está
en otra ruta, pásala con `-RepoEnsayo`. Los kits anteriores al arreglo
se rechazan antes de lanzar GPUI.
`PROBAR_CAPTURA_GPUI.ps1` cubre con procesos falsos el fallo histórico
`os error 3`, un retorno inesperado y la negativa a ejecutar un binario
sin guarda comprobada. También se ejecutan el controlador falso y las
regresiones CSV. El ensayo se queda en el servidor sin GPU, PresentMon, SSH
ni apagado.
PROBAR_DERECHOS.ps1 verifica IPC Core/Services real pero solo CPU y QA vacío:
debe DENEGAR, sin fabricar acceso. VERIFICAR_DLLS.ps1 lee imports con dumpbin,
sin ejecutar binarios. Todo resultado de ensayo va en logs externos al repo.

### Ciclo de vida Rune (#2522), solo en la cita autorizada

El producto se mantiene en fb2e2e520, anterior a M1/M2. Se transporta también
vantare.exe y se usa --overlays-bin, sin recongelar producto. Por excepción
expresa de la raíz, el launcher auxiliar se reutiliza del run oficial
44006217558, SHA 8358fdae1 (descendiente de fb2e2e520), perfil debug de CI;
sus hashes y los del archivo original constan en builds. No entra en las
mediciones CPU/memoria. El arnés CI fija con env! una ruta D:/a/... del runner
que no existe en la carpeta QA: se transporta su adaptación portátil solo de pruebas validada por CI; no se
crean rutas/junctions fuera de C:/VantareQA.
Los cuatro tests ignorados de #2522 se precompilan aparte desde su fuente
registrada en lifecycle-binarios.json; no se ejecuta Cargo en el PC. Se invoca
lifecycle-rune-tests.exe --ignored --test-threads=1 --nocapture, con las rutas
VANTARE_RUNE_OVERLAYS_EXE y VANTARE_LIFECYCLE_HARNESS y el launcher congelado
mediante VANTARE_LIFECYCLE_LAUNCHER_EXE. Solo cambian en el arnés la ubicación
del launcher y la retención optativa del directorio QA para evidencia.

Comprueba EOF, reinicio después de caída, salida cero e instancia única. Estos
tests usan el núcleo sintético original de lifecycle, separado por completo de
las mediciones con el replay LMU y de la identidad legítima de Isaac. TEMP/TMP
se sitúan dentro de la evidencia; se conservan logs y se cierran hijos propios.
El ensayo del servidor solo enumera los tests de libtest (--list --ignored),
nunca ejecuta los cuatro ignorados ni el arnés con su parser propio.

El muestreador se prepara en su modo RootInfoFile existente ANTES de arrancar
el replay: CAPTURA-LISTA confirma ETW y las clases de contadores ya preparadas.
Se entrega atómicamente la identidad del host recién creado. ETW dura 65 s,
pero solo se analizan [5,55) desde el primer observe real del núcleo. La ronda
falsa PROBAR_RONDA comprueba este orden, la identidad y el cierre por denegación;
no se desplaza la ventana si el host llega demasiado tarde.

La matriz se obtiene de los campos REALES de settings: Vantare/Eficiencia para
Relative, Standings, Fuel, Pedales y Delta; los otros catorce son funcionales
sin designSystem. No se etiquetan dos veces como Looks diferentes. Se conservan
los 13 escenarios nombrados del catálogo y todos los respaldos/variantes del
plan: orientación, tamaños, pausa, miniavisos y ausencia de datos. Neo/Neutro y
brandVisible se explicitan donde existen. Se generarán 223 parejas visuales y
96 rondas de rendimiento; duración orientativa 2 h 45 min más copia/verificación.
La paridad DPI 125/150 queda fuera: GPUI capture exige 96 DPI; no se cambia DPI.

Los auxiliares se han reutilizado de CI para no consumir RAM del servidor:
launcher y libtest del run 44006217558 (8358fdae1); arnés portátil del run
44012118423, merge 704fac60688752d588279db52f6bf6f1adb8359c de #2525
(fuente de tests idéntica a 5d61507ba). El diff de domain/ipc/session/restart
respecto a fb2e2e520 está vacío. Los tres son debug y quedan fuera de CPU/memoria.
La cola local pendiente se canceló sin hijos Rust; no se interrumpió compilación.
El PATH solo del hijo lifecycle incluye bin/ para encontrar el CRT empaquetado,
y se restaura en finally; no se cambia ninguna variable Machine/User.

Los layouts QA fijan performance.widgets.qa=15, opción existente común de
producto. Banderas conserva la excepción de seguridad del producto: 0 (por
cambio, sin limitar). Se registra el Hz efectivo en cada caso; no se modifica
el perfil ni layout de Isaac. Las parejas incluyen superposición al 50 % y
cajas alfa: un PNG transparente se revisa como ocultación esperada, no como
aprobación de contenido por un diff cero.

En Waiting el muestreador se inicia DESPUÉS del host, modo directo de 60 s:
CAPTURA-LISTA vuelve a ser su origen y conserva cinco segundos completos de
calentamiento del host. Nunca se pasa ReplayStartQpc en Waiting. PROBAR_RONDA
ejecuta y comprueba ambas órdenes con procesos falsos y el rechazo de derechos.

Tras configurar Machine, reconstruir SOLO el núcleo por la cola, conservando
los otros binarios y auxiliares con sus hashes (salida siempre nueva):

```powershell
pwsh -NoProfile -File tools/qa-overlays/COMPILAR_TANDA.ps1 -SoloNucleo `
  -Source D:/VantareServer/worktrees/isa-2365-tanda-fb2e2e520 `
  -BaseArtifacts D:/VantareServer/evidence/overlays-rune/kit-tanda-fb2e2e520 `
  -Output D:/VantareServer/evidence/overlays-rune/kit-tanda-fb2e2e520/licenciado-UTC
```

Sin Machine aborta ANTES de entrar en cola/crear salida; probado con el token
BLOCKED_LICENSE_CONFIG. Después hay que repetir dumpbin, preparar_tanda y
TANDA -Modo Ensayo contra la nueva carpeta de binarios; no editar el manifiesto
para cambiar production_rights_configured a mano.

Capturas y lifecycle aíslan VANTARE_NATIVE_DATA_ROOT, LOCALAPPDATA y APPDATA
en carpetas QA nuevas de la evidencia. La medición también aísla núcleo y
host en raíces QA separadas: sin Owner legítimo allí se rechaza la ronda;
no se usa silenciosamente el perfil real. Las bases de
Relative/Standings/Fuel/Delta fijan contentVersion=1 para medir el producto
actual y no activar por omisión el Eficiencia heredado; los escenarios del
catálogo conservan sus ajustes y sus omisiones originales documentadas.

### Revisión de seguridad de #2525

Solo se pueden terminar procesos que el propio script lanzó y guardó por
objeto `Process` o PID. Está prohibido terminar por nombre, incluidos
`taskkill /IM`, `Stop-Process -Name`, `pkill`, `killall` y tuberías de
`Get-Process` hacia terminación. Si hay un juego o una instancia ajena de
Vantare, abortar y avisar sin tocar sus procesos. Se permite consultar por
nombre para detectar esa situación. El gate estático rechaza comandos de
terminación y solo admite llamadas de cierre en las funciones permitidas.

#### Medición con credencial QA

El controlador prepara cada binding en un perfil QA nuevo, fuera del árbol de
evidencia, antes de crear el sampler o arrancar el núcleo. El CLI comprueba
firma, huella y aislamiento. Después se exige el binding DPAPI en esa raíz y
la política real del núcleo antes de arrancar el overlay. La copia antes/después
del perfil real sigue detectando cambios fuera de logs.

El CLI toma la huella en el PC y firma en el servidor. La privada queda en
`D:/VantareServer/custodia/qa-license` y el JSON firmado en
`D:/VantareServer/custodia/qa-license-cred`. Ambas rutas quedan fuera de
evidence, repos y worktrees. Solo se transferirá el JSON firmado. Para firmar
explícitamente, `TANDA.ps1 -Modo FirmarCredencialQA -Kit <árbol>
-KeyIdQA <id aprobado> -FingerprintQA <huella> -CliSha256QA <hash aprobado>`
valida el CLI antes de darle acceso a la privada. El ensayo no firma.

La comprobación de custodia se ejecuta desde el checkout en el servidor con
`TANDA.ps1 -Modo VerificarCustodiaQA -Kit <árbol> -ZipQA <zip>
-ZipSha256QA <hash verificado> -LogsQA <logs> -KeyIdQA <id aprobado>
-PythonExe <ruta absoluta>`. Busca bytes crudos, hex con separadores y
base64 con los tres desplazamientos en el árbol y los logs. Rechaza archivos
comprimidos o contenedores identificados por firma. La única excepción es el
ZIP del kit cuyo hash se verifica; el preflight no lo descomprime. El
veredicto no imprime contenido ni rutas de los ficheros que coinciden.

#### Streams NTFS, TOCTOU y firmas cortas (#2608)

Cualquier fichero o directorio del árbol de medición, de los logs o el propio
ZIP del kit que declare un stream alternativo NTFS distinto de `::$DATA` hace
fallar el preflight con `QA_PRIVATE_PREFLIGHT_FAILED`. Los streams se
enumeran con `FindFirstStreamW`/`FindNextStreamW` y solo en Windows; en otros
sistemas el recorrido de streams no aplica. Salvo la excepción de abajo, no se
abre ni se lee ningún stream. Un volumen que no admite streams no puede
ocultar nada, y un fichero ausente falla al abrirse.

Única excepción: el ZIP del kit aprobado puede llevar la marca de descarga del
navegador `:Zone.Identifier:$DATA` como **único** stream extra y con 1024
bytes o menos. Ese stream **sí se mide**: se lee como máximo 1025 bytes, debe
decodificar en UTF-8 estricto y cumplir `[ZoneTransfer]` seguido de líneas
`Clave=valor` con CR/LF, sin NUL ni otros bytes no imprimibles, y sus bytes
pasan por el mismo escáner de la privada (bruto, hex, base64 con los tres
desplazamientos y UTF-16). Contenido distinto, ilegible, más largo, un nombre
parecido (`Zone.Identifier2`) o cualquier otro stream se rechazan. Para
evitarla, descargar con `gh run download` (no propaga la marca) o ejecutar
`Unblock-File -LiteralPath <zip>` sobre el ZIP aprobado antes del preflight.

El invariante TOCTOU es «el fichero que se verifica es el que se consume»,
**dentro del preflight**: se abre una única vez, el escaneo y el SHA-256 leen
de ese handle y `zipfile.ZipFile` recibe el mismo objeto, sin reabrir por
ruta. Si el tamaño o el mtime cambian durante la lectura, el preflight falla
cerrado. Residual declarado: los enlaces y reparse points se rechazan por
ruta (`lstat`) antes de abrir; un cambio de fichero por enlace entre esa
comprobación y `open` no se detecta (el handle abierto solo valida que sea un
fichero regular). Tampoco se detecta un cambio entre listar el directorio y
abrir cada fichero, ni entre listar y enumerar sus streams (la API de Windows
enumera por ruta). El consumidor posterior (extracción o `TANDA`) vuelve a
leer por ruta, así que el hash verificado aquí no cubre ese segundo acceso.
Cuando el árbol contiene el ZIP aprobado, `scan` no lo salta a ciegas: repite
`verify_kit_zip` (hash, tamaño y streams) justo antes de omitirlo. Todo el
residual se mitiga porque el servidor es de confianza y el árbol se prepara
en una carpeta QA nueva.

Las firmas cortas se validan ahora con su cabecera completa, sin abrir ni
descomprimir el contenedor: `BZh` exige nivel 1–9 y el magic de bloque o de
fin bzip2 justo después; `070701`/`070702` exigen campos hex de 8 caracteres
en el encabezado newc; `MSCF` exige los cuatro bytes reservados a cero y un
tamaño de cabinet coherente. Un texto imprimible que empiece por esas letras
ya no se rechaza, y un contenedor binario, aunque esté truncado, se sigue
rechazando. `test_preflight_privado.py` conserva fixtures inocuos y mínimos
reales de bz2, cpio newc y cab.

El ensayo sin GPU ejecuta `PROBAR_CREDENCIAL_TANDA.ps1` y el descubrimiento
de tests Python incluye `test_preflight_privado.py`.

La medición directa requiere autorización expresa con
`-MedicionAutorizadaHasta <UTC>` y una fecha UTC futura a no más de doce
horas. El límite de la tanda queda dentro de ese vencimiento. La cita
programada solo lanza la visual.

Para preparar un candidato de medición desde CI, el run se importa en
`COMPILAR_TANDA.ps1 -ModoArtefacto Medicion -CiRunId <run> -SourceSha <sha>`
con `-Source <worktree-limpio> -Output <importación-nueva>` y
`-ApprovedKeyId <id> -ApprovedRegistrySha256 <hash-del-registro-aprobado>`.
El importador exige siete ejecutables y compara el núcleo y el CLI con el
recibo del mismo run. El hash del registro es SHA-256 de la cadena ASCII
canónica de registro público, sin salto de línea.

Con esos binarios, `preparar_tanda.py` acepta `--measurement-sha <sha>`,
`--presentmon <exe> --corpus <grabación> --inventory <informe>` y
`--zip <archivo-nuevo.zip>`, además de `--repo`, `--binary-directory` y
`--output`. Emite `<archivo-nuevo.receipt.json>` al lado del ZIP. El corpus
va aparte, fijado por hash. La privada y la credencial firmada quedan fuera
del ZIP, del recibo y del corpus.

En el servidor, extraer el ZIP en una carpeta nueva y ejecutar
`TANDA.ps1 -Modo Ensayo -ZipQA <zip> -ReciboPaqueteQA <recibo>
-CorpusQA <grabación> -PythonExe <ruta-absoluta> -Salida <salida-nueva>`.
El modo `VerificarCustodiaQA` toma el hash esperado de ese mismo recibo
externo. El ensayado y el sellado preparan la revisión del kit. El guard
`BLOCKED_MEASUREMENT_AUTHORIZATION` sigue impidiendo el modo real sin
autorización vigente y ensayo del mismo paquete.

`--measurement-preset` selecciona 48 rondas: Standings, Relative, Delta,
Fuel Strategy y Pedals con dos Looks, más Radar y Track Map. Se mide cada
configuración en GPUI y Rune con replay y Waiting. Cada estado alterna
el motor inicial. El host arranca en frío y conserva 5 s de calentamiento
y 50 s centrales. La estimación es de 55 minutos, con reserva para la
transferencia y posibles diferencias del PC. Esta tanda no repite
capturas ni lifecycle.

En una ventana autorizada, el coordinador de servidor requiere
`-ZipQA`, `-ReciboPaqueteQA`, `-CorpusQA`, `-EnsayoMedicionQA` y
`-KeyIdQA` además de `-MedicionAutorizadaHasta` y los límites de la tanda.
Usar `-PythonServidorQA` si el Python local para custodia tiene una ruta
distinta de `-PythonExe`, que identifica el Python del PC de juego.
Verifica el recibo y la custodia antes del primer SSH. Obtiene la huella
en el PC y firma en el servidor. Solo transfiere la credencial firmada,
el registro público y el corpus a la carpeta QA de esa sesión. El
trabajador instala la credencial y exige el binding en un perfil QA
nuevo antes de arrancar el núcleo. Comprueba el perfil personal antes y
después de cada ronda. El servidor elimina el material temporal antes
de pedir apagado y conserva la autorización en el log y en la evidencia.
Con `-SinApagado`, la medición hace lo mismo (ventana, autorización,
licencia, copia verificada y limpieza), pero no escribe el ACK ni lanza
`-Modo Apagar`: el PC queda encendido y la salida es
`COMPLETADO_SIN_APAGADO`. Sin esa opción, el apagado no cambia.
Con `-SoloCadena` (solo `-Modo Servidor` con `-MedicionAutorizadaHasta`,
nunca visual ni cita), el trabajador hace la cadena real de una ronda:
credencial, binding, núcleo QA y política. El servidor lanza además el
controlador elevado del sampler (`controlador_listo`, con su token
elevado, Windows PowerShell 5.1 del sistema, Job y árbol verificado) y el
trabajador comprueba que sigue vivo (`controlador_vivo`). No mide ninguna ronda ni apaga,
limpia el perfil y deja `cadena-ok.json`. La salida es
`COMPLETADO_CADENA_SIN_APAGADO`.
Lanzar el coordinador con `pwsh -NoProfile -NonInteractive -OutputFormat Text -File`
para que los errores lleguen en texto. Si la tanda aborta después de
crear la carpeta remota, el servidor guarda `aborto.json` en la carpeta
de evidencia del destino. Ese fichero recoge el motivo, el estado de la
tarea programada y `trabajador-error.json`, que el trabajador escribe
fuera de `evidence`. Todo el texto va saneado: sin custodia, claves,
credenciales, huellas ni variables. Los fallos anteriores (sesión,
ventana o destino ya existente) solo aparecen en la salida del
coordinador.

#### Procesos remotos huerfanos: cargador con plazo propio y barrido (ISA-2365)
Evidencia real del PC sobre el cierre (#3002): `privado\controlador.log` de la tanda `20261202T154424Z` solo tiene `controlador listo` (15:44:59Z) y `fin plazo`
(16:44:09Z): **el controlador no vio nunca el EOF** de stdin (sshd no lo propaga al proceso hijo) y siguio vivo y elevado una hora hasta su plazo; la parada
por fichero `privado\parar` es lo que lo cierra. Ademas, un `powershell.exe` de `vantare-qa` de la tanda anterior (el cargador por stdin) llevaba 2,5 h bloqueado en
`ReadLine` esperando la carga: el servidor mato ssh a los 300 s y el proceso remoto siguio vivo.
- **Por que la carga no llego entera: no determinable.** Descartado con medidas: tamano (el sellado es 5,6 KB, el payload mas grande 25 KB; la linea mas larga 197
  caracteres; la linea de comandos 2,6 KB, muy por debajo de cualquier limite) y el EOF (si sshd no propaga el EOF, el cargador nunca dependio de el: leia hasta la marca).
  El mismo mecanismo funciono en las ~28 llamadas del run de las 15:44Z (todas ok): fallo puntual de la transmision. Como mitigacion barata, `Invoke-TandaProcess` espera hasta 1,5 s a que
  el proceso termine antes de cerrar stdin (`-InputGraceMs`); la garantia real es el plazo propio.
- **Cargador con plazo propio** (`New-TandaElevatedCommand $hash [LoadSeconds=60]`, 5..600 s, `-CargaSegundos` en `Invoke-TandaSsh`): lee el flujo crudo de stdin con
  lectura asincrona y reloj (solo tipos de .NET, sin cmdlets antes del hash). Sin la marca `#FIN-CARGA` a tiempo sale con **98** y escribe `CONTROLADOR_ERROR carga no recibida
  a tiempo (N s)`; EOF antes de la marca = **97** (carga truncada); con la carga entera ejecuta sin necesitar el EOF.
- **Registro** (`Write-ElevatedProcessRegistration`/`Register-ElevatedProcess` en `ENTORNO_ELEVADO.ps1`): cada llamada SSH de una tanda ya creada y el controlador escriben
  `C:\VantareQA\<tanda>\privado\procesos\<pid>.json` con PID, **hora de creacion del proceso**, SID de la cuenta, tanda y tipo (solo SYSTEM y administradores escriben
  en `privado`). El controlador retira su registro al salir.
- **Barrido** (`New-TandaOrphanSweepCode`, pasos `barrido_huerfanos` al arrancar la tanda y `barrido_aborto` al abortar, 90 y 60 s): recorre los registros de tandas ANTERIORES y
  termina un proceso solo si sigue siendo el mismo: mismo PID, misma hora de creacion (±2 s: un PID reutilizado NO), mismo SID de propietario que la sesion que barre
  (`vantare-qa`) y no es el propio. Nunca por nombre ni por linea de comandos; un proceso sin registro NO se toca. Registros sin proceso, de otro proceso o
  fuera de contrato se anotan y se retiran. Lo que encuentra va a la consola (`HUERFANO momento=... tanda=... pid=... accion=...`) y a `aborto.json` (`huerfanos`).
  Es la unica funcion de `CONTROLADOR_TANDA.ps1` que termina un proceso: se anade a la lista de `.github/scripts/test_native_gate_scope.py` (guarda de terminaciones).
- **Limite conocido:** una llamada SSH que se cuelga DESPUES de cargar (fase de ejecucion) no tiene reloj propio en el PC; se barre en la tanda siguiente si estaba
  registrada. El plazo del paso en el servidor dice cual era. Sin registro (llamadas anteriores a crear la carpeta de la tanda: preflight, higiene, barrido, disposicion)
  no hay barrido, pero todas pasan por el cargador con plazo.
- `PROBAR_HUERFANOS.ps1` (en el ensayo): cargador sin marca con stdin abierto (98 por su plazo), carga entera a trozos con stdin abierto (ejecuta), EOF antes de la marca
  (97); barrido en Windows PowerShell 5.1 real con procesos de prueba: el registrado se termina; sin registro, PID reutilizado, otro SID y tanda actual NO; registro fuera
  de contrato rechazado; y el registro lleva la hora de creacion real.

#### Cierre del controlador: el arbol elevado y TEMP no pueden quedarse en el PC (ISA-2365)
El `-SoloCadena` real del 2-dic (kit `1b6eb91f5`) llego hasta `cierre_controlador` y fallo dos veces (31 s y 30,6 s) con «el arbol elevado sigue en el PC tras
cerrar el controlador»: no quedaba ningun proceso, pero SI `salida-elevada\arbol` entero y `salida-elevada\temp` (vacia). Con la evidencia (`TANDA-CADENA.log`,
`aborto.json`, sin tocar el PC):
- **El cierre mataba la sesion a los 5 s.** `cierre_controlador` empieza a las 15:45:34,3Z, 5,25 s despues de terminar `retirada_copia_temporal` (15:45:29,1Z): ese es el
  `Close-TandaOwned` generico (cierra stdin, espera 5 s y mata ssh). Y `controlador-ssh.stdout.txt` esta vacio: despues del «listo» el controlador NO escribio nada
  (ni `CONTROLADOR_FIN eof` ni un error), es decir, ni termino su limpieza ni llego a decir que fallaba. Matar ssh corta la sesion del PC y se lleva al controlador a medias.
- **Que el controlador tarde mas de 5 s en terminar es plausible**: en su `finally`, antes de borrar nada, `Stop-OwnedEtw` consulta ETW con `logman` (hasta 4 intentos de
  20 s cada uno) y solo despues borraba arbol y TEMP. En el servidor el cierre sin rondas tarda 160-560 ms; en el PC no hay datos (falta `privado\controlador.log` de la tanda
  `20261202T154424Z`: si acaba en `fin eof`, el controlador si vio el EOF y fallo el borrado; si no tiene `fin`, lo mataron antes).
- **Reproducido en local** (controlador de produccion, sin rondas, EOF de stdin): 1 de 3 cierres dejo `temp` en el disco con el controlador saliendo con codigo 0 y diciendo
  `CONTROLADOR_FIN eof`: `Remove-Item` fallo con «El proceso no tiene acceso al archivo ... porque esta siendo utilizado por otro proceso» (un fichero temporal del compilador
  o un antivirus lo tenia abierto un instante) y el error solo quedaba en `controlador.log`. Ademas la comprobacion de «arbol sin borrar» ignoraba `temp`, y un `Remove-Item` sin
  reintento se rendia al primer error (dejando el resto del arbol «entero»).
- **Arreglo** (sin relajar el control de que nada elevado quede en el PC): (1) el controlador borra arbol y TEMP ANTES de consultar ETW, con `Remove-ControllerTree`
  (8 intentos, ~7 s, quita ReadOnly/Hidden/System sin tocar enlaces y verifica); si no puede, sale con 1 y escribe `CONTROLADOR_ERROR arbol elevado sin borrar: <carpeta>: <ruta>: <error>
  (quedan: <rutas>)` en la salida y en `controlador.log`; la comprobacion final incluye `temp`. (2) El servidor deja primero `privado\parar` por SSH (`parada_controlador`, 60 s;
  solo administradores y SYSTEM pueden crearlo): el controlador lo mira en cada vuelta y sale con motivo `parada` sin depender de que sshd propague el EOF; si esa llamada falla,
  el EOF sigue siendo el camino. (3) `Close-TandaController`: cierra stdin y ESPERA hasta 60 s a que el controlador termine antes de matar ssh. (4) La comprobacion de fin espera 90 s
  (antes 30) y, si algo queda, dice QUE queda y las ultimas lineas de `controlador.log`. `PROBAR_CONTROLADOR.ps1` lo prueba (cierre sin rondas, parada por fichero, atributos,
  fichero abierto un instante y fichero que no se suelta con su mensaje). **Valorado y no hecho:** mover `arbol`/`temp` a `privado` (el aviso P3 de Opus: cuelgan de
  `salida-elevada`, legible por el trabajador) no simplifica la limpieza y cambia rutas del modelo de seguridad, los tests y la copia de evidencia: queda como issue aparte.

#### Pasos remotos con rastro y plazos por paso (ISA-2365)
El `-SoloCadena` real del 2-dic (kit `977e2652c`) abortó con «SSH falló; nunca apagar sin evidencia verificada: tiempo agotado» tras 300 s sin
decir qué llamada remota era. Reconstrucción con la evidencia (`aborto.json` y `TANDA-CADENA.log`), sin tocar el PC: inicio 14:15:24Z; el
aborto anterior de las 12:37Z (mismo flujo hasta la copia del kit) tardó 6,9 s en llegar a ella, así que preflight, higiene y disposición
son ≈7 s; la copia del kit (1051 ficheros, 90 MB) ≈16 s por diferencia (23 s − 7 s); la llamada que venció empezó a las 14:15:47Z (aborto − 300 s), es decir, **justo después
de la copia del kit: la primera llamada fue el sellado del kit (`New-TandaSealKitCode`: `icacls /setowner /T` y comprobación ACL de cada
elemento), que no se había ejecutado nunca en el PC**; la segunda candidata es la huella del CLI de licencia (`huella_cli`). **No es
determinable con certeza**: faltaba el rastro por paso (ahora existe). En el servidor el mismo código de sellado sobre una copia del kit
tarda ≈15 s (2,2 ms por elemento en la comprobación ACL) y no se cuelga, así que 300 s exigirían un PC ≥20× más lento (Defender sobre
cada fichero, icacls bloqueado) o una llamada que no termina; el siguiente aborto lo dirá. `task_info_error` («No se puede llamar a un método en una
expresión con valor NULL») no era el aborto en sí: en el PC `Get-ScheduledTask` devuelve `$null` sin error cuando la tarea no existe (en
ambos abortos no había llegado a registrarse) y `$i.LastRunTime.ToUniversalTime()` fallaba; la sonda ahora dice `task_info.existe=false`.

- **Rastro:** cada llamada remota escribe `PASO <nombre> <utc>` antes de lanzarse y `PASO_FIN <nombre> <utc> <ms> <ok|error|timeout>` al
  terminar, en la consola (`TANDA-CADENA.log`) y en `<destino>.pasos.log` junto a la carpeta de evidencia. Los nombres los fija el script
  (`[a-z][a-z0-9_]`, nunca datos del trabajador). `aborto.json` lleva `ultimo_paso` (nombre, inicio, fin, ms, estado), `pasos` (la lista),
  `task_info` (`existe`, `state`, `last_result`, `last_run_utc`), `remote_entries` (solo nombres, ya no ~2,7 MB de propiedades de PowerShell) y
  `kit_items` (cuántos elementos hay en el kit del PC: sirve para ver si el sellado/copia avanzó).
- **Plazos por paso** (s; antes todos 300): `preflight` 120, `higiene_tareas` 120, `disposicion` 300, `copia_kit` 1800, `sellado_kit` 900,
  `huella_cli` 120, `sesion_qa_vacia` 120, `copia_credencial` 120, `copia_corpus` 900, `sellado_medicion` 600, `arranque_controlador` 90
  (`ReadySeconds`), `tarea_trabajador` 120, `sondeo_evidencia` 60, `estado_tarea` 60, `copia_archivo_evidencia` 1800, `descarga_evidencia` 1800,
  `retirada_copia_temporal` 60, `hashes_elevados` 120, `barrido_huerfanos` 90, `barrido_aborto` 60, `parada_controlador` 60, `cierre_controlador` 150, `limpieza_medicion` 180, `apagado_tarea` 120, `ack_apagado` 15,
  `retirada_tarea` 60 y `aborto_sonda` 60. El mensaje del plazo vencido nombra el paso («el paso 'sellado_kit' no respondió en 900 s»). Solo
  cambian los plazos: ningún control de seguridad.
- `PROBAR_PASOS.ps1` (en el ensayo): con `scp`/`ssh` falsos que se cuelgan en la llamada N y bajo StrictMode comprueba que el aborto nombra el paso, el
  log y `aborto.json`; ejecuta la sonda en Windows PowerShell 5.1 real; y exige por AST que ninguna llamada remota de `TANDA.ps1` vaya sin paso y plazo.

#### Qué queda en el PC tras un aborto y cómo limpiarlo (ISA-2365)
- **La carpeta de la tanda abortada NO la limpia el siguiente arranque.** Cada tanda crea `C:\VantareQA\tanda-<UTC>` (nombre con la hora de
  inicio, nunca repetido), así que una carpeta vieja no estorba a la nueva. Al abortar, el `finally` del coordinador solo retira lo sensible
  de ESA sesión (`Remove-TandaRemoteMeasurement`: credencial QA, perfiles y `measurement-qa`/`qa-core`, y comprueba que quedan vacíos) y las
  tareas propias; el resto (`kit`, `privado`, `salida-elevada`, `evidence`, `diagnostico`, vacías o con el kit copiado) queda, es de
  solo administradores y no contiene credenciales. La evidencia útil ya está en el servidor (`aborto.json`). Para recuperar el espacio, a
  mano y desde una sesión administradora del PC: `Remove-Item -LiteralPath C:\VantareQA\tanda-<UTC> -Recurse -Force` (solo carpetas de
  tandas ya abortadas o ya copiadas; nunca la de una tanda en curso).
- **`C:\VantareQA` con permisos heredados (`QA_LAYOUT: la raiz ... no cumple la disposicion`) NO se recupera sola**, a propósito: corregirla
  con `Set-Acl` desde una sesión elevada permitiría a un proceso medio cambiarla por un junction entre la comprobación y el cambio y
  redirigir el cambio de dueño o de ACL a cualquier árbol. Hay que recrearla a mano UNA vez: comprobar que las evidencias de las tandas
  anteriores ya están en `D:\VantareServer\evidence\overlays-rune\tanda-pc-*`, borrar `C:\VantareQA` con una sesión administradora y volver
  a lanzar TANDA, que la crea de forma atómica con propietario Administradores y la DACL protegida de `Get-TandaLayoutSddl`.
- **Bloqueos esperables antes de lanzar** (son del diseño, no fallos): `BLOCKED_MEASUREMENT_AUTHORIZATION` si `-MedicionAutorizadaHasta`
  no es exactamente `yyyy-MM-ddTHH:mm:ssZ` (UTC), no es estrictamente futuro o pasa de **12 h** desde ahora (se comprueba al empezar, otra
  vez antes de copiar el kit y la tanda debe caber dentro: una tanda larga lanzada con poco margen se bloquea a mitad); `CITA-CANCELAR`
  activo en `D:\VantareServer\qa`; ventana `-NoAntesUtc`/`-LimiteUtc` fuera de hora; `BLOCKED_LICENSE_CONFIG` sin claves públicas en
  Machine; `BLOCKED_PYTHON` sin Python/Pillow/numpy; `Destino de evidencia ya existe`; y `GRAPHICS_DISABLED` si se intenta el sampler real
  en el servidor.

Pruebas de las rutas solo-cita (ISA-2365). El aborto del 2-dic en la cita real («The variable '$script:TandaScpExe' cannot be retrieved
because it has not been set», `Invoke-TandaScp` bajo `Set-StrictMode -Version Latest`) no lo veía ninguna prueba porque todas sustituían
`Invoke-TandaScp`/`Invoke-TandaSsh` por mocks. `PROBAR_ESTRICTO.ps1` ejecuta de verdad, bajo StrictMode Latest y con `scp.cmd`/`ssh.cmd` falsos
(códigos, salidas y esperas controlados), `Invoke-TandaScp` (0, código, plazo 124), `Invoke-TandaSsh` (salida, fallo, `CONTROLADOR_ERROR`,
plazo), la limpieza remota, `aborto.json` (con y sin PC), `Start/Close-TandaSampler`, `Copy-TandaSamplerOutput`, el archivo de evidencia y
su copia por scp, y además analiza el código de producción: ninguna `$script:X` puede leerse sin asignación a nivel de script (o
`Set-Variable`). Falla sobre el código anterior y la ejecuta el ensayo. No cubre `Invoke-TandaServer` de extremo a extremo (necesita el PC).

Dos usuarios distintos (ISA-2365). `-UsuarioSsh` (solo `vantare-qa`) es la
cuenta administradora local, solo SSH, con la que el servidor entra en el PC:
SSH, scp y el preflight usan `vantare-qa@100.83.142.118`. `-Usuario` (defecto
`isaac`) sigue siendo el usuario de la sesión interactiva, el que comprueba el
preflight (consola y `explorer.exe`, sesión única) y el principal de la tarea
Limited del trabajador. Cualquier otro destino se rechaza antes del primer SSH.
**`-UsuarioSsh isaac` está prohibido** para todo lo que ejecuta el servidor
(preflight, disposición, controlador y medición): con `isaac` por SSH volverían
el AutoRun de `cmd` de su HKCU (sshd usa `cmd /c` sin `/d`), las variables
`COMPlus_*` y los módulos de `Documents`. `isaac@` queda solo como acceso manual
de respaldo de la raíz. La cuenta la crea la raíz en el PC (administradora
local, sin inicio de sesión interactivo, solo la clave del servidor); sin ella,
el kit no puede lanzarse.

Qué defiende y qué no (leer antes de fiarse). `isaac` es administrador con UAC
en el nivel por defecto: **no es una frontera de seguridad**. Un proceso de
integridad media de `isaac` puede elevarse (auto-elevación de ciertos binarios
de Windows, o aceptando un aviso) y entonces escribir donde escribe un
administrador, incluida la clave de `vantare-qa` si la ve. Todo lo de esta
herramienta (carpetas solo de administradores, hashes, cuenta separada,
controlador verificado) es **defensa en profundidad frente a un proceso medio
de `isaac` o frente a un error**, no frente a un atacante que ya controle la
sesión de `isaac` con elevación. Riesgos que asume la cuenta dedicada: una
cuenta administradora persistente mientras exista (se acota con denegación de
inicio de sesión interactivo y remoto, contraseña inutilizable, clave solo del
servidor con `from=`, oculta y script de retirada) y que la clave del servidor
sea la misma que ya entra como `isaac` (con `AllowUsers`/`DenyUsers` o quitando
la clave de `isaac` en `administrators_authorized_keys`, decisión de Isaac).

Disposición por SID (`DISPOSICION_TANDA.ps1`, ISA-2365). Todo por SID, nunca
por nombre (Windows en español llama «Administradores» al grupo):
Administradores `S-1-5-32-544`, SYSTEM `S-1-5-18`, TrustedInstaller y OWNER
RIGHTS `S-1-3-4`. El SID del trabajador es el propietario de `explorer.exe` de
la sesión interactiva (`GetOwnerSid`, una sola sesión y un solo SID), no el de
la cuenta SSH. `C:/VantareQA`, la tanda, `kit` y `salida-elevada` son de
Administradores, con DACL protegida: escriben SYSTEM y Administradores
(incluida `vantare-qa`) y el trabajador solo lee. `evidence`, `qa-core`,
`measurement-qa` y `diagnostico` dan modificación al SID del trabajador. Las
carpetas nacen ATÓMICAS con su descriptor (`CreateDirectory` con
`DirectorySecurity`; si existen, se falla) y `kit` nace vacío y ya asegurado:
el kit se copia dentro, sin ventana entre copiar y sellar. Después se asigna
el propietario Administradores a todo el árbol y se comprueba que nada sea
modificable por otro ni un enlace. El trabajador repite la comprobación
(`Assert-TandaWorkspace`) antes de empezar. `PROBAR_DISPOSICION.ps1` ejecuta
el mismo código en `pwsh` 7 y en Windows PowerShell 5.1 sobre una carpeta
temporal del servidor y rechaza permisos amplios y enlaces. El kit queda de
solo lectura para el trabajador: si algo escribía junto a los binarios, fallará
al primer uso en el PC (paquete 6).

Raíz existente y `measurement-qa`. Si `C:/VantareQA` ya existe y no cumple la
disposición (propietario Administradores, DACL protegida exacta) **se aborta
sin tocarla**: corregirla con `Set-Acl` dejaría que un proceso medio la
cambiara por un junction entre la comprobación y el cambio. La raíz de tandas
antiguas hay que borrarla a mano UNA vez (y dejar que TANDA la cree). Por la
misma razón `measurement-qa` es solo de administradores (el trabajador solo
lee): el servidor escribe ahí la credencial, el registro y el corpus y los
borra al terminar (la limpieza elevada no recorre `qa-core`, que es del
trabajador y la limpia él, sin seguir enlaces). Si el servidor muere a mitad,
la credencial queda en `measurement-qa` hasta la siguiente limpieza.

Para una cita limitada a paridad visual y ciclo de vida, usar el workflow
`QA kit artifacts` de nightly. La rama `qa-kit/<sha8>` debe apuntar al SHA ya
integrado. Con el ID del run push exitoso, importar con `COMPILAR_TANDA.ps1
-Source <worktree-limpio> -SourceSha <sha-completo> -CiRunId <run-id>
-Output <importación-nueva>`. Esta opción consulta un run, descarga un
artefacto y verifica el SHA y los seis ejecutables del recibo original.
La importación no entra en la cola de compilación.

Empaquetar con `preparar_tanda.py --repo <worktree-limpio> --visual-sha
<sha-completo> --binary-directory <importación-nueva>/bin --output <kit-nuevo>`.
El kit incluye los dos overlays, el launcher real y `lifecycle.exe` del mismo
run, con sus hashes en `binarios.json` y `manifiesto.json`. El recibo original
`ci-binarios.json` conserva también los hashes de Core y Services de CI.
Ejecutar `TANDA.ps1 -SoloVisual` en los modos Validar, Ensayo y Servidor. El
manifiesto declara `visual-lifecycle` y cero rondas. El coordinador transmite
ese alcance al trabajador limitado y conserva la verificación de evidencia y
las condiciones de apagado. El modo completo mantiene la comprobación Machine.

Rune despacha `--capture-scene` antes de entrar en el host; GPUI despacha
`--capture-batch` antes de abrir el feed de derechos. Ambos leen entradas
guardadas. Cada captura del manifiesto nombra su `instance` y la tanda la pasa
siempre a Rune con `--instance`: el lector de layouts añade a Session Alerts la
compañera `<id>-mini` y descarta una mini sin principal, así que el layout de
una mini incluye también su principal (mismos ajustes, sin `companionFor`). Los cuatro tests de ciclo de vida arrancan un launcher real con
`--overlays-bin` y un núcleo sintético propio de los tests. La tanda visual
invoca los mismos cuatro escenarios vía `lifecycle.exe rune-lifecycle
<eof|restart|exit-zero|single>`, como hace el wrapper ignorado. El ensayo de
servidor comprueba el guard Rune (6) y simula los cuatro escenarios sin
ejecutar el arnés, registrar el sampler ni consultar Machine. GPU, capturas
reales y ciclo de vida interactivo se verifican en la cita.

TANDA exige -PythonExe con ruta absoluta al Python del PC, versión 3.11 o
superior (hashlib.file_digest); cada invocación lleva -I, también
análisis/diff y ensayos. No se busca ni ejecuta python por PATH. Para el
ensayo servidor usar C:/Program Files/Python313/python.exe. El preflight de
privados responde siempre con QA_PRIVATE_PREFLIGHT_OK o el mensaje fijo
QA_PRIVATE_PREFLIGHT_FAILED y salida distinta de 0, sin traceback ni rutas.
Capturas/lifecycle/host/núcleo trabajan con token Limited (pwsh 7). Lo
elevado se ejecuta SOLO con Windows PowerShell 5.1 del sistema
(`C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`, ruta fija sin
enlaces ni copias modificables) y SIN tarea Highest.

Controlador elevado del sampler (ISA-2365). El servidor lanza por SSH, con
`vantare-qa`, UN controlador por tanda (`SAMPLER_CONTROL.ps1`, lado servidor en
`CONTROLADOR_TANDA.ps1`):
- **Código por stdin, verificado.** La línea de comandos entra por `cmd.exe`,
  fija literales (`SystemRoot`, `PATH`, `PATHEXT`, `PSModulePath`, `TEMP`),
  vacía una lista cerrada de variables del CLR (`COR_*`, `CORECLR_*`,
  `COMPLUS_*`, `APPDOMAIN_MANAGER_*`, `DOTNET_STARTUP_HOOKS`; sin `for /f`) y
  lanza `powershell.exe` 5.1 por ruta literal. Su arranque `-EncodedCommand`
  lee stdin hasta la marca `#FIN-CARGA`, comprueba el SHA-256 que fijó el
  servidor y solo entonces ejecuta (si no, sale con 97 sin ejecutar nada). El
  controlador no se ejecuta con `-File` sobre el kit.
- **Árbol elevado.** Copia `MUESTREAR.ps1`, `FAMILIA.ps1`, los `.cs` y
  PresentMon del kit sellado a `salida-elevada/arbol` (carpeta solo de
  administradores creada atómica), verifica el hash que fijó el servidor, y
  solo ejecuta esa copia; antes de cada ronda re-verifica hashes y rechaza
  ficheros sobrantes. Al terminar lo borra y el servidor lo comprueba.
- **Una petición por ronda.** El trabajador (Limited) escribe
  `evidence/perf/<id>/sampler-pedido.json` (solo `{"id":"<id>"}`, ≤ 256 B). El
  controlador sondea cada 50 ms y acepta solo el SIGUIENTE id del manifiesto, una
  vez y en orden; segundos, PresentMon y opciones salen del manifiesto, nunca del
  pedido. No escribe, borra ni renombra nada en `evidence` (junctions), y rechaza
  reparse points. La identidad del host (`root-info.json`) la copia validada
  (cinco campos, formato estricto) a `salida-elevada/<id>`, que es lo que lee
  MUESTREAR.
- **Resultados.** `salida-elevada/<id>` (muestreo, `sampler.log`,
  `hashes.json` con el SHA-256 de cada fichero y, al final, `sampler-result.json`).
  El trabajador lo copia a la evidencia.
- **Vida y cierre.** `controlador.json` (PID, hora, elevación). Sale en EOF de
  stdin (el servidor cierra al verificar la evidencia, o cae SSH), al llegar el
  plazo `LimiteUtc` o con una ronda excedida. Corre dentro de un Job que
  cierra todo su árbol al salir (MUESTREAR y PresentMon), con los hijos con
  entorno de lista blanca y `TEMP` solo de administradores. Para sesiones ETW
  `vantare141-*`/`vantare-sonda-*` al empezar y al terminar.
- **Lecturas con tiempo límite.** Un proceso del usuario puede poner un oplock sobre
  `sampler-pedido.json` o `root-info.json`: abrir el fichero se queda bloqueado. Las lecturas
  de evidencia van en una tarea aparte con tiempo límite (una sola pendiente por ruta), así el
  bucle sigue vigilando plazo y EOF. La comprobación de vida del controlador desde el trabajador
  (Limited) usa CIM (`Win32_Process.CreationDate`), no `Get-Process` (acceso denegado a procesos
  elevados de otra cuenta); se prueba de verdad en el PC en el paquete 6.
- Antes de crear nada, el servidor aborta si existe cualquier tarea `Vantare*`
  con RunLevel Highest (no borra ninguna).

Saneado de TODO lo elevado por SSH (ISA-2365, defensa en profundidad). Aunque
`vantare-qa` solo tenga HKCU propio, cada comando que el servidor manda al PC
entra por el mismo arranque verificado que el controlador (`Invoke-TandaSsh`):
`cmd.exe` con literales y la lista cerrada de variables del CLR vaciada,
`powershell.exe` 5.1 por ruta literal (nunca `pwsh` de PATH) y el código por
stdin con su SHA-256 fijado por el servidor (alterado o truncado: sale con 97
sin ejecutar nada). El preámbulo `ENTORNO_ELEVADO.ps1` vuelve a fijar
`PSModulePath` y `PATHEXT` (5.1 los cambia al arrancar), exige los literales,
rechaza cualquier variable con prefijo `COR_`/`CORECLR_`/`COMPLUS_`/
`APPDOMAIN_MANAGER_` (y `DOTNET_STARTUP_HOOKS`) y el token de Administradores.
La carga es ASCII (si no, se rechaza antes de lanzar ssh), sin la marca
`#FIN-CARGA` dentro, con tiempo límite (300 s) y el error llega en texto, saneado.
`tar` y `icacls` se llaman por ruta literal. `PROBAR_SSH.ps1` prueba el
`Invoke-TandaSsh` real con un «ssh» de ensayo.

Origen de las herramientas (ISA-2365). `TANDA.ps1 -Modo Servidor` exige, antes
del primer SSH, que el `tools_sha` del manifiesto sea ancestro de `origin/nightly`
del repositorio de ensayo (`TOOLS_UNVERIFIED` si no): las herramientas elevadas del
kit no pueden venir de una rama sin fusionar, igual que ya se exigía al `source_sha`
de los binarios. El Ensayo no lo exige. `preparar_tanda.py` aborta si el checkout de
herramientas tiene ficheros versionados modificados o borrados y si el muestreador no
trae las correcciones de #2976: toda mención de `powercfg` en su código (sin
comentarios) debe ser `(Join-Path ([Environment]::SystemDirectory) 'powercfg.exe')`,
así que `& powercfg`, `& 'powercfg'`, `powercfg.exe`, `Start-Process` o `cmd /c` se
rechazan. `PROBAR_FUENTE_HERRAMIENTAS.ps1` prueba lo primero con un repositorio de
prueba. Los kits sellados antes de fusionar (por ejemplo los provisionales de
`vantare-qa-20261202-dd9a91d16`) no se pueden lanzar hasta resellarlos con `TOOLS`
explícito apuntando a un nightly limpio: `RESELLAR.sh` usa por defecto un worktree
concreto, así que hay que pasarlo siempre.

Lecturas elevadas de datos del trabajador (ISA-2365). El trabajador es dueño de `evidence/`, `diagnostico/` y `qa-core/` y puede
cambiar en cualquier momento un fichero por un enlace simbólico, una carpeta por un junction (también hacia una ruta de red, que haría
autenticarse a la cuenta elevada por SMB), convertir EN SITIO una carpeta vacía en junction, o dejar un fichero con dos enlaces duros.
`Test-Path`, `Get-Content`, `Get-FileHash`, `Set-Content` y `scp` siguen todo eso y vuelven a resolver la ruta en cada llamada.
Reglas: (A) **lo elevado nunca crea, escribe ni borra nada bajo carpetas del trabajador**; lo que escribe va a `<tanda>\privado`
(solo SYSTEM y Administradores, sin lectura para usuarios: copia del archivo de evidencia, registro y señal del controlador) o a
`salida-elevada`. El ACK `copia-servidor.json` ya no existe: la huella de la copia verificada viaja como argumento
`-CopiaVerificada` de la tarea de apagado que registra el servidor, y el trabajador la compara con su `evidence-hashes.json`.
(B) Todo acceso elevado a esas carpetas pasa por `TandaFs.cs` (misma fuente en TANDA por SSH y en el controlador del sampler;
MUESTREAR también, para bloquear la imagen del proceso medido con `Lock-RootImage`; `PROBAR_CONTROLADOR.ps1` exige que la copia embebida sea idéntica y `test_compilar_tipos.ps1`, en `pruebas-rune`, que lo sea la del muestreador): se abre UNA raíz
de confianza (solo administradores) y cada componente se abre con `NtCreateFile` **relativa al handle anterior**, con `OBJ_DONT_REPARSE`
+ `FILE_OPEN_REPARSE_POINT` y sin `FILE_SHARE_DELETE`; no se vuelve a abrir nada por ruta absoluta. Un reparse point (también el de la
carpeta ya fijada, convertida en sitio) hace fallar la apertura CERRADA; si el sistema no admite `OBJ_DONT_REPARSE` falla cerrado, sin
camino alternativo. Los ficheros deben ser de disco, sin reparse point ni más de un enlace duro; la enumeración es por handle
(`NtQueryDirectoryFile`). Nunca se acepta una ruta UNC, `\\?\` ni `\??\`. Los errores son tipados (`TandaFsException.Kind`), no se
distinguen por su texto. (C) Todas las esperas tienen plazo: el `scp` va por `Invoke-TandaScp` (`Invoke-TandaProcess` con plazo total) y
el controlador lee el pedido y hace el hash de los ficheros de cada ronda con plazo (un oplock del trabajador no lo congela).
`evidence.tar` se lee de un solo handle (tamaño, hash y copia a `privado`, con el tope también durante la copia) y el `scp` sale de esa
copia. La limpieza elevada solo borra en `measurement-qa` (de administradores) y cuenta `qa-core` sobre el handle fijado; tolera que no
exista y rechaza un enlace.

Publicación de la salida de ronda (ISA-2365). El registro y la señal del controlador viven en `privado`, que el trabajador no puede abrir.
La salida de cada ronda se PRODUCE en `privado\<id>` (MUESTREAR, `root-info.json`, `hashes.json`, `sampler-result.json`) y se PUBLICA en
`salida-elevada\<id>` desde una tarea con plazo: `CAPTURA-LISTA.json` en cuanto aparece y, al cerrar la ronda, el resto con `hashes.json`
y, el último, `sampler-result.json`. Cada fichero se escribe ENTERO como `<nombre>.<guid>.tmp` y se mueve al nombre final SIN
sobrescribir (`File.Move` falla si existe): el nombre final nunca existe vacío ni parcial para un lector concurrente
(`PROBAR_PUBLICACION.ps1`, con 5.1 y 7; sobre la versión anterior, que creaba y luego copiaba, un lector veía ficheros incompletos). Una
creación que se quede esperando (un lease del trabajador sobre la carpeta pública) no congela el bucle, que sigue vigilando plazo y EOF
(`PROBAR_CONTROLADOR.ps1`, con un gancho solo de modo prueba que simula la espera: en este Windows no se pudo conseguir un lease de
directorio real); si la publicación no termina en 30 s la ronda falla. El trabajador lee lo publicado con UNA regla
(`Read-TandaPublished` en `SEGURIDAD_TANDA.ps1`): un `sampler-result.json` o `CAPTURA-LISTA.json` que existe pero está vacío, parcial,
ilegible, sin `code`/`ready`, con un `code` que no es un entero o con un `ready` que no es el booleano `true` es «todavía no» (o, si
`ready` es `false`, un fallo) y, pasado el plazo del que espera, un FALLO; ningún valor por defecto da éxito
(`PROBAR_LECTORES_PUBLICADOS.ps1`, encadenada desde `PROBAR_CONTROLADOR.ps1`).
`PROBAR_FS_SEGURO.ps1` (pwsh 7 y 5.1, incluida la carpeta convertida en junction EN SITIO tras fijarla), `PROBAR_LECTURAS_ELEVADAS.ps1`
(el código remoto real en 5.1 contra un trabajador hostil, la limpieza completa con la ruta `C:/` real y sin `qa-core`, y que nada
elevado cambie nada bajo `evidence/`) y `PROBAR_ENLACE_PEDIDO.ps1` (la carrera con el código real del controlador) lo prueban; fallan
sobre el código anterior.

Pruebas adaptativas (ISA-2365). Ninguna prueba de carrera ni de plazos depende de cuánto tarde el servidor: las carreras
(`PROBAR_ENLACE_PEDIDO.ps1`, `PROBAR_FS_CARRERA_ENSITIO.ps1`, `PROBAR_FS_SEGURO.ps1`, `PROBAR_PUBLICACION.ps1`) duran HASTA examinar un
mínimo de lecturas (y al menos unos segundos) o hasta un tope generoso (300 s); solo si agotan el tope sin llegar al mínimo fallan con
`ENSAYO_INSUFICIENTE`, que NO es una aceptación del controlador (las aserciones de seguridad, como `accepted = 0` o 0 fugas, no se relajan y
se evalúan siempre). `PROBAR_CONTROLADOR.ps1` distingue en su mensaje «aceptó», «ENSAYO_INSUFICIENTE» y «falló sin explicación de seguridad»
(`Assert-ChildPass`); sus esperas (`Wait-Until`) usan el plazo nominal ×4 (mínimo 60 s) y los topes «sale por EOF a tiempo» y de lectura con
oplock son 60 s y 30 s: un cuelgue real sigue fallando, una carga ajena no. El plazo ABSOLUTO que fija la prueba de plazo se dimensiona
con el arranque más lento visto (`max(25, 3×arranque+20)` s, con la ronda colgada en el máximo del contrato: 120 s + 60 s de margen; nunca
valores fuera de contrato). Los plazos de los scripts de regresión locales del ensayo (`TANDA.ps1`, `Get-TandaTestTimeout`) son el nominal ×4,
y `test_preparar_tanda` no exige git dentro de la copia del kit. Las pruebas de `pruebas-rune/muestreador` solo usan
`WaitForExit(30000)` (esperas de cierre) y no se tocaron en este PR.

Imagen medida (ISA-2365). La identidad que el controlador valida (`root-info-controlador.json`) incluye el `image_name` y el
`image_sha256` que declara el trabajador; el servidor ya NO los acepta tal cual: `Assert-TandaMeasuredImage` (en
`Assert-TandaServerAnalysis`) los coteja con el exe del motor de la ronda en el MANIFIESTO del kit (`bin/vantare-overlays.exe` para
`gpui`, `bin/vantare-overlays-rune.exe` para `rune`, con el SHA-256 que el servidor verificó al cargar el kit). Un hash ausente, mal
formado o distinto, el nombre de otro motor, o un manifiesto que no declara ese exe invalidan la ronda con `QA_IMAGEN` (fallo cerrado;
mayúsculas y minúsculas del hash se tratan igual). El host se lanza con la ruta `Get-TandaHostImagePath` (separadores `\`, solo los dos
exes del contrato), y `PROBAR_RUTA_HOST.ps1` lo comprueba con un proceso real. Esto cubre el cotejo con el manifiesto; que la imagen
medida sea el fichero que el controlador bloqueó ANTES de que el trabajador lance nada es el rediseño pendiente (issue #2992).

Riesgos residuales conocidos de la publicación (issues abiertos, ISA-2365):
(a) `arbol` y `temp` (el árbol elevado verificado y su `TEMP`) cuelgan de `salida-elevada`, que el trabajador puede leer (no escribir);
moverlos a `privado` toca `CONTROLADOR_TANDA.ps1` y sus pruebas.
(b) Un hilo del controlador atascado en una operación del sistema que no se puede cancelar (una creación bloqueada) no está probado más
allá de que el bucle sigue y el proceso sale por EOF/plazo; el proceso muere con su Job.
(c) Con rondas fallidas (124/125) el árbol del hijo se cierra con el Job del controlador, no antes de escribir `sampler-result.json`;
matarlo antes exige tocar la guarda de procesos.
(d) El presupuesto de publicación del controlador (30 s) frente al margen de espera del trabajador (100 s por ronda) y el de arranque
(20 s para `CAPTURA-LISTA`): una creación lenta puede hacer que el trabajador agote antes su plazo; es un fallo seguro (aborta sin apagar).
(e) No se ha podido reproducir un lease de directorio real en este Windows: la publicación bloqueada se prueba con un gancho solo de modo
prueba.
(f) El `.tmp` es visible: el trabajador (que lee `salida-elevada`) puede abrirlo sin `FILE_SHARE_DELETE` o con un oplock, de modo que el
`Move` y el `Delete` del controlador fallan; la ronda falla (cerrada) y queda un residuo `.tmp`. No se cambian permisos del `.tmp`: la
tarea sigue siendo desechable y el servidor rechaza cualquier residuo en `muestreo/`.

Integridad de resultados (ISA-2365). La evidencia pasa por manos del usuario
(`evidence` es escribible por él), así que no es la referencia de lo que midió
el sampler elevado. El servidor lee por SSH el `hashes.json` de cada ronda en
`salida-elevada` (solo administradores) y, tras copiar la evidencia, exige que
cada fichero listado esté idéntico en `perf/<id>/` (SHA-256), que existan
`sampler-result.json` y `muestreo/completo.json`, que no haya ficheros de
`muestreo/` que el controlador no produjo y que el `hashes.json` copiado sea el
mismo; una ronda ausente o un CSV alterado, borrado o inventado aborta sin ACK
ni apagado (`QA_INTEGRIDAD`). `root-info.json` del
trabajador queda fuera del hash, pero el controlador elevado guarda el suyo
(`root-info-controlador.json`) y el servidor compara con él el PID y la fecha de
creación que declara el trabajador. El archivo `evidence.tar` ya no lo crea el servidor elevado: lo
hace el trabajador (Limited) en `diagnostico/` con un marcador `evidence-tar.json`
y, si hay algún enlace en la evidencia, no se archiva; el servidor solo calcula
su hash y lo verifica tras la copia. Lo que el trabajador deriva de los CSV
(`resultado.json`) ya no se acepta sin más: tras verificar los hashes el
servidor ejecuta `medidas.py` (`-I -B`, Python del servidor) sobre los CSV
verificados con la identidad del controlador y comprueba que el ancla de QPC
cae dentro de la ventana del sampler; las 11 cifras del `resultado.json` del
trabajador deben coincidir con `resultado-servidor.json` (`QA_INTEGRIDAD` si no).
El archivo de evidencia tiene un tope de 2 GB (`QA_EVIDENCIA`), comprobado antes
de archivar y de nuevo en el servidor antes de copiarlo (disco D:). `PROBAR_INTEGRIDAD.ps1` lo
prueba con el código remoto real en Windows PowerShell 5.1.

`pwsh` del trabajador. `vantare-qa` no ve `pwsh` (su PATH no lo tiene y el paquete de la
Store no se puede lanzar como otra cuenta), así que la tarea del trabajador (Limited,
Interactive, de `isaac`) se registra con la RUTA ABSOLUTA del alias de pwsh del PERFIL de
`isaac` (`<perfil>\AppData\Local\Microsoft\WindowsApps\pwsh.exe`), con el perfil leído por
el SID del propietario de `explorer.exe` (ProfileList), validado por el preflight (existe) y
por patrón de ruta. El alias es aceptable porque el trabajador NO es elevado; todo lo
elevado sigue siendo `powershell.exe` 5.1 por ruta literal. `TEMP`/`TMP` de las cargas SSH
son `C:\Windows\Temp\Vantare-qa-ssh`, creada atómica solo de administradores: si ya
existe y no cumple, se aborta y un administrador la borra a mano. El arranque que verifica
el hash no usa cmdlets (solo tipos de .NET), para que nada se autocargue antes de la
verificación. Que el Programador lance el trabajador así se verifica en el PC (paquete 6).

`PROBAR_CONTROLADOR.ps1` ejecuta el controlador REAL (5.1, el mismo arranque por
hash, aquí con `cmd.exe` haciendo de `sshd`) con una MUESTREAR simulada y una
disposición real por SID: pedidos fuera de orden, grandes, con campos de más o
por enlace; identidad inválida; evidencia intacta; EOF, plazo y ronda excedida
(el Job se lleva a MUESTREAR); carga, kit o árbol alterados; entorno hostil. No
demuestra que PresentMon lanzado desde la sesión SSH vea la sesión 1 ni que la
sesión SSH de `vantare-qa` sea elevada: es el primer acceso (solo lectura) y la
sonda 2.

GetLastInputInfo NO detecta de forma fiable un volante/DirectInput. La
constante TandaGameProcesses añade iRacing, ACC/EVO, AMS2, rF2, SimHub y otros
simuladores; Steam se bloquea solo con modo gamepadui/bigpicture/tenfoot. No
se cierra ninguna aplicación. Shutdown lleva el comentario «Tanda QA de
Vantare: apagado automático» y vigila los 60 s: entrada/juego/cambio de sesión
provoca shutdown /a y accepted=false. El servidor siempre lanza
GRAPHICS_DISABLED antes de cualquier intento de apagar.

Los horarios requieren UTC ISO terminada en Z, sin espacios ni código. La
evidencia solo conserva estado.kind y catálogo de los derechos, sin sujetos
ni identificadores. evidence-hashes.json se publica por .tmp+rename. La
extracción tar valida todos los headers primero y rechaza enlaces duros,
simbólicos y tipos no regulares antes de crear salida. completed_without_error
indica fin sin errores; no pretende certificar una limpieza no observada.

### Cita visual programada en el servidor

**NO SE REGISTRA NINGUNA CITA REAL hasta hacer el ensayo con LogonType Password y SSH real (P1-1). Ese ensayo se hace el día que Isaac fije la hora, ANTES de la cita, con su PC encendido.**

La raíz registra una sola tarea tras la autorización de Isaac para esa fecha.
El controlador sirve para las 223 parejas visuales y los cuatro escenarios
de ciclo de vida. La medición tiene su propio protocolo.

1. Preparar una carpeta con permisos de Administrator, el preflight visual
   v2 fechado para la cita, el ZIP aprobado, su staging exacto y el recibo
   del ensayo que exige el preflight. Fijar el inicio del preflight a
   `visual_utc` menos cinco minutos y el fin a `visual_utc`. El v2 comprueba
   Python antes de consultar sesión y discos.
2. Guardar `cita.json` con `preflight_utc` y `visual_utc` en UTC
   `yyyy-MM-ddTHH:mm:ssZ`, `source_sha`, `zip_sha256`, `preflight_sha256`,
   `launcher_sha256` y `task_sha256` (de los dos scripts de la tarea)
   en minúsculas y rutas absolutas `zip`, `kit`, `preflight` y `output`.
   Fijar `modo` a `real`. `ensayo` requiere el guard sin gráficos y nunca
   selecciona TANDA en modo Servidor. Una variable Machine no elige el modo.
   Fijar también el booleano JSON obligatorio `apagar`. Con `false` el
   servidor copia y verifica la evidencia completa, deja el PC encendido
   y registra `COMPLETADO_SIN_APAGADO`.
   El ZIP debe incluir un TANDA con `-CitaProgramada`. Si el kit anterior no
   lo admite, hay que preparar y aprobar un ZIP nuevo para la siguiente cita.
   Usar el hash del ZIP aprobado para la cita. La salida real es
   `D:/VantareServer/evidence/overlays-rune`.
3. Preparar una acción con la ruta absoluta de PowerShell 7 y argumentos
   `-NoProfile -NonInteractive -File "<ruta>/LANZAR-CITA.ps1" -Cita "<ruta>/cita.json" -CitaSha256 <SHA-256 de cita.json>`.
   `TAREA-CITA.ps1` define `New-CitaTaskDefinition`: recibe la acción,
   la hora del preflight en hora local del servidor y la cuenta Administrator.
   En el registro real, el Programador solicita la contraseña en su interfaz,
   con «Ejecutar tanto si el usuario inició sesión como si no» y acceso de red
   para el SSH ya configurado. Disparador único, una instancia (`IgnoreNew`),
   cero reinicios y cero arranques tardíos. Verificar la tarea ya registrada
   con `Assert-CitaRegisteredTask <nombre> $action <cuenta> $at`; lee el XML
   del Programador y coteja principal Password, disparador y acción fijada.
4. Para cancelar antes de la tanda, crear
   `D:/VantareServer/qa/CITA-CANCELAR`. Se comprueba al inicio, antes y
   después del preflight y mientras el controlador espera el inicio visual.
   Si no se puede enumerar la carpeta de control en D:, se aborta. TANDA
   vuelve a comprobar antes de copiar, arrancar el trabajador y solicitar el
   apagado, después de verificar la evidencia. Un aborto deja el equipo encendido.
   La salida gráfica se ejecuta solo en el PC.
5. Leer `RESULTADO-CITA-<UTC>.json`, su línea `.txt` y el log indicado.
   El `.lock` impide volver a ejecutar la misma cita. Un preflight no
   satisfactorio es un aborto terminal.

`PROBAR_CITA_PROGRAMADA.ps1 -Salida <directorio-nuevo>` registra
`VantareCitaEnsayo` a +3 minutos con perfil S4U, SSH falso y
`VANTARE_SIN_GRAFICOS=1`. Extrae una copia nueva del ZIP histórico
be17532a5 y usa su preflight v2 archivado. El caso positivo ejecuta
`TANDA -Modo Ensayo` con el guard 6.
El ensayo guarda el log y retira su tarea.

El ensayo Password con SSH real está pendiente. La raíz hace la prueba
el día que Isaac fije y dentro de una ventana autorizada previa a la cita.
Hace falta la misma
cuenta Administrator del servidor que usará la cita, su contraseña por
canal seguro (nunca en el repositorio) y acceso SSH real al PC con su
huella ya verificada. La comprobación es de solo lectura.

1. Preparar un script temporal que ejecute una única consulta inocua
   `ssh.exe -o BatchMode=yes -o ConnectTimeout=15 -o StrictHostKeyChecking=yes vantare-qa@100.83.142.118 "exit 0"`.
   Fijar la ruta absoluta local de ssh.exe. Guardar stderr y el código local
   en un log, devolver ese código y usar el known_hosts del mismo usuario.
   La consulta es de solo lectura y no abre ventanas en el PC. Declarar
   `param([string]$CitaSha256)` en el script y, antes del SSH, comprobar que
   coincide con `(Get-FileHash -LiteralPath $PSCommandPath -Algorithm SHA256).Hash`.
   La acción termina en `-CitaSha256 <SHA-256 del script de prueba>`.
2. Crear una tarea desechable `VantareCitaEnsayoRed` con
   `New-CitaTaskDefinition $action $at <cuenta>`, sin `-SinRed`, a +3 min.
   Registrar desde la interfaz con «Ejecutar tanto si el usuario inició
   sesión como si no», contraseña de la cuenta y acceso de red. Cerrar su
   sesión interactiva del servidor antes de la hora.
3. Exportar el XML de la tarea registrada con
   `Export-ScheduledTask -TaskName VantareCitaEnsayoRed | Set-Content -Encoding unicode -LiteralPath D:/VantareServer/evidence/overlays-rune/VantareCitaEnsayoRed.xml`.
   Desde otra cuenta, con `TAREA-CITA.ps1` cargado, ejecutar
   `Assert-CitaRegisteredTask VantareCitaEnsayoRed $action <cuenta> $at` sin
   `-SinRed`. Verificar `LastTaskResult=0` y código SSH 0 en el log.
   Retirar solo la tarea de prueba. Si falla, no registrar la cita.
