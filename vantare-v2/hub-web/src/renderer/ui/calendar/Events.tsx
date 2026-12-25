import type { ReactNode } from "react";
import type {
  CalendarAlerts,
  CalendarSchedule,
} from "../../../contract/generated/calendar";
import { Glyph } from "../../assets/icons/Glyph";
import { calendarText } from "../../i18n/calendar";
import { calendarEventsText } from "../../i18n/calendarEvents";
import { calendarHubText as text } from "../../i18n/calendarHub";
import { calendarSeriesText } from "../../i18n/calendarSeries";
import { circuit, raceText } from "../../i18n/race";
import { calendarEvents, eventDays } from "../../screens/calendar/events";
import { seriesRules } from "../../screens/calendar/series";
import { Button } from "../Button";
import { clock } from "../calendarDate";
import { Fill } from "../kit/Fill";
import { PageHead } from "../kit/Page";
import { Empty } from "../kit/State";
import { capital, classNames, dayName, raceLength } from "./format";
import { LaunchButton } from "./LaunchButton";
import { Phases } from "./Phases";

const session = (series: CalendarSchedule["series"][number], name: string) =>
  series.sessions.find((s) => s.name === name)?.durationMin;

export function Events({
  schedule,
  alerts,
  following,
  now,
  utc,
  limit,
  busy,
  canFollow,
  onFollow,
  onToggle,
  onSeries,
  onSheet,
  onStrategy,
  actions,
  notice,
}: {
  schedule: CalendarSchedule;
  alerts: CalendarAlerts;
  following: readonly string[];
  now: number;
  utc: boolean;
  limit: number;
  busy: boolean;
  canFollow: boolean;
  onFollow: (id: string, followed: boolean) => void;
  onToggle?: (id: string, at: number) => void;
  onSeries: (id: string) => void;
  onSheet: (id: string, at?: number) => void;
  onStrategy: () => void;
  actions: ReactNode;
  notice?: ReactNode;
}) {
  const events = calendarEvents(schedule, now, limit);
  const first = events.find((item) => item.next !== undefined);
  // Solo los días que aún tienen tandas: lo que ya pasó no se anuncia.
  const upcoming = (series: (typeof events)[number]["series"]) =>
    eventDays(schedule, series, now, utc, limit).filter((group) =>
      group.slots.some((at) => at >= now),
    );
  const names = first
    ? upcoming(first.series).map((group) => dayName(group.day, now, utc))
    : [];
  const days =
    names.length > 1
      ? `${names.slice(0, -1).join(", ")} y ${names.at(-1)}`
      : (names[0] ?? "");
  return (
    <>
      <PageHead
        title={
          first ? text.events.title(first.series.name, days) : text.events.none
        }
        detail={first ? text.events.detail : undefined}
        actions={actions}
      />
      {notice}
      {!events.length ? (
        <Empty icon="star" title={calendarEventsText.emptyHelp} />
      ) : (
        <div className="v-cal-events">
          {events.map(({ series, next }) => {
            const favorite = following.includes(series.id);
            const groups = upcoming(series);
            const { name, layout } = circuit(series.track);
            const rules: string[][] = [
              [text.events.classes, classNames(series).join(", ")],
              ...seriesRules(series).filter(([label]) =>
                [
                  calendarSeriesText.license,
                  calendarSeriesText.security,
                  calendarSeriesText.setup,
                  calendarSeriesText.assists,
                  calendarSeriesText.tyres,
                  calendarSeriesText.splits,
                ].includes(label),
              ),
              [
                text.events.practice,
                calendarText.minutes(session(series, "practice") ?? 3),
              ],
              [
                text.events.qualifying,
                calendarText.minutes(session(series, "qualifying") ?? 8),
              ],
            ];
            return (
              <article
                className="h-panel"
                key={series.id}
                aria-label={series.name}
              >
                <Fill color={raceText.color(series)} progress={0}>
                  <div className="v-cal-panel-title">
                    <h2>
                      <button
                        type="button"
                        data-calendar-series={series.id}
                        onClick={() => onSeries(series.id)}
                      >
                        {series.name}
                      </button>
                    </h2>
                    <small>
                      {name}
                      {layout ? ` ${layout}` : ""}
                    </small>
                    <small>
                      {text.events.race(raceLength(series))}
                      {next === undefined
                        ? `, ${text.events.finished.toLowerCase()}`
                        : `, ${raceText.within(next - now)}`}
                    </small>
                  </div>
                  <button
                    type="button"
                    className="v-cal-star"
                    aria-label={calendarText.toggleFavorite(series.name)}
                    aria-pressed={favorite}
                    disabled={!canFollow}
                    onClick={() => onFollow(series.id, !favorite)}
                  >
                    <Glyph name="star" size={18} />
                  </button>
                </Fill>
                <div className="h-panel-body">
                  {groups.map((group) => (
                    <div className="v-cal-block" key={group.day}>
                      <h3>{capital(dayName(group.day, now, utc))}</h3>
                      <div className="v-cal-chips">
                        {group.hidden > 0 && (
                          <span>{text.events.gone(group.hidden)}</span>
                        )}
                        {group.slots.map((at) => {
                          const on = alerts.slots.some(
                            (slot) =>
                              slot.seriesId === series.id &&
                              slot.at * 1000 === at,
                          );
                          return (
                            <button
                              type="button"
                              className="v-key"
                              key={at}
                              aria-pressed={on}
                              disabled={!onToggle}
                              aria-disabled={busy || !onToggle || undefined}
                              onClick={() => {
                                if (!busy) onToggle?.(series.id, at);
                              }}
                            >
                              {on && <Glyph name="bell" size={11} />}
                              {clock(at, utc)}
                            </button>
                          );
                        })}
                      </div>
                    </div>
                  ))}
                  {!groups.length && (
                    <p className="v-cal-note">{text.events.finished}</p>
                  )}
                  <div className="v-cal-block">
                    <dl className="v-cal-rules">
                      {rules.map(([label, value]) => (
                        <div key={label}>
                          <dt>{label}</dt>
                          <dd>{value}</dd>
                        </div>
                      ))}
                    </dl>
                    {series.notes.some((note) =>
                      note.includes("tracerudp"),
                    ) && (
                      <p className="v-cal-note v-cal-warn">{text.events.udp}</p>
                    )}
                  </div>
                  {next !== undefined && (
                    <>
                      <div className="v-cal-block v-cal-block--open">
                        <h3>{text.events.nextSlot(clock(next, utc))}</h3>
                      </div>
                      <Phases series={series} at={next} utc={utc} />
                    </>
                  )}
                </div>
                <footer className="v-cal-panel-foot">
                  <LaunchButton />
                  <Button onClick={() => onSheet(series.id, next)}>
                    {text.events.sheet}
                  </Button>
                  <Button onClick={onStrategy}>{text.events.strategy}</Button>
                </footer>
              </article>
            );
          })}
        </div>
      )}
    </>
  );
}
