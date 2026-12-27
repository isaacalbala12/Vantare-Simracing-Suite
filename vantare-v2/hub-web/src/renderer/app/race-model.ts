import type {
  CalendarAlerts,
  CalendarSchedule,
  CalendarSeries,
} from "../../contract/generated/calendar";
import type {
  LauncherView,
  ResidentQuestion,
  ResidentStepState,
  ResidentView,
} from "../../contract/generated/contract";
import {
  alertAt,
  daily,
  leadMinutes,
  nextStart,
  raceMinutes,
} from "../screens/calendar/rows";
import { starts } from "../screens/calendar/schedule";

export const minute = 60_000;
/** Menos de esto ya no da tiempo a abrirlo todo y entrar. */
const reachable = 4 * minute;
/** Hasta dónde se busca una salida con aviso antes de proponer la más cercana. */
const alertWindow = 3 * 60 * minute;
/** LMU cierra la entrada cuando empieza su margen antes de la carrera. */
const entryMargin = 2 * minute;
const day = 24 * 60 * minute;
/**
 * Todo lo que queda por salir: las series de cada hora, hoy y mañana; los
 * eventos, a una semana vista.
 */
export function upcomingStarts(
  schedule: CalendarSchedule,
  now: number,
  tomorrowEnd: number,
  limit: number,
): Start[] {
  return schedule.series.flatMap((series) =>
    starts(
      schedule,
      series,
      now + minute,
      daily(series) ? tomorrowEnd : now + 7 * day,
      limit,
    ).map((at) => ({ series, at })),
  );
}
export interface Start {
  series: CalendarSeries;
  at: number;
}
export interface NextRace extends Start {
  raceAt: number;
  /** Hasta cuándo deja entrar LMU. */
  closesAt: number;
  endAt: number;
  /** Cuándo avisa el Hub, si esta salida tiene aviso. */
  alertTime?: number;
  /** La ha elegido la persona con «Corro esta». */
  chosen: boolean;
}
export function describeRace(
  schedule: CalendarSchedule,
  start: Start,
  alerts: CalendarAlerts,
  limit: number,
  chosen = false,
): NextRace {
  const { series, at } = start;
  const raceAt = at + leadMinutes(series) * minute;
  return {
    ...start,
    chosen,
    raceAt,
    closesAt: Math.max(at, raceAt - entryMargin),
    endAt: raceAt + raceMinutes(series) * minute,
    alertTime: alertAt(schedule, series, at, alerts, limit)
      ? at - alerts.leadMin * minute
      : undefined,
  };
}
/**
 * La elegida; si no, la primera de tus series con aviso; si no, la más cercana.
 * Ni la elegida ni la que ya se estaba enseñando se sueltan hasta que arrancan:
 * a la hora de entrar aún hay práctica y clasificación.
 */
export function findNext(
  schedule: CalendarSchedule,
  now: number,
  following: readonly string[],
  alerts: CalendarAlerts,
  limit: number,
  chosen?: { id: string; at: number },
  held?: { id: string; at: number },
): NextRace | undefined {
  const keep = (start: { id: string; at: number }, mine: boolean) => {
    const series = schedule.series.find((item) => item.id === start.id);
    if (!series) return undefined;
    const race = describeRace(
      schedule,
      { series, at: start.at },
      alerts,
      limit,
      mine,
    );
    return race.raceAt > now ? race : undefined;
  };
  const picked = chosen && keep(chosen, true);
  if (picked) return picked;
  // Solo cuando ya no la propondría: antes, un aviso nuevo puede adelantar otra.
  if (held && held.at < now + reachable && following.includes(held.id)) {
    const race = keep(held, false);
    if (race) return race;
  }
  const mine = schedule.series.filter((item) => following.includes(item.id));
  const sort = (list: Start[]) =>
    list.sort(
      (a, b) => a.at - b.at || a.series.name.localeCompare(b.series.name, "es"),
    );
  const alerted = sort(
    mine.flatMap((series) =>
      starts(schedule, series, now + reachable, now + alertWindow, limit)
        .filter((at) => alertAt(schedule, series, at, alerts, limit))
        .slice(0, 1)
        .map((at) => ({ series, at })),
    ),
  )[0];
  const nearest = sort(
    mine.flatMap((series) => {
      const at = nextStart(schedule, series, now + reachable, limit);
      return at === undefined ? [] : [{ series, at }];
    }),
  )[0];
  const start = alerted ?? nearest;
  return start && describeRace(schedule, start, alerts, limit);
}
/** Salidas que vienen: las de tus series o, si no sigues ninguna, las de todas. */
export function comingStarts(
  schedule: CalendarSchedule,
  now: number,
  following: readonly string[],
  limit: number,
  count: number,
): Start[] {
  const mine = schedule.series.filter((item) => following.includes(item.id));
  return (mine.length ? mine : schedule.series)
    .flatMap((series) =>
      starts(
        schedule,
        series,
        now + minute,
        now + (series.recurrence.kind === "interval" ? 6 : 48) * 60 * minute,
        limit,
      )
        .slice(0, mine.length ? count : 1)
        .map((at) => ({ series, at })),
    )
    .sort(
      (a, b) => a.at - b.at || a.series.name.localeCompare(b.series.name, "es"),
    )
    .slice(0, count);
}

