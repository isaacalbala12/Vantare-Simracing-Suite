import type { AnalysisSessionSummary } from "../../contract/generated/analysis";
import { recordingGroup, recordingZone } from "../app/analysis-dates";
/** Espacios de no separación (U+00A0): el tramo no se corta al ajustar líneas. */
export const unbroken = (text: string) => text.replaceAll(" ", "\u00a0");
/** Qué falta de una grabación (issue 2883), cada tramo entero. */
const lostPart = {
  part: unbroken("una parte"),
  end: unbroken("el final"),
  both: unbroken("una parte y el final"),
};
/** Por qué falta (issue 2916). Con dos motivos se puede partir antes de la «y». */
const lostCause = {
  captureBackpressure: unbroken("· el PC iba muy cargado"),
  writerDown: unbroken("· falló el guardado"),
  mixed: `${unbroken("· el PC iba muy cargado")} ${unbroken("y falló el guardado")}`,
};
export const analysisText = {
  title: "Análisis",
  recordings: "Grabaciones",
  games: { lmu: "LMU", acc: "ACC" },
  unknownGame: "Juego sin identificar",
  laps: "Vueltas",
  today: "Hoy",
  yesterday: "Ayer",
  week: "Esta semana",
  older: "Antes",
  open: "Abrir",
  track: "Circuito sin identificar",
  car: "Coche sin identificar",
  moreSessions: (count: number) =>
    `+${count} ${count === 1 ? "sesión" : "sesiones"}`,
  moreSessionsHelp: (count: number) =>
    count === 1
      ? "1 sesión más en esta grabación"
      : `${count} sesiones más en esta grabación`,
  recordingBest: "Mejor vuelta de la grabación",
  practice: "Práctica",
  qualifying: "Clasificación",
  race: "Carrera",
  other: "Otra sesión",
  interrupted: "Interrumpida",
  sessionNumber: (number: number) => `Sesión ${number}`,
  closingPosition: (position: number) =>
    `Posición al cerrar la sesión: ${position}`,
  dash: "—",
  search: "Circuito, coche o sesión",
  clear: "Borrar búsqueda",
  stillReading: (left: number) =>
    left === 1
      ? "Sigue leyendo: falta 1 grabación por mirar."
      : `Sigue leyendo: faltan ${left} grabaciones por mirar.`,
  noResults: "Ninguna grabación coincide con la búsqueda",
  date: "Fecha",
  when2: "Cuándo",
  vehicle: "Coche",
  session: "Sesión",
  see: "Ver vueltas",
  seeRecording: (name: string) => `Ver vueltas: ${name}`,
  recordingsCount: (count: number) =>
    count === 1 ? "1 grabación" : `${count} grabaciones`,
  used: (size: string) => `Ocupan ${size}.`,
  incompleteShort: "Se cortó antes de acabar; lo grabado vale",
  unreadableShort: "El archivo parece dañado",
  incompatibleShort: "Actualiza Vantare para abrirla",
  goHome: "Ir a Inicio",
  twoLaps: "Con dos vueltas ya puedes ver dónde pierdes tiempo.",
  pick: "Elegir grabación",
  all: "Todas las grabaciones",
  data: "Ver datos",
  dataTitle: "Datos de la grabación",
  close: "Cerrar",
  liveNow: "Se está grabando ahora",
  noReadable: "Aún no hay ninguna grabación que abrir",
  noReadableHelp:
    "Podrás verla en cuanto salgas de la sesión o cierres el juego.",
  noLaps: "Esta grabación no tiene vueltas",
  needTwo: "Hace falta otra vuelta para comparar",
  needTwoHelp: "Elige como A y B dos vueltas completas de esta grabación.",
  ideal: "Con tus mejores sectores",
  lapsTitle: "Vueltas",
  bestShort: (time: string) => `mejor ${time}`,
  yourBest: "mejor vuelta",
  sessionColumn: "Vueltas",

  best: "Mejor vuelta",
  size: "Tamaño",
  state: "Estado",
  complete: "Completa",
  unconfirmed: "Incompleta",
  reason: "Motivo",
  // Issue 2884: sin coma, así que cada motivo se lee entero.
  saveFailure: {
    writerDown: unbroken("falló al guardar"),
    finishTimeout: unbroken("el guardado no terminó a tiempo"),
  },
  saved: "Se guardó",
  // Cada tramo se lee entero: el texto solo puede partirse antes de «·».
  savedUntil: (complete: number, partial?: number) =>
    [
      `hasta la vuelta ${complete} completa`,
      ...(partial === undefined ? [] : [`· la ${partial} a medias`]),
    ]
      .map(unbroken)
      .join(" "),
  lost: "Se perdió",
  // Sin un motivo que decir, solo el tramo. Con él, como en «Se guardó», la
  // línea se parte antes de «·».
  lostValue: (part: keyof typeof lostPart, cause?: keyof typeof lostCause) =>
    cause ? `${lostPart[part]} ${lostCause[cause]}` : lostPart[part],
  locked: "Abierta por otro programa",
  closing: "Se está terminando de guardar",
  incompatible: "De otra versión",
  unreadable: "No se puede leer",
  recording: "Grabando ahora",
  automatic: "Grabación automática",
  enabled: "Activada",
  disabled: "Desactivada",
  local: "Todo se guarda solo en tu PC.",
  idle: "Se graba sola cuando sales a pista.",
  empty: "Todavía no hay grabaciones",
  emptyHelp:
    "Vantare graba tus vueltas solo cuando sales a pista. Cuando termines la sesión, la verás aquí.",
  how: "Cómo funciona",
  steps: "Sales a pista → se graba sola → al terminar la abres aquí.",
  loading: "Buscando grabaciones…",
  opening: "Leyendo vueltas…",
  openingHelp: "Puede tardar unos segundos.",
  cancel: "Cancelar",
  retry: "Volver a intentar",
  back: "Volver a la lista",
  off: "La grabación automática está apagada",
  offHelp:
    "Enciéndela para que Vantare guarde tus vueltas al salir a pista. Todo se guarda solo en tu PC.",
  settings: "Activar en Ajustes",
  denied: "Análisis no está incluido en tu acceso",
  deniedHelp:
    "Tus grabaciones siguen guardadas en este PC: no se pierde nada. La grabación sigue funcionando según el interruptor de Ajustes.",
  account: "Ver mi cuenta",
  signIn: "Inicia sesión para usar Análisis",
  signInHelp:
    "Análisis necesita tu cuenta de Vantare verificada. Tus grabaciones siguen guardadas en este PC.",
  recordingTitle: "Esta sesión se está grabando ahora",
  recordingHelp:
    "Podrás abrirla en cuanto salgas de la sesión o cierres el juego. Mientras tanto, puedes ver las grabaciones anteriores.",
  closingTitle: "Se está terminando de guardar",
  closingHelp: "Se abrirá sola en unos segundos.",
  lockedTitle: "Otro programa tiene abierta esta grabación",
  lockedHelp:
    "Cierra el programa que la está usando (por ejemplo, una copia de seguridad) y vuelve a intentarlo.",
  unreadableTitle: "No se puede leer esta grabación",
  unreadableHelp:
    "El archivo parece dañado, quizá porque el PC se apagó mientras se grababa. No lo borramos: sigue en tu PC por si hace falta revisarlo.",
  incompatibleTitle: "Esta grabación es de otra versión de Vantare",
  incompatibleHelp:
    "Actualiza Vantare para abrirla. No se ha tocado el archivo.",
  updates: "Buscar actualizaciones",
  missingTitle: "Esta grabación ya no está",
  missingHelp: "Se ha borrado o movido (quizá por el borrado automático).",
  timeoutTitle: "El lector no responde",
  timeoutHelp: "Prueba otra vez cuando no estés en pista.",
  catalogTitle: "No se puede leer la carpeta de grabaciones",
  catalogHelp: "Vuelve a intentarlo.",
  changedTitle: "La grabación ha cambiado",
  changedHelp: "Vuelve a la lista y ábrela de nuevo",
  largeTitle: "Esta grabación es demasiado grande para abrirla",
  largeHelp: "Prueba con otra grabación",
  technical: "Detalle técnico de la grabación",
  watermark: "Marca de agua",
  attempted: "Intentadas",
  total: "Total",
  finished: "Cierre confirmado",
  yes: "Sí",
  no: "No",
  samples: "Muestras",
  lap: "Vuelta",
  time: "Tiempo",
  delta: "Δ mejor",
  speed: "Velocidad km/h",
  throttle: "Acelerador %",
  brake: "Freno %",
  dataColumn: "Datos",
  incomplete: "Incompleta",
  gap: "Con huecos",
  unsealed: "Sin cerrar",
  reliable: "Fiables",
  estimated: "Estimadas",
  stale: "Obsoletas",
  unavailable: "No disponibles",
  range: "mín. / media / máx.",
  mean: "Media",
  maxSpeed: "Velocidad máx.",
  kmh: "km/h",
  approximate: "Tiempos aproximados, no oficiales.",
  sector: (n: number) => `S${n}`,
  sectorName: (n: number) => `Sector ${n}`,
  noData: "sin dato",
  bestSector: (n: number, perSession: boolean) =>
    `Mejor S${n} de la ${perSession ? "sesión" : "grabación"}`,
  bestSectorHidden: (n: number) => `, mejor S${n}`,
  sectorLegend: (perSession: boolean) =>
    `El recuadro marca el mejor tiempo de cada sector en ${perSession ? "su sesión" : "esta grabación"}.`,
  sectorSample: "00.000",
  sectorsCaption: "El mejor tiempo de cada sector va marcado",
  noSectorsGiven: "sin sectores: el juego no los dio",
  approximateNoSectors:
    "Las vueltas con tiempo aproximado (≈) no tienen sectores.",
  recordingWithoutSectors: "Esta grabación no tiene tiempos por sector.",
  fastest: "mejor",
  speedMax: "Vel. máx.",
  speedMean: "Vel. media",
  throttleColumn: "Acelerador",
  brakeColumn: "Freno",
  circuit: "Circuito",
  carLabel: "Coche",
  thisRecording: "Esta grabación",
  chartTitle: "Diferencia con tu mejor vuelta",
  chartMissing: "sin barra = vuelta sin tiempo",
  estimatedData: "≈ parte estimada",
  lapNumber: (lap: number) => `vuelta ${lap}`,
  meanHelp: (count: number) => `de ${count} vueltas completas`,
  lapCounts: (complete: number, gaps: number, without: number) =>
    `${complete} completas, ${gaps} con huecos, ${without} sin tiempo`,
  chartHelp: (lap: number) =>
    `segundos más lenta que la vuelta ${lap}; sin barra = vuelta sin tiempo`,
  recordingGroup: "Grabación de vueltas",
  record: "Grabar mis vueltas",
  recordHelp:
    "Vantare guarda la velocidad, el acelerador, el freno, la distancia y el tiempo de cada vuelta para que puedas analizarlas en Análisis. Todo se guarda solo en tu PC: no se envía a ningún sitio.",
  when: "Cuándo cambia",
  restart:
    "Encender o apagar la grabación se aplica la próxima vez que arranque Vantare, para no interrumpir una sesión en pista.",
  restartBadge: "Al reiniciar",
  undo: "Deshacer",
  pendingOn: "Se encenderá la próxima vez que arranque Vantare",
  pendingOff: "Se apagará la próxima vez que arranque Vantare",
};
export function sessionType(session: AnalysisSessionSummary | undefined) {
  if (!session || session.kind === "unknown") return undefined;
  return session.kind === "other"
    ? session.kindText || analysisText.other
    : analysisText[session.kind];
}
export function lapTime(ms: number | null | undefined, official = false) {
  if (ms == null) return analysisText.dash;
  if (official) {
    const rounded = Math.round(ms);
    const minutes = Math.floor(rounded / 60000);
    const seconds = Math.floor(rounded / 1000) % 60;
    return `${minutes}:${String(seconds).padStart(2, "0")}.${String(rounded % 1000).padStart(3, "0")}`;
  }
  const tenths = Math.round(ms / 100);
  return `≈${Math.floor(tenths / 600)}:${(Math.floor(tenths / 10) % 60).toString().padStart(2, "0")}.${tenths % 10}`;
}
/** Tiempo de sector: `41.096`, y con minutos desde 60 s (`1:02.091`). */
export function sectorTime(ms: number) {
  const rounded = Math.round(ms);
  const minutes = Math.floor(rounded / 60000);
  const seconds = Math.floor(rounded / 1000) % 60;
  const millis = String(rounded % 1000).padStart(3, "0");
  return minutes > 0
    ? `${minutes}:${String(seconds).padStart(2, "0")}.${millis}`
    : `${seconds}.${millis}`;
}
/** Diferencia de sector con signo y tres decimales: `+0.184 s`. */
export const sectorDelta = (ms: number) =>
  `${ms < 0 ? "−" : ms > 0 ? "+" : ""}${comma(Math.abs(ms) / 1000, 3)} s`;
