import type {
  HomeView,
  ResidentAction,
} from "../../../contract/generated/contract";
import type { NextRace, RaceState } from "../../app/Race";
import { homeText as t } from "../../i18n/home";
import { circuit, duration, raceText } from "../../i18n/race";
import { clock, datePart } from "../../ui/calendarDate";

const hour = 3_600_000;
export type HomeMoment =
  | "loading"
  | "first"
  | "question"
  | "failed"
  | "opening"
  | "track"
  | "race"
  | "choose"
  | "ready";
/** Qué momento es. Lo que te necesita gana a lo que viene. */
export function homeMoment(race: RaceState, home?: HomeView): HomeMoment {
  if (race.core.live) return "track";
  if (race.launch.kind !== "idle") return race.launch.kind;
  if (race.reading || !home || race.calendar.loading) return "loading";
  if (race.next) return "race";
  if (
    race.launcher &&
    !race.launcher.profiles.length &&
    !race.launcher.protected
  )
    return "first";
  return race.coming.length ? "choose" : "ready";
}
export function whenText(at: number, now: number, utc: boolean) {
  const day = (value: number) => {
    const date = new Date(value);
    return utc
      ? Date.UTC(date.getUTCFullYear(), date.getUTCMonth(), date.getUTCDate())
      : Date.UTC(date.getFullYear(), date.getMonth(), date.getDate());
  };
  const days = (day(at) - day(now)) / 86_400_000;
  const time = clock(at, utc);
  return days <= 0
    ? t.when.today(time)
    : days === 1
      ? t.when.tomorrow(time)
      : t.when.day(
          `${datePart(at, "weekday", utc)} ${datePart(at, "day", utc)}`,
          time,
        );
}
export function headline(
  moment: HomeMoment,
  race: RaceState,
  home?: HomeView,
): { title: string; detail: string } {
  const { launch, next, now } = race;
  const current = "current" in launch ? (launch.current ?? "") : "";
  const left = next ? raceText.remaining(next.at - now) : undefined;
  const connected = home?.sim.connected;
  switch (moment) {
    case "loading":
      return { title: t.heads.waiting, detail: "" };
    case "first":
      return { title: t.heads.first, detail: t.leads.first };
    case "track":
      return { title: t.heads.track, detail: t.leads.track };
    case "question": {
      const kind =
        launch.kind === "question" ? launch.question.kind : "generic";
      const text = t.heads.question[kind];
      return {
        title: typeof text === "function" ? text(current) : text,
        detail: t.leads.question,
      };
    }
    case "failed":
      return {
        title: t.heads.failed(current),
        detail: t.leads.failed(left),
      };
    case "opening":
      return {
        title: t.heads.opening(launch.kind === "opening" ? launch.profile : ""),
        detail: t.leads.opening,
      };
    case "race": {
      if (!next) return { title: t.heads.waiting, detail: "" };
      const when = whenText(next.at, now, race.utc);
      return {
        title: connected
          ? t.heads.openRace(when)
          : t.heads.race(
              when,
              circuit(next.series.track).name,
              next.chosen || next.alertTime !== undefined,
            ),
        detail: connected
          ? t.leads.open
          : race.offline
            ? t.leads.offline
            : (race.block?.reason ??
              (next.at - now > hour ? t.leads.early : t.leads.ready)),
      };
    }
    case "choose":
      return {
        title: connected ? t.heads.open : t.heads.choose,
        detail: race.offline ? t.leads.offline : t.leads.choose,
      };
    case "ready":
      return {
        title: connected
          ? t.heads.open
          : race.block
            ? t.heads.waiting
            : t.heads.ready,
        detail: race.block
          ? race.block.reason
          : race.calendar.failed
            ? t.leads.calendarFailed
            : race.calendar.allowed
              ? race.offline
                ? t.leads.offlineEmpty
                : t.leads.noSchedule
              : t.leads.ready,
      };
  }
}
/** «Sebring · WEC · carrera de 20 min · reglaje fijo» */
export function raceDetail({ series }: NextRace) {
  const { name, layout } = circuit(series.track);
  const minutes = series.sessions.find(
    (item) => item.name === "race",
  )?.durationMin;
  return [
    layout ? `${name} ${layout}` : name,
    minutes ? t.hero.race(duration(minutes)) : undefined,
    t.hero.setup[series.setup],
  ]
    .filter(Boolean)
    .join(t.hero.separator);
}
export function raceEyebrow({ series }: NextRace) {
  return [
    t.hero.tiers[series.tier],
    series.classes.map((item) => item.name).join(t.hero.and),
  ]
    .filter(Boolean)
    .join(t.hero.separator);
}
/** La respuesta que sigue adelante va en el botón grande; las demás, debajo. */
export function sortAnswers(actions: { id: ResidentAction }[]) {
  const order: ResidentAction[] = [
    "reuse",
    "continue",
    "leave",
    "restart",
    "close-started",
    "stop",
    "cancel",
  ];
  return actions
    .map((item) => item.id)
    .filter((id) => id !== "trust")
    .sort((a, b) => order.indexOf(a) - order.indexOf(b));
}
