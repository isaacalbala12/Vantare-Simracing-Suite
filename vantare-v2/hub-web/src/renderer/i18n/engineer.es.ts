import type {
  EngineerFamily,
  EngineerLocale,
  EngineerPreviewResult,
  EngineerRaceKind,
  EngineerSound,
} from "../../contract/generated/contract";

const plural = (n: number, one: string, many: string) =>
  `${n} ${n === 1 ? one : many}`;

export const engineer = {
  title: "Ingeniero",
  voiceTab: "Voz y avisos",
  saidTab: "Qué te dijo",
  loading: "Cargando el Ingeniero",
  failed: "No se ha podido leer el Ingeniero",
  retry: "Reintentar",

  on: "Encendido",
  muted: "Callado",
  writtenOnly: "Solo escrito",
  starting: "Arrancando",
  notRunning: "No arranca",
  noAccess: "Tu cuenta no tiene acceso al Ingeniero",
  unknownAccess: "No se ha podido comprobar tu acceso al Ingeniero",
  onHelp:
    "Habla en cuanto sales a pista. Lo que no corre prisa no empieza mientras frenas. En plena pelea dice solo lo importante, y va cambiando de frase.",
  offVoice: "Te avisa con frases cortas mientras conduces",
  offWritten: "Apunta los avisos de cada sesión para que los repases al acabar",
  notRunningHelp: "El Ingeniero no responde. Tus overlays siguen igual.",
  mutedHelp: (key: string) => `Pulsa ${key} para que vuelva a hablar.`,
  mutedWaiting: "Volverá a hablar en tu próxima sesión.",
  volumeZero:
    "Con el volumen a cero, los avisos quedan en «Qué te dijo» como «Solo escrito».",
  missingVoice: (voice: string) =>
    `La voz en ${voice.toLowerCase()} no está en este PC: los avisos quedan en «Qué te dijo».`,
  textOnly: (voice: string) =>
    `En ${voice.toLowerCase()} no hay voz: los avisos quedan escritos en «Qué te dijo».`,
  soundsSo: "Así sonará en pista.",
  unreadable:
    "No se pudieron leer tus ajustes: ves los de fábrica. Si cambias algo, se guarda una copia del archivo antes.",
  notSaved: "No se ha podido guardar. Se ha dejado como estaba.",
  notRestarted: "No se ha podido volver a arrancar.",
  changedOutside: "Los ajustes habían cambiado: aquí tienes los de ahora.",

  turnOn: "Encender el Ingeniero",
  turnOff: "Apagar",
  restart: "Volver a arrancarlo",
  account: "Ver mi cuenta",
  test: "Probar la voz",
  testing: "Probando",
  testingVoice: "Probando la voz",
  raiseVolume: "Subir el volumen",
  support: "Soporte en Discord",
  useSpanish: "Usar la voz en español",

  sound: "Cómo suena",
  voice: "Idioma",
  voiceOnly: "Voz solo en español",
  writtenIn: "Idioma de los avisos",
  volume: "Volumen",
  radioNoise: "Ruido de radio",
  muteKey: "Callarlo",
  muteKeyName: "Tecla para callarlo",
  muteKeyHelp: "Con una tecla, en pista",
  noKey: "Poner una",
  keyTaken: "Con el juego abierto, esta tecla deja de llegarle.",
  keyListening:
    "Con el juego abierto, esta tecla deja de llegarle. Supr la quita; Esc la deja.",
  keyNeeds: "Vale F1 a F11, o Ctrl o Alt con una letra o un número.",
  keyF12: "F12 es de Windows. Pulsa otra.",
  keyProfile: (keys: string, name: string) =>
    `${keys} ya lanza tu perfil «${name}». Pulsa otra.`,
  keyWindows: (keys: string) =>
    `Windows u otro programa ya usa ${keys}. Pulsa otra.`,
  keyInvalid: (keys: string) => `${keys} no vale para esto. Pulsa otra.`,
  keyInUse: "Otro programa está usando esta tecla.",
  keyFailed: "Windows no ha dejado usar esta tecla.",

  voices: {
    es: "Español",
    en: "Inglés",
    it: "Italiano",
    "pt-BR": "Portugués",
  } satisfies Record<EngineerLocale, string>,

  about: "De qué te habla",
  level: "Cuánto habla",
  levels: { low: "Poco", normal: "Normal" },
  levelHelp: {
    low: "Poco: solo coches al lado, banderas, limitador y últimos litros.",
    normal: "Normal: además, medio depósito y la entrada y salida de boxes.",
  },
  families: {
    spotter: [
      "Coches al lado",
      "A la izquierda, a la derecha o tres en paralelo",
    ],
    flags: ["Banderas", "Amarilla y azul"],
    fuel: ["Combustible", "Medio depósito, 2 litros y 1 litro"],
    pitstops: ["Boxes", "Entrada, salida y limitador"],
    laps: ["Vueltas", "Cada vuelta que completas"],
  } satisfies Record<EngineerFamily, [string, string]>,
  shortFamilies: {
    spotter: "Coches",
    flags: "Banderas",
    fuel: "Combustible",
    pitstops: "Boxes",
    laps: "Vueltas",
  } satisfies Record<EngineerFamily, string>,
  hear: "Oír",
  hearName: (family: string) => `Oír un aviso de ${family}`,

  results: {
    played: "",
    noAccess: "Tu cuenta no tiene acceso al Ingeniero.",
    disabled: "Enciéndelo para probar la voz.",
    volumeZero: "Sube el volumen para oírlo.",
    muted: "Está callado.",
    busy: "Está sonando otro aviso.",
    old: "No ha contestado a tiempo.",
    unknownIntent: "Esta versión del Ingeniero no tiene esa frase.",
    missing: "Esa voz no está en este PC.",
    failed: "No se ha podido reproducir.",
    notRunning: "No está en marcha.",
    noAnswer: "No ha contestado a tiempo.",
  } satisfies Record<EngineerPreviewResult, string>,

  last: "Tu última carrera",
  lastSession: "Tu última sesión",
  seeAll: (n: number) => (n === 1 ? "Ver el aviso" : `Ver los ${n} avisos`),
  how: "Cómo es",
  howVoice: "Una voz grabada, sin conexión",
  howWritten: "Escritas, sin voz",
  howPhrases: "Frases cortas",
  howVaried: "Frases cortas que van cambiando",
  howRows: [
    ["No toca nada del juego", "Ni el menú de boxes"],
    ["Al acabar, lo repasas", "Qué te dijo y cuándo"],
  ],
  historyFailed: "No se ha podido leer el historial",

  states: {
    voice: "Con voz",
    text: "Solo escrito",
    muted: "Callado",
  } satisfies Record<EngineerSound, string>,
  kinds: {
    practice: "Práctica",
    qualifying: "Clasificación",
    race: "Carrera",
    other: "Sesión",
    unknown: "Sesión",
  } satisfies Record<EngineerRaceKind, string>,
  emptyTitle: "Aún no te ha dicho nada",
  emptyHelp:
    "Corre con el Ingeniero encendido y aquí verás cada aviso: cuándo y cómo salió. Se queda en este PC.",
  choose: "Elegir voz y avisos",
  otherRace: "Otra sesión",
  alerts: (n: number) => plural(n, "aviso", "avisos"),
  voiced: (n: number) => `${n} con voz.`,
  gap: (from: string, to: string) =>
    `El Ingeniero se reinició entre el ${from} y el ${to}: de ese rato no hay nada.`,
  incomplete: "Puede faltar algún aviso.",
  change: "Cambiar de qué te habla",
  timeline: "Avisos por tipo, a lo largo de la sesión",
  inOrder: "Del primero al último",
  all: "Ver todos",
  lap: (n: number) => `Vuelta ${n}`,
};
