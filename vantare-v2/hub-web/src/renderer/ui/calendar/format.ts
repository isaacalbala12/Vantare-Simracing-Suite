import type { CalendarSeries } from "../../../contract/generated/calendar";
import { calendarText } from "../../i18n/calendar";
import { calendarHubText as text } from "../../i18n/calendarHub";
import { raceMinutes } from "../../screens/calendar/rows";
import { civilDay, datePart } from "../calendarDate";

export function cityName() {
  const zone = Intl.DateTimeFormat().resolvedOptions().timeZone;
  return calendarText.cities[zone as keyof typeof calendarText.cities];
}
export function tierName(series: CalendarSeries) {
  return series.eventKind === "special"
    ? text.filters.special
    : (calendarText.tiers[series.tier as keyof typeof calendarText.tiers] ??
        series.tier);
}
export function classNames(series: CalendarSeries) {
  return (
    series.classes.length
      ? series.classes.map((item) => item.name)
      : [series.vehicleClass]
  ).map((name) =>
    (name.includes("McLaren") ? "LMGT3" : name).replace(" Class", ""),
  );
}
export const raceLength = (series: CalendarSeries) =>
  calendarText.minutes(raceMinutes(series));
export const hhmm = (minutes: number) =>
  `${String(Math.floor(minutes / 60)).padStart(2, "0")}:${String(minutes % 60).padStart(2, "0")}`;
/** «sáb 26»; hoy y mañana con su nombre. */
export function dayName(at: number, now: number, utc: boolean) {
  const day = civilDay(at, 0, utc);
  if (day === civilDay(now, 0, utc)) return calendarText.today;
  if (day === civilDay(now, 1, utc)) return calendarText.tomorrowRelative;
  return `${datePart(at, "weekday", utc)} ${datePart(at, "day", utc)}`;
}
export const capital = (value: string) =>
  value.charAt(0).toUpperCase() + value.slice(1);
