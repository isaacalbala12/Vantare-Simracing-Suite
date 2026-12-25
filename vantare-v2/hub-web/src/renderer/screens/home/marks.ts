import type { HomeMark } from "../../../contract/generated/home";
import { lapTime } from "../../i18n/analysis.es";
import { homeText as t } from "../../i18n/home";
import { civilDay } from "../../ui/calendarDate";
import { circuitFor } from "../strategy/circuits";

const day = 86_400_000;
const since = new Intl.RelativeTimeFormat("es", { numeric: "auto" });

/**
 * Tu mejor vuelta y la última vez en el circuito. La mejor es la de la clase que
 * vas a correr; sin ella, la mejor que tengas, con su clase al lado. Si el
 * trazado no casa con seguridad o no hay ninguna vuelta, nada.
 */
export function circuitFacts(
  marks: readonly HomeMark[],
  track: string | undefined,
  classes: readonly string[],
  now: number,
  utc: boolean,
) {
  const wanted = circuitFor(track);
  if (!wanted) return undefined;
  const here = marks.filter((mark) => circuitFor(mark.track) === wanted);
  const timed = here.flatMap((mark) =>
    mark.bestMs === null ? [] : [{ ...mark, bestMs: mark.bestMs }],
  );
  // Con varias clases en la serie, la que condujiste la última vez.
  const mine = timed
    .filter((mark) => classes.includes(mark.class))
    .sort((a, b) => b.lastAtMs - a.lastAtMs)[0];
  const best = mine ?? timed.sort((a, b) => a.bestMs - b.bestMs)[0];
  if (!best) return undefined;
  const last = Math.max(...here.map((mark) => mark.lastAtMs));
  const days = Math.round(
    (civilDay(now, 0, utc) - civilDay(last, 0, utc)) / day,
  );
  return [
    { label: t.marks.best(best.class), value: lapTime(best.bestMs, true) },
    // Un reloj atrasado no promete una carrera «dentro de» nada.
    { label: t.marks.last, value: since.format(Math.min(0, -days), "day") },
  ];
}
