import { calendarHubText as text } from "../../i18n/calendarHub";
import { calendarMonthText } from "../../i18n/calendarMonth";
import type { monthWeeks } from "../../screens/calendar/month";
import { daily } from "../../screens/calendar/rows";
import { starts } from "../../screens/calendar/schedule";
import { civilDay, datePart } from "../calendarDate";

/** Semanas de LMU del mes: lo que corriste, tus avisos y los eventos. */
export function MonthGrid({
  model,
  now,
  utc,
  limit,
  runs,
  onDay,
  onOpen,
}: {
  model: ReturnType<typeof monthWeeks>;
  now: number;
  utc: boolean;
  limit: number;
  runs: readonly { at: number }[];
  onDay: (at: number) => void;
  onOpen: (id: string, at: number) => void;
}) {
  const today = civilDay(now, 0, utc);
  const month = datePart(model.first, "month", true);
  return (
    <div className="v-cal-month">
      <div className="v-cal-month-row v-cal-month-head">
        <span />
        {calendarMonthText.weekdays.map((day) => (
          <span key={day}>{day.toLowerCase()}</span>
        ))}
      </div>
      {model.weeks.map((week) => (
        <div className="v-cal-month-row" key={week.start}>
          <div className="v-cal-month-week">
            <b>{`${datePart(week.start, "day", true)} ${datePart(week.start, "month", true)}`}</b>
            <small>
              {text.agenda.state[week.state as keyof typeof text.agenda.state]}
            </small>
          </div>
          {week.days.map((day, index) => {
            const until = civilDay(day, 1, utc);
            const ran = runs.filter(
              (run) => run.at >= day && run.at < until,
            ).length;
            const alerts = week.facts?.[index]?.alerts ?? 0;
            const events = (week.schedule?.series ?? [])
              .filter((series) => !daily(series))
              .flatMap((series) => {
                const slots = week.schedule
                  ? starts(week.schedule, series, day, until, limit)
                  : [];
                return slots.length ? [{ series, slots }] : [];
              });
            return (
              <div
                className="v-cal-month-day"
                key={day}
                data-today={day === today || undefined}
                data-outside={
                  datePart(day, "month", utc) !== month || undefined
                }
              >
                <button type="button" onClick={() => onDay(day)}>
                  <b>{datePart(day, "day", utc)}</b>{" "}
                  {ran > 0 && <small>{text.agenda.ran(ran)}</small>}{" "}
                  {alerts > 0 && <small>{text.agenda.alerts(alerts)}</small>}
                </button>
                {events.map(({ series, slots }) => (
                  <button
                    type="button"
                    className="v-cal-month-event"
                    key={series.id}
                    title={text.agenda.slots(series.name, slots.length)}
                    onClick={() => onOpen(series.id, slots[0])}
                  >
                    {series.name}
                  </button>
                ))}
              </div>
            );
          })}
        </div>
      ))}
    </div>
  );
}
