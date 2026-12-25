import type { CalendarSeries } from "../../../contract/generated/calendar";
import { calendarHubText as text } from "../../i18n/calendarHub";
import { detailPhases } from "../../screens/calendar/detail";
import { clock } from "../calendarDate";

/** Cómo es una salida: entras, clasificación, carrera y final. */
export function Phases({
  series,
  at,
  utc,
}: {
  series: CalendarSeries;
  at: number;
  utc: boolean;
}) {
  const phase = detailPhases(series, at);
  const time = (value: number | undefined) =>
    value === undefined ? "—" : clock(value, utc);
  const points = [
    { key: "enter", value: time(at), label: text.panel.enter },
    {
      key: "qualifying",
      value: text.panel.estimate(time(at + phase.minutes[0] * 60_000)),
      label: text.panel.qualifying,
    },
    { key: "race", value: time(phase.raceAt), label: text.panel.race },
    {
      key: "end",
      value: text.panel.estimate(time(phase.endAt)),
      label: text.panel.end,
    },
  ];
  return (
    <ol className="v-cal-phases">
      {points.map(({ key, value, label }) => (
        <li key={key} data-race={key === "race" || undefined}>
          <b>{value}</b>
          <i aria-hidden="true" />
          <span>{label}</span>
        </li>
      ))}
    </ol>
  );
}
