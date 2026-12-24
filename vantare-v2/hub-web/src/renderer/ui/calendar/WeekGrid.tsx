import type {
  CalendarAlerts,
  CalendarSchedule,
} from "../../../contract/generated/calendar";
import { Glyph } from "../../assets/icons/Glyph";
import { calendarText } from "../../i18n/calendar";
import { calendarHubText as text } from "../../i18n/calendarHub";
import { circuit } from "../../i18n/race";
import type { CalendarRun } from "../../screens/calendar/CalendarRun";
import { alertAt, daily } from "../../screens/calendar/rows";
import { starts } from "../../screens/calendar/schedule";
import { civilDay, clock, datePart } from "../calendarDate";
import { hhmm } from "./format";

/** Una semana de LMU: series a la izquierda y sus siete días. */
export function WeekGrid({
  schedule,
  dates,
  alerts,
  following,
  now,
  utc,
  limit,
  runs,
  readOnly = false,
  canFollow = false,
  onFollow,
  onSeries,
  onOpen,
  onDay,
}: {
  schedule: CalendarSchedule;
  dates: readonly number[];
  alerts: CalendarAlerts;
  following: readonly string[];
  now: number;
  utc: boolean;
  limit: number;
  runs: readonly CalendarRun[];
  /** Semana pasada: se consulta, no se toca. */
  readOnly?: boolean;
  canFollow?: boolean;
  onFollow?: (id: string, followed: boolean) => void;
  onSeries?: (id: string) => void;
  onOpen?: (id: string, at: number) => void;
  onDay?: (at: number) => void;
}) {
  const today = civilDay(now, 0, utc);
  const series = [...schedule.series].sort(
    (a, b) =>
      Number(following.includes(b.id)) - Number(following.includes(a.id)) ||
      Number(daily(a)) - Number(daily(b)) ||
      a.name.localeCompare(b.name, "es"),
  );
  return (
    <div className="v-cal-week">
      <div className="v-cal-week-row v-cal-week-head">
        <span>{text.agenda.series}</span>
        {dates.map((day) => (
          <button
            type="button"
            key={day}
            data-today={day === today || undefined}
            disabled={!onDay}
            onClick={() => onDay?.(day)}
          >
            {day === today ? calendarText.today : datePart(day, "weekday", utc)}{" "}
            <b>{datePart(day, "day", utc)}</b>
          </button>
        ))}
      </div>
      {series.map((item) => {
        const band = alerts.bands.find((b) => b.seriesId === item.id);
        const favorite = following.includes(item.id);
        return (
          <div className="v-cal-week-row" key={item.id}>
            <div className="v-cal-week-name">
              <button
                type="button"
                className="v-cal-star"
                aria-label={calendarText.toggleFavorite(item.name)}
                aria-pressed={favorite}
                disabled={!canFollow || readOnly}
                onClick={() => onFollow?.(item.id, !favorite)}
              >
                <Glyph name="star" size={15} />
              </button>
              <button
                type="button"
                className="v-cal-name"
                data-calendar-series={item.id}
                disabled={!onSeries}
                onClick={() => onSeries?.(item.id)}
              >
                <b>{item.name}</b>
                <small>{circuit(item.track).name}</small>
              </button>
            </div>
            {daily(item) && !band ? (
              <span className="v-cal-week-every">
                {text.agenda.every(item.recurrence.intervalMinutes)}
              </span>
            ) : (
              dates.map((day) => {
                const until = civilDay(day, 1, utc);
                const ran = runs.filter(
                  (run) =>
                    run.seriesId === item.id &&
                    run.at >= day &&
                    run.at < until,
                );
                const slots = starts(schedule, item, day, until, limit);
                const open = readOnly
                  ? []
                  : slots.filter((at) => at >= now);
                const marked = open.filter((at) =>
                  alertAt(schedule, item, at, alerts, limit),
                );
                const first = marked[0] ?? open[0];
                return (
                  <div key={day} data-today={day === today || undefined}>
                    {ran.length > 0 && (
                      <small className="v-cal-ran">
                        <Glyph name="check" size={12} />
                        {ran
                          .map(
                            (run) =>
                              `${clock(run.at, utc)}, ${run.position}.º`,
                          )
                          .join(" ")}
                      </small>
                    )}
                    {daily(item) && band ? (
                      marked.length > 0 && (
                        <button
                          type="button"
                          className="v-cal-hour"
                          data-alert="true"
                          disabled={!onSeries}
                          onClick={() => onSeries?.(item.id)}
                        >
                          <Glyph name="bell" size={11} />
                          {text.agenda.band(hhmm(band.from), hhmm(band.to))}
                        </button>
                      )
                    ) : first !== undefined ? (
                      <>
                        <button
                          type="button"
                          className="v-cal-hour"
                          data-alert={marked.length > 0 || undefined}
                          disabled={!onOpen}
                          onClick={() => onOpen?.(item.id, first)}
                        >
                          {marked.length > 0 && (
                            <Glyph name="bell" size={11} />
                          )}
                          {clock(first, utc)}
                        </button>
                        {open.length > 1 && (
                          <small>{text.agenda.more(open.length - 1)}</small>
                        )}
                      </>
                    ) : (
                      readOnly &&
                      slots.length > 0 &&
                      !ran.length && (
                        <small>
                          {calendarText.count(slots.length)}
                        </small>
                      )
                    )}
                  </div>
                );
              })
            )}
          </div>
        );
      })}
    </div>
  );
}
