import base from "../../../fixtures/engineer-base.json";
import type {
  EngineerAlert,
  EngineerFamily,
  EngineerRace,
  EngineerSound,
  EngineerView,
  HostToUi,
  UiToHost,
} from "../../contract/generated/contract";
import type { MockContext, MockHandler } from "../context";

/** La carrera de ejemplo de la pantalla «Qué te dijo». */
const script: [number, number, EngineerFamily, string][] = [
  [18, 1, "spotter", "Coche a la izquierda"],
  [44, 1, "spotter", "Libre"],
  [131, 2, "flags", "Bandera amarilla"],
  [190, 2, "flags", "Bandera verde"],
  [402, 4, "spotter", "Coche a la derecha"],
  [610, 6, "fuel", "Quedan dos litros"],
  [655, 6, "pitstops", "Activa el limitador de velocidad"],
  [700, 7, "pitstops", "Desactiva el limitador de velocidad"],
  [905, 9, "spotter", "Coche a la izquierda"],
  [1220, 12, "flags", "Bandera azul"],
  [1502, 15, "spotter", "Tres en paralelo"],
  [1789, 17, "fuel", "Queda un litro"],
];

function alerts(sound: (at: number) => EngineerSound): EngineerAlert[] {
  return script.map(([clockS, lap, family, text]) => ({
    clockS,
    lap,
    family,
    text,
    sound: sound(clockS),
  }));
}

function race(
  id: string,
  track: string,
  daysAgo: number,
  list: EngineerAlert[],
  incomplete = false,
): { race: EngineerRace; alerts: EngineerAlert[] } {
  return {
    race: {
      id,
      track,
      kind: "race",
      startedMs: Date.UTC(2026, 11, 26, 19, 40) - daysAgo * 86_400_000,
      alerts: list.length,
      voiced: list.filter((alert) => alert.sound === "voice").length,
      incomplete,
    },
    alerts: list,
  };
}

export function create(context: MockContext): MockHandler {
  const { sceneName } = context;
  const scene = sceneName.replace(/^ingeniero-/, "");
  let view = structuredClone(base) as EngineerView;
  view.revision = "1";
  // Con el Hub abierto no hay juego en marcha: la tecla espera.
  view.keyState = "waiting";
  if (scene.startsWith("apagado")) view.settings.enabled = false;
  if (scene === "callado") view.muted = true;
  if (scene === "poco") view.settings.chatter = "low";
  if (scene === "mucho") view.settings.chatter = "high";
  // Un archivo de antes, con «Vuelta completada» encendida.
  if (scene === "vueltas") view.settings.laps = true;
  if (scene.endsWith("cero")) view.settings.volume = 0;
  if (scene === "sinvoz") {
    view.settings.locale = "it";
    view.missingVoices = ["it"];
  }
  // Lo de hoy en un PC recién instalado: ningún idioma tiene voz.
  if (scene === "soloescrito" || scene === "apagado")
    view.missingVoices = ["es", "en", "it", "pt-BR"];
  if (
    [
      "parado",
      "apagado",
      "apagadovoz",
      "apagadocero",
      "apagadolento",
      "apagadosordo",
      "arrancando",
    ].includes(scene)
  ) {
    view = {
      ...view,
      running: false,
      muted: false,
      starting: scene === "arrancando",
      keyState: "none",
    };
  }
  if (scene === "teclaocupada") view.keyState = "inUse";
  // El proceso de antes: sigue dando señales un rato y ya no atiende.
  let leaving = false;
  const emit = () =>
    context.emit?.({
      kind: "event",
      event: { topic: "engineer", value: structuredClone(view) },
    });
  /** Como el núcleo de verdad: apagar no baja `running` al momento. */
  function shutdown() {
    leaving = true;
    setTimeout(() => {
      leaving = false;
      view = { ...view, running: false };
      emit();
      setTimeout(() => {
        if (!view.settings.enabled) return;
        view = { ...view, running: true };
        emit();
      }, 300);
    }, 1200);
  }
  if (scene === "roto") view.unreadable = true;

  const lost = scene === "perdido";
  const list = alerts((at) =>
    lost && at > 600 && at < 1220 ? "text" : at === 1220 ? "muted" : "voice",
  );
  // Una sesión de cuando aún se avisaba de cada vuelta.
  if (scene === "vueltasantiguas")
    list.push({
      clockS: 1800,
      lap: 17,
      family: "laps",
      text: "Vuelta completada",
      sound: "voice",
    });
  const races =
    scene === "primera"
      ? []
      : [
          race("1", "Spa-Francorchamps", 0, list, lost),
          race("2", "Monza", 1, alerts(() => "voice").slice(0, 5)),
        ];
  let revision = 1;

  return (value: UiToHost): HostToUi | null | undefined => {
    if (value.kind === "subscribe" && value.topic === "engineer")
      return {
        kind: "event",
        event: { topic: "engineer", value: structuredClone(view) },
      };
    if (value.kind !== "request") return undefined;
    const { id, request } = value;
    switch (request.method) {
      case "engineer.get":
        if (scene === "error")
          return { kind: "failure", id, error: { kind: "io" } };
        return {
          kind: "response",
          id,
          result: { method: "engineer.get", value: view },
        };
      case "engineer.save": {
        if (scene === "nosave")
          return { kind: "failure", id, error: { kind: "io" } };
        const settings = { ...request.settings };
        // En la maqueta de datos, F9 ya es de un perfil del Lanzador.
        const taken = settings.muteKey === "f9";
        if (taken) settings.muteKey = view.settings.muteKey;
        const slow = scene === "apagadolento";
        if (slow && view.settings.enabled && !settings.enabled) shutdown();
        view = {
          ...view,
          settings,
          running: leaving || (settings.enabled && scene !== "parado"),
          starting: false,
          revision: String(++revision),
        };
        return {
          kind: "response",
          id,
          result: {
            method: "engineer.save",
            value: view,
            rejected: taken ? { reason: "profile", name: "Carrera" } : null,
          },
        };
      }
      case "engineer.restart":
        view = { ...view, starting: true };
        return {
          kind: "response",
          id,
          result: { method: "engineer.restart", value: view },
        };
      case "engineer.preview":
        return {
          kind: "response",
          id,
          result: {
            method: "engineer.preview",
            // «sordo» está en marcha y nunca llega a enterarse.
            result: !view.running
              ? "notRunning"
              : leaving || scene === "apagadosordo"
                ? "disabled"
                : view.muted && view.keyState !== "waiting"
                  ? "muted"
                  : view.settings.volume === 0
                    ? "volumeZero"
                    : "played",
          },
        };
      case "engineer.history.list":
        return {
          kind: "response",
          id,
          result: {
            method: "engineer.history.list",
            races: races.map((item) => item.race),
          },
        };
      case "engineer.history.get": {
        const found = races.find((item) => item.race.id === request.id);
        if (!found) return { kind: "failure", id, error: { kind: "rejected" } };
        return {
          kind: "response",
          id,
          result: {
            method: "engineer.history.get",
            value: {
              ...found,
              gaps:
                lost && request.id === "1" ? [{ fromS: 610, toS: 905 }] : [],
            },
          },
        };
      }
      default:
        return undefined;
    }
  };
}