export const comma = (n: number, places: number) =>
  n.toFixed(places).replace(".", ",");
export const decimal = (n: number) =>
  n.toLocaleString("es-ES", { maximumFractionDigits: 1 });
export const size = (bytes: number) => `${decimal(bytes / 1_000_000)} MB`;
export const deltaTime = (ms: number) =>
  `≈${ms >= 0 ? "+" : ""}${comma(ms / 1000, 1)}`;
export const percentage = (value: number) => `${decimal(value * 100)} %`;
export const date = (ms: number, timeZone = recordingZone()) =>
  new Date(ms).toLocaleString("es-ES", {
    timeZone,
    dateStyle: "medium",
    timeStyle: "short",
  });
export function recordingDate(
  ms: number,
  nowMs: number,
  timeZone = recordingZone(),
) {
  const value = new Date(ms);
  const group = recordingGroup(ms, nowMs, timeZone);
  const year = new Intl.DateTimeFormat("es-ES", { timeZone, year: "numeric" });
  const otherYear = year.format(ms) !== year.format(nowMs);
  const time = value.toLocaleTimeString("es-ES", {
    timeZone,
    hour: "2-digit",
    minute: "2-digit",
    hourCycle: "h23",
  });
  if (!otherYear && (group === "today" || group === "yesterday")) return time;
  const prefix = value
    .toLocaleDateString("es-ES", {
      timeZone,
      weekday: group === "week" && !otherYear ? "short" : undefined,
      day: "numeric",
      month: group === "week" && !otherYear ? undefined : "short",
      year: otherYear ? "numeric" : undefined,
    })
    .replaceAll(".", "");
  return `${prefix}, ${time}`;
}
export function recordingDateLabel(
  ms: number,
  nowMs: number,
  timeZone = recordingZone(),
) {
  const group = recordingGroup(ms, nowMs, timeZone);
  return group === "today" || group === "yesterday"
    ? `${analysisText[group]}, ${recordingDate(ms, nowMs, timeZone)}`
    : recordingDate(ms, nowMs, timeZone);
}
