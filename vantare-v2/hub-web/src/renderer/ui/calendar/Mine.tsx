import type {
  CalendarAlerts,
  CalendarSchedule,
} from "../../../contract/generated/calendar";
import { useKept } from "../../app/kept";
import { Glyph } from "../../assets/icons/Glyph";
import { calendarAlertsText } from "../../i18n/calendarAlerts";
import { calendarBandText } from "../../i18n/calendarBands";
import { calendarHubText } from "../../i18n/calendarHub";
import { circuit } from "../../i18n/race";
import type { CalendarAlertChange } from "../../screens/calendar/AlertChange";
import type { CalendarRun } from "../../screens/calendar/CalendarRun";
import { days } from "../../screens/calendar/days";
import { alertAt } from "../../screens/calendar/rows";
import { Button, IconButton } from "../Button";
import { clock } from "../calendarDate";
import { Segmented } from "../Forms";
import { Empty } from "../kit/State";
import { capital, dayName, hhmm, raceLength } from "./format";
import { LaunchButton } from "./LaunchButton";

/** Lo que corriste, lo que tienes por delante y tus avisos. */
export function Mine({
  schedule,
  alerts,
  following,
  now,
  utc,
  limit,
  runs,
  canEdit,
  onSheet,
  onSettings,
  onChange,
}: {
  schedule: CalendarSchedule;
  alerts: CalendarAlerts;
  following: readonly string[];
  now: number;
  utc: boolean;
  limit: number;
  runs: readonly CalendarRun[];
  canEdit: boolean;
  onSheet: (id: string, at: number) => void;
  onSettings: () => void;
  onChange: (change: CalendarAlertChange) => void;
}) {
  const text = calendarHubText;
  const [filter, setFilter] = useKept("calendar.mine", "all");
  const name = (id: string) =>
    schedule.series.find((s) => s.id === id)?.name ??
    calendarAlertsText.missing(id);
  const ahead = days(schedule, now, utc, [...following], alerts, limit)
    .map((day) => ({
      ...day,
      entries: day.entries.filter(
        (entry) =>
          filter !== "alerted" ||
          entry.kind === "band" ||
          entry.starts.some((at) =>
            alertAt(schedule, entry.series, at, alerts, limit),
          ),
      ),
    }))
    .filter((day) => day.entries.length);
  const ran = runs
    .filter((run) => run.at >= Date.parse(schedule.validFrom))
    .sort((a, b) => b.at - a.at);
  const bands = alerts.bands.filter(
    (band, index, all) =>
      all.findIndex((b) => b.seriesId === band.seriesId) === index,
  );
  const slots = alerts.slots.filter(
    (slot, index, all) =>
      all.findIndex((s) => s.seriesId === slot.seriesId && s.at === slot.at) ===
      index,
  );
  const remove = (label: string, change: CalendarAlertChange) => (
    <IconButton
      label={text.mine.remove(label)}
      variant="ghost"
      size="sm"
      disabled={!canEdit}
      onClick={() => onChange(change)}
    >
      <Glyph name="x" size={15} />
    </IconButton>
  );
  return (
    <div className="v-cal-mine">
      <section className="h-panel">
        <div className="h-panel-title">
          <h2>{text.mine.ran}</h2>
        </div>
        <div className="h-panel-body">
          {!ran.length && (
            <Empty
              icon="flag"
              title={text.mine.noRuns}
              detail={text.mine.noRunsHelp}
            />
          )}
          {ran.map((run) => (
            <div className="v-cal-line-item" key={`${run.seriesId}:${run.at}`}>
              <span className="v-cal-line-time">
                {capital(dayName(run.at, now, utc))} {clock(run.at, utc)}
              </span>
              <span className="v-cal-line-text">
                <b>{name(run.seriesId)}</b>
                <small>{run.circuit}</small>
              </span>
              <b>
                {text.position(run.position)}
                {run.bestLap ? ` en ${run.bestLap}` : ""}
              </b>
            </div>
          ))}
          <div className="v-cal-subhead">
            <h3>{text.mine.ahead}</h3>
            <Segmented
              label={text.mine.filter}
              value={filter}
              onChange={setFilter}
              options={[
                { value: "all", label: text.mine.all },
                { value: "alerted", label: text.mine.alerted },
              ]}
            />
          </div>
          {!ahead.length && <p className="v-cal-note">{text.mine.nothing}</p>}
          {ahead.map((day, group) =>
            day.entries.map((entry, index) => {
              const at = entry.starts[0];
              return (
                <div
                  className="v-cal-line-item"
                  key={`${day.at}:${entry.series.id}`}
                >
                  <span className="v-cal-line-time">
                    {capital(dayName(at, now, utc))} {clock(at, utc)}
                  </span>
                  <span className="v-cal-line-text">
                    <b>{entry.series.name}</b>
                    <small>
                      {entry.kind === "band"
                        ? text.mine.bandEntry(
                            hhmm(entry.from),
                            hhmm(entry.to),
                            entry.starts.length,
                          )
                        : entry.kind === "open"
                          ? text.mine.open(
                              entry.series.recurrence.intervalMinutes,
                            )
                          : `${circuit(entry.series.track).name}, ${raceLength(entry.series)}, ${text.mine.event(entry.starts.length)}`}
                    </small>
                  </span>
                  {group === 0 && index === 0 && <LaunchButton size="sm" />}
                  <Button
                    size="sm"
                    variant="ghost"
                    onClick={() => onSheet(entry.series.id, at)}
                  >
                    {text.mine.sheet}
                  </Button>
                </div>
              );
            }),
          )}
        </div>
      </section>
      <section className="h-panel">
        <div className="h-panel-title">
          <h2>{text.mine.alerts}</h2>
          <span className="h-end">
            <Button size="sm" onClick={onSettings}>
              {text.mine.settings}
            </Button>
          </span>
        </div>
        <div className="h-panel-body">
          {!bands.length && !slots.length && (
            <p className="v-cal-note">{text.mine.noAlerts}</p>
          )}
          {bands.map((band) => (
            <div className="v-cal-line-item" key={band.seriesId}>
              <span className="v-cal-line-text">
                <b>{name(band.seriesId)}</b>
                <small>
                  {[
                    text.panel.band(hhmm(band.from), hhmm(band.to)),
                    calendarBandText.daysLong[band.days].toLowerCase(),
                    calendarBandText.modes[band.mode].toLowerCase(),
                  ].join(", ")}
                </small>
              </span>
              {remove(name(band.seriesId), {
                kind: "band",
                id: band.seriesId,
                enabled: false,
                patch: {},
              })}
            </div>
          ))}
          {slots.map((slot) => (
            <div
              className="v-cal-line-item"
              key={`${slot.seriesId}:${slot.at}`}
            >
              <span className="v-cal-line-text">
                <b>{name(slot.seriesId)}</b>
                <small>
                  {capital(dayName(slot.at * 1000, now, utc))}{" "}
                  {clock(slot.at * 1000, utc)}
                </small>
              </span>
              {remove(name(slot.seriesId), {
                kind: "slot",
                id: slot.seriesId,
                at: slot.at,
                enabled: false,
              })}
            </div>
          ))}
        </div>
      </section>
    </div>
  );
}
