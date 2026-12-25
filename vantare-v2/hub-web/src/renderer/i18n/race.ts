import type { CalendarSeries } from "../../contract/generated/calendar";
import type { ResidentAction } from "../../contract/generated/contract";
import type { LaunchStep } from "../app/race-model";
import type { FillColor } from "../ui/kit/Fill";

const minute = 60_000;
export function duration(minutes: number) {
  const hours = Math.floor(minutes / 60);
  const rest = minutes % 60;
  return hours ? `${hours} h${rest ? ` ${rest} min` : ""}` : `${rest} min`;
}
function remaining(ms: number) {
  const minutes = Math.max(0, Math.ceil(ms / minute));
  if (minutes < 24 * 60) return duration(minutes);
  const days = Math.floor(minutes / 1440);
  const hours = Math.floor((minutes % 1440) / 60);
  return `${days} ${days === 1 ? "día" : "días"}${hours ? ` y ${hours} h` : ""}`;
}
/** Cuenta atrás: 24:59, 1:04:10 o «2 días y 3 h». */
export function countdown(ms: number) {
  let seconds = Math.max(0, Math.round(ms / 1000));
  if (seconds >= 86_400) return remaining(ms);
  const pad = (value: number) => String(value).padStart(2, "0");
  const hours = Math.floor(seconds / 3600);
  seconds %= 3600;
  const minutes = Math.floor(seconds / 60);
  return `${hours ? `${hours}:${pad(minutes)}` : minutes}:${pad(seconds % 60)}`;
}
/** Un color por clase; si hay varias, manda la de GT3, que es la más corrida. */
function color(series: CalendarSeries): FillColor {
  const names = `${series.vehicleClass} ${series.classes.map((item) => item.name).join(" ")}`;
  return /GT3/iu.test(names)
    ? "orange"
    : /LMP2/iu.test(names)
      ? "blue"
      : /LMP3/iu.test(names)
        ? "violet"
        : /hypercar/iu.test(names)
          ? "pink"
          : "gray";
}
/** «Sebring (WEC)» → «Sebring»: el trazado va aparte. */
export function circuit(track: string) {
  const match = /^(.*?)\s*\((.+)\)\s*$/u.exec(track);
  return { name: match?.[1] ?? track, layout: match?.[2] };
}
/** El nivel que da el color a una serie; los especiales, el suyo. */
function level(series: CalendarSeries) {
  return series.eventKind === "special" ? "event" : series.tier;
}
export const raceText = {
  color,
  level,
  within: (ms: number) => `en ${remaining(ms)}`,
  remaining,
  favorite: "Tu perfil favorito",
  launch: "Lanzar",
  launchProfile: (name: string) => `Lanzar ${name}`,
  mini: { opening: "Abriendo", question: "Te espera", failed: "No se abrió" },
  steps: {
    "not-selected": "No se abre esta vez",
    pending: "En espera",
    waiting: "En espera",
    launching: "Abriendo",
    ready: "Listo",
    failed: "No se abrió",
    cancelled: "Cancelado",
    "not-run": "No se abrió",
  } satisfies Record<LaunchStep["state"], string>,
  answers: {
    trust: "Revisar",
    reuse: "Usarlo",
    restart: "Reiniciarlo",
    cancel: "Cancelar",
    stop: "Parar",
    continue: "Seguir sin él",
    leave: "Dejarlos abiertos",
    "close-started": "Cerrar los que abrí",
  } satisfies Record<ResidentAction, string>,
};
