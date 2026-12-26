import type {
  HomeView,
  ResidentAction,
} from "../../../contract/generated/contract";
import type { RaceState } from "../../app/Race";

export type HomeMoment =
  | "loading"
  | "live"
  | "launch"
  | "race"
  | "first"
  | "choose"
  | "ready";
/** Qué momento es. Lo que te necesita gana a lo que viene. */
export function homeMoment(race: RaceState, home?: HomeView): HomeMoment {
  if (race.core.live) return "live";
  if (race.launch.kind !== "idle") return "launch";
  if (race.reading || !home || race.calendar.loading) return "loading";
  if (race.next) return "race";
  if (
    race.launcher &&
    !race.launcher.profiles.length &&
    !race.launcher.protected
  )
    return "first";
  return race.upcoming.length ? "choose" : "ready";
}
/** La respuesta que sigue adelante va en el botón grande; las demás, al lado. */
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
