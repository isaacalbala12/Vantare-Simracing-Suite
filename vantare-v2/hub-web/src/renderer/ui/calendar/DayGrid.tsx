import type {
  CalendarAlerts,
  CalendarSchedule,
} from "../../../contract/generated/calendar";
import { Glyph } from "../../assets/icons/Glyph";
import { calendarText } from "../../i18n/calendar";
import { calendarHubText as text } from "../../i18n/calendarHub";
import { circuit } from "../../i18n/race";
import { alertAt, daily } from "../../screens/calendar/rows";
import { starts } from "../../screens/calendar/schedule";
import { civilDay, clock } from "../calendarDate";
import { hhmm } from "./format";

/** Todas las salidas de un día, sobre una línea de 24 horas. */
export function DayGrid({
  schedule,
  day,
  alerts,
  following,
  now,
  utc,
  limit,
  canFollow,
  onFollow,
  onOpen,
}: {
  schedule: CalendarSchedule;
  day: number;
  alerts: CalendarAlerts;
  following: readonly string[];
  now: number;
  utc: boolean;
  limit: number;
  canFollow: boolean;
  onFollow: (id: string, followed: boolean) => void;
  onOpen: (id: string, at?: number) => void;
}) {
  const until = civilDay(day, 1, utc);
  const percent = (at: number) => (100 * (at - day)) / (until - day);
  const series = [...schedule.series].sort(
    (a, b) =>
      Number(following.includes(b.id)) - Number(following.includes(a.id)) ||
      Number(daily(a)) - Number(daily(b)) ||
      a.name.localeCompare(b.name, "es"),
  );
  return (
    <div className="v-cal-table-inner">
      <div className="v-cal-row v-cal-row--day v-cal-row--head">
        <span />
        <span>{text.agenda.series}</span>
        <span>{text.agenda.departures}</span>
        <span className="v-cal-line">
          {Array.from({ length: 8 }, (_, i) => i * 3).map((hour) => (
            <time key={hour} style={{ left: `${(hour / 24) * 100 + 2}%` }}>
              {String(hour).padStart(2, "0")}
            </time>
          ))}
        </span>
      </div>
      <div className="v-cal-rows">
        {series.map((item) => {
          const slots = starts(schedule, item, day, until, limit);
          const favorite = following.includes(item.id);
          const band = alerts.bands.find((b) => b.seriesId === item.id);
          return (
            <div className="v-cal-row v-cal-row--day" key={item.id}>
              <button
                type="button"
                className="v-cal-star"
                aria-label={calendarText.toggleFavorite(item.name)}
                aria-pressed={favorite}
                disabled={!canFollow}
                onClick={() => onFollow(item.id, !favorite)}
              >
                <Glyph name="star" size={16} />
              </button>
              <button
                type="button"
                className="v-cal-name"
                data-calendar-series={item.id}
                onClick={() => onOpen(item.id)}
              >
                <b>{item.name}</b>
                <small>{circuit(item.track).name}</small>
              </button>
              <span className="v-cal-count">
                {slots.length || text.agenda.none}
              </span>
              <span className="v-cal-line">
                {now >= day && now < until && (
                  <i className="v-cal-now" style={{ left: `${percent(now)}%` }} />
                )}
                {daily(item) && slots.length ? (
                  <>
                    <i
                      className="v-cal-bar"
                      style={{
                        left: `${percent(slots[0])}%`,
                        width: `${percent(slots[slots.length - 1]) - percent(slots[0])}%`,
                      }}
                    />
                    {band &&
                      slots.some((at) =>
                        alertAt(schedule, item, at, alerts, limit),
                      ) && (
                        <i
                          className="v-cal-bar"
                          data-band="true"
                          title={text.agenda.band(
                            hhmm(band.from),
                            hhmm(band.to),
                          )}
                          style={{
                            left: `${(band.from / 1440) * 100}%`,
                            width: `${((band.to - band.from) / 1440) * 100}%`,
                          }}
                        />
                      )}
                  </>
                ) : (
                  slots.map((at) => {
                    const alerted = alertAt(
                      schedule,
                      item,
                      at,
                      alerts,
                      limit,
                    );
                    return (
                      <button
                        type="button"
                        key={at}
                        className="v-cal-hour"
                        data-alert={alerted || undefined}
                        style={{
                          left: `${Math.max(3, Math.min(97, percent(at)))}%`,
                        }}
                        aria-label={`${text.table.at(item.name, clock(at, utc))}${alerted ? `, ${text.table.alerted}` : ""}`}
                        onClick={() => onOpen(item.id, at)}
                      >
                        {clock(at, utc)}
                      </button>
                    );
                  })
                )}
              </span>
            </div>
          );
        })}
      </div>
    </div>
  );
}
