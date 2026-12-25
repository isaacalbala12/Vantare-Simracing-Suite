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
export interface Start {
  series: CalendarSeries;
  at: number;
}
export interface NextRace extends Start {
  raceAt: number;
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
    endAt: raceAt + raceMinutes(series) * minute,
    alertTime: alertAt(schedule, series, at, alerts, limit)
      ? at - alerts.leadMin * minute
      : undefined,
  };
}
/** La elegida; si no, la primera de tus series con aviso; si no, la más cercana. */
export function findNext(
  schedule: CalendarSchedule,
  now: number,
  following: readonly string[],
  alerts: CalendarAlerts,
  limit: number,
  chosen?: { id: string; at: number },
): NextRace | undefined {
  if (chosen && chosen.at > now) {
    const series = schedule.series.find((item) => item.id === chosen.id);
    if (series)
      return describeRace(
        schedule,
        { series, at: chosen.at },
        alerts,
        limit,
        true,
      );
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

/**
 * Las tarjetas de «Después»: series distintas, cada una con su próxima salida.
 * Con una sola serie, sus siguientes salidas. No repite la de la foto grande.
 */
export function afterStarts(
  schedule: CalendarSchedule,
  now: number,
  following: readonly string[],
  limit: number,
  shown?: Start,
): Start[] {
  const all = comingStarts(schedule, now, following, limit, Infinity).filter(
    (item) =>
      !shown || item.at !== shown.at || item.series.id !== shown.series.id,
  );
  const first = all.filter(
    (item, index) =>
      all.findIndex((other) => other.series.id === item.series.id) === index,
  );
  return (first.length > 1 ? first : all).slice(0, 3);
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