export interface StartGroup {
  series: CalendarSeries;
  /** El día, para que la fila siga siendo la misma al pasar las horas. */
  day: number;
  times: number[];
}
/**
 * Las filas de Inicio: una por serie y día, con su próxima hora delante. Si no
 * caben todas, primero entran los eventos (que no se queden enterrados), luego
 * tus series, las demás y por último los días siguientes. Salen por hora.
 */
export function pickRows(
  list: readonly Start[],
  following: readonly string[],
  count: number,
  dayOf: (at: number) => number,
): StartGroup[] {
  const groups = new Map<string, StartGroup>();
  const seen = new Set<string>();
  const next = new Set<StartGroup>();
  const byTime = (a: StartGroup, b: StartGroup) =>
    a.times[0] - b.times[0] || a.series.name.localeCompare(b.series.name, "es");
  for (const { series, at } of [...list].sort((a, b) => a.at - b.at)) {
    const day = dayOf(at);
    const key = `${series.id}:${day}`;
    const group = groups.get(key);
    if (group) group.times.push(at);
    else {
      const first = { series, day, times: [at] };
      groups.set(key, first);
      if (!seen.has(series.id)) next.add(first);
      seen.add(series.id);
    }
  }
  // Los eventos ajenos no echan a tus series: como mucho un tercio.
  let others = Math.max(1, Math.floor(count / 3));
  const ranked = [...groups.values()].sort(byTime).map((group) => {
    const mine = following.includes(group.series.id);
    let rank = mine ? 4 : 5;
    if (next.has(group)) {
      rank = mine ? 2 : 3;
      if (!daily(group.series) && (mine || others-- > 0)) rank = mine ? 0 : 1;
    }
    return { group, rank };
  });
  return ranked
    .sort((a, b) => a.rank - b.rank)
    .slice(0, count)
    .map((item) => item.group)
    .sort(byTime);
}

export interface LaunchStep {
  key: string;
  name: string;
  state: ResidentStepState;
}
interface LaunchDetail {
  /** Vacío si el perfil ha cambiado o ya no existe. */
  profile: string;
  steps: LaunchStep[];
  ready: number;
  /** Programa del que se habla: el que se abre, pregunta o ha fallado. */
  current?: string;
}
export type LaunchState =
  | { kind: "idle" }
  | ({ kind: "opening" } & LaunchDetail)
  | ({ kind: "question"; question: ResidentQuestion } & LaunchDetail)
  | ({ kind: "failed"; run: string } & LaunchDetail);
/** Lo que pasa al lanzar, dicho por el residente; nunca se supone un paso. */
export function readLaunch(
  resident: ResidentView | undefined,
  launcher: LauncherView | undefined,
  sending: boolean,
  dismissed?: string,
): LaunchState {
  const results = resident?.execution?.results;
  const known = results?.kind === "known" ? results.value : undefined;
  const same = known && launcher && known.revision === launcher.revision;
  const profile = same
    ? launcher.profiles.find((item) => item.id === known.profile)
    : undefined;
  const steps: LaunchStep[] = (known?.steps ?? [])
    .filter((step) => step.state !== "not-selected")
    .flatMap((step) => {
      const app = profile?.apps[step.index];
      return app === undefined
        ? []
        : [
            {
              key: `${step.index}`,
              name: launcher?.apps.find((item) => item.id === app)?.name ?? app,
              state: step.state,
            },
          ];
    });
  const find = (...states: ResidentStepState[]) =>
    steps.find((step) => states.includes(step.state))?.name;
  const detail = {
    profile: profile?.name ?? "",
    steps,
    ready: steps.filter((step) => step.state === "ready").length,
  };
  if (resident?.online && !resident.protected && resident.decision)
    return {
      kind: "question",
      question: resident.decision,
      ...detail,
      current:
        resident.decision.kind === "failure"
          ? find("failed")
          : resident.decision.kind === "alreadyRunning"
            ? find("waiting", "launching", "pending")
            : undefined,
    };
  if (resident?.running || launcher?.running || sending)
    // Un resultado ya cerrado es de la vez anterior, no de esta.
    return known && !known.outcome
      ? { kind: "opening", ...detail, current: find("launching", "waiting") }
      : { kind: "opening", profile: "", steps: [], ready: 0 };
  if (
    known?.outcome?.kind === "failed" &&
    known.run !== dismissed &&
    detail.steps.length
  )
    return {
      kind: "failed",
      run: known.run,
      ...detail,
      current: find("failed"),
    };
  return { kind: "idle" };
}
