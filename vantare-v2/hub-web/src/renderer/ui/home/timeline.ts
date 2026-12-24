import type { NextRace } from "../../app/race-model";

const minute = 60_000;
/** Ancho mínimo (en %) que pide un rótulo para no tocar al de al lado. */
const labelWidth = 9.2;
/** Lo que queda lejos se corta y se dibuja con puntos: el resto va a escala. */
const window = 75 * minute;
const cut = 14;
export type MomentKey =
  | "now"
  | "alert"
  | "open"
  | "enter"
  | "qualifying"
  | "race"
  | "end";
export interface Moment {
  key: MomentKey;
  at: number;
  /** Posición en %, proporcional al tiempo real dentro del tramo a escala. */
  x: number;
  /** Rótulo debajo o encima de la línea; `none`: solo el punto. */
  label: "below" | "above" | "none";
}
export interface Timeline {
  moments: Moment[];
  /** Tramos fuera de escala, en %. */
  cutStart: number;
  cutEnd: number;
}
const priority: Record<MomentKey, number> = {
  now: 6,
  enter: 5,
  race: 4,
  end: 3,
  open: 2,
  alert: 1,
  qualifying: 0,
};
export function timeline(
  race: NextRace,
  now: number,
  practice: number,
  openAt?: number,
): Timeline {
  const points: { key: MomentKey; at: number }[] = [{ key: "now", at: now }];
  const add = (key: MomentKey, at: number | undefined) => {
    if (at !== undefined && at > now) points.push({ key, at });
  };
  add("alert", race.alertTime);
  add("open", openAt);
  add("enter", race.at);
  add("qualifying", race.at + practice * minute);
  add("race", race.raceAt);
  add("end", race.endAt);
  points.sort((a, b) => a.at - b.at);
  const first = points[1]?.at ?? race.at;
  const farStart = race.at - now > window;
  const farEnd = race.endAt - race.raceAt > window;
  const from = farStart ? first : now;
  const to = farEnd ? race.raceAt : race.endAt;
  const left = farStart ? cut : 0;
  const right = farEnd ? 100 - cut : 100;
  const moments: Moment[] = points.map(({ key, at }) => ({
    key,
    at,
    x:
      farStart && key === "now"
        ? 0
        : farEnd && key === "end"
          ? 100
          : left + ((at - from) / Math.max(1, to - from)) * (right - left),
    label: "none",
  }));
  // Primero los que más importan; si no caben abajo, arriba; si no, solo el punto.
  for (const moment of [...moments].sort(
    (a, b) => priority[b.key] - priority[a.key],
  ))
    for (const side of ["below", "above"] as const)
      if (
        !moments.some(
          (other) =>
            other !== moment &&
            other.label === side &&
            Math.abs(other.x - moment.x) < labelWidth,
        )
      ) {
        moment.label = side;
        break;
      }
  return { moments, cutStart: left, cutEnd: 100 - right };
}
