import { Popover } from "@base-ui/react/popover";
import { type ReactNode, useId } from "react";
import {
  type CalendarAlerts,
  type CalendarBand,
  type CalendarSchedule,
  type CalendarSeries,
  calendarAlertLeads,
  calendarBandModes,
  calendarDayMinutes,
  calendarDays,
} from "../../../contract/generated/calendar";
import { useRace } from "../../app/Race";
import { useUi } from "../../app/UiState";
import { Glyph } from "../../assets/icons/Glyph";
import { calendarText } from "../../i18n/calendar";
import { calendarAlertsText } from "../../i18n/calendarAlerts";
import { calendarBandText } from "../../i18n/calendarBands";
import { calendarDetailText } from "../../i18n/calendarDetail";
import { calendarHubText as text } from "../../i18n/calendarHub";
import { calendarSeriesText } from "../../i18n/calendarSeries";
import { circuit, countdown, raceText } from "../../i18n/race";
import { defaultBand } from "../../screens/calendar/AlertChange";
import type { CalendarRun } from "../../screens/calendar/CalendarRun";
import { detailDepartures } from "../../screens/calendar/detail";
import { alertAt, daily, raceMinutes } from "../../screens/calendar/rows";
import { seriesHistory, seriesRules } from "../../screens/calendar/series";
import { Button } from "../Button";
import {
  type AlertsDocumentState,
  CalendarAlertsStatus,
} from "../CalendarAlertsStatus";
import { CalendarBandControls } from "../CalendarBandControls";
import { clock } from "../calendarDate";
import { Switch } from "../Forms";
import { Fill } from "../kit/Fill";
import { classNames, dayName, hhmm, tierName } from "./format";
import { Phases } from "./Phases";
import "./calendar.css";

export function SeriesPanel({
  schedule,
  series,
  at,
  onPick,
  now,
  utc,
  limit,
  alerts,
  alertsState = "ready",
  alertsValid = true,
  busy = false,
  runs = [],
  notice,
  onBand,
  onSlot,
  onLead,
  onSeriesPage,
}: {
  schedule: CalendarSchedule;
  series: CalendarSeries;
  /** La salida elegida; sin ella, la primera publicada. */
  at?: number;
  onPick: (at: number) => void;
  now: number;
  utc: boolean;
  limit: number;
  alerts: CalendarAlerts;
  alertsState?: AlertsDocumentState;
  alertsValid?: boolean;
  busy?: boolean;
  runs?: readonly CalendarRun[];
  notice?: ReactNode;
  onBand?: (value: CalendarBand | undefined) => void;
  onSlot?: (at: number, enabled: boolean) => void;
  onLead?: (lead: number) => void;
  onSeriesPage: () => void;
}) {
  const race = useRace();
  const navigate = useUi((state) => state.navigate);
  const hint = useId();
  const mine = race.next?.series.id === series.id ? race.next.at : undefined;
  const picks = detailDepartures(schedule, series, now, limit).slice(0, 8);
  // Tu próxima carrera siempre está, aunque salga después de las que caben.
  if (mine !== undefined && mine > (picks.at(-1) ?? now))
    picks.splice(7, 1, mine);
  const chosen =
    at !== undefined && at >= now
      ? at
      : mine !== undefined && picks.includes(mine)
        ? mine
        : picks[0];
  const isDaily = daily(series);
  const isNext = chosen !== undefined && chosen === mine;
  const time = (value: number | undefined) =>
    value === undefined ? "—" : clock(value, utc);
  const band = alerts.bands.find((item) => item.seriesId === series.id);
  const alerted =
    chosen !== undefined && alertAt(schedule, series, chosen, alerts, limit);
  const slotOn =
    chosen !== undefined &&
    alerts.slots.some(
      (slot) => slot.seriesId === series.id && slot.at * 1000 === chosen,
    );
  const history = runs.some((run) => run.seriesId === series.id)
    ? seriesHistory(
        runs,
        series.id,
        Date.parse(schedule.validFrom),
        Date.parse(schedule.validUntil),
      )
    : undefined;
  const hidden = [
    calendarSeriesText.sessions,
    calendarSeriesText.cars,
    calendarSeriesText.content,
  ];
  const rules = [
    ...seriesRules(series)
      .filter(
        ([label, value]) =>
          !hidden.includes(label) && value !== calendarSeriesText.noRequirement,
      )
      // En la ficha la columna es estrecha: «Todas», no «Todas permitidas».
      .map(([label, value]) => [label, value?.replace(" permitidas", "")]),
    series.veLimit === null
      ? [
          calendarDetailText.format,
          series.format === "team"
            ? calendarDetailText.team
            : calendarDetailText.individual,
        ]
      : [calendarDetailText.energy, `${series.veLimit} % VE`],
  ];
  const { name, layout } = circuit(series.track);
  const left = chosen === undefined ? undefined : chosen - now;
  return (
    <section className="h-panel v-cal-panel" aria-label={text.panel.label}>
      <Fill
        color={raceText.color(series)}
        progress={left === undefined ? 0 : 1 - left / 3_600_000}
      >
        <div className="v-cal-panel-title">
          <h2>{series.name}</h2>
          <small>
            {[
              name + (layout ? ` ${layout}` : ""),
              classNames(series).join(", "),
            ]
              .filter(Boolean)
              .join(", ")}
          </small>
          {series.source === "racecontrol" && (
            <small>{text.panel.fallback}</small>
          )}
        </div>
        {left !== undefined && (
          <div className="v-cal-panel-clock">
            <strong
              role="timer"
              aria-label={text.panel.toTrack(raceText.remaining(left))}
            >
              {countdown(left)}
            </strong>
            <small>{tierName(series)}</small>
          </div>
        )}
      </Fill>
      <div className="v-cal-panel-body">
        {notice}
        <div className="v-cal-block">
          <h3>{text.panel.choose}</h3>
          <div className="v-cal-chips">
            {picks.map((value) => (
              <button
                type="button"
                key={value}
                aria-pressed={value === chosen}
                onClick={() => onPick(value)}
              >
                {dayName(value, now, utc) === calendarText.today
                  ? time(value)
                  : `${dayName(value, now, utc)} ${time(value)}`}
              </button>
            ))}
          </div>
        </div>
        {chosen !== undefined && (
          <Phases series={series} at={chosen} utc={utc} />
        )}
        <div className="v-cal-block v-cal-remind">
          {alertsState !== "ready" ? (
            <CalendarAlertsStatus state={alertsState} />
          ) : !alertsValid ? (
            <p role="status">{calendarAlertsText.duplicates}</p>
          ) : (
            <>
              <span className="v-cal-remind-text">
                <b>
                  {alerted && chosen !== undefined
                    ? text.panel.willRemind(
                        time(chosen - alerts.leadMin * 60_000),
                      )
                    : isDaily
                      ? text.panel.remindSeries
                      : text.panel.remind}
                </b>
                {isDaily && band && (
                  <small>
                    {text.list([
                      text.panel.band(hhmm(band.from), hhmm(band.to)),
                      calendarBandText.modes[band.mode].toLowerCase(),
                    ])}
                  </small>
                )}
              </span>
              {isDaily && (
                <Popover.Root modal={false}>
                  <Popover.Trigger className="v-button v-button--ghost v-button--sm">
                    <span className="v-button-label">
                      {text.panel.bandButton}
                    </span>
                  </Popover.Trigger>
                  <Popover.Portal>
                    <Popover.Positioner
                      className="v-positioner"
                      align="end"
                      sideOffset={6}
                    >
                      <Popover.Popup
                        className="h h-popup v-cal-popup"
                        aria-label={text.panel.bandTitle}
                      >
                        <CalendarBandControls
                          seriesId={series.id}
                          band={band}
                          defaultBand={defaultBand(series.id)}
                          every={series.recurrence.intervalMinutes}
                          lead={alerts.leadMin}
                          leads={calendarAlertLeads.slice(0, 3)}
                          days={calendarDays}
                          modes={calendarBandModes}
                          stepMinutes={30}
                          dayMinutes={calendarDayMinutes}
                          busy={busy}
                          onBand={onBand}
                          onLead={onLead}
                        />
                      </Popover.Popup>
                    </Popover.Positioner>
                  </Popover.Portal>
                </Popover.Root>
              )}
              <Switch
                hideLabel
                label={isDaily ? text.panel.remindSeries : text.panel.remind}
                checked={isDaily ? !!band : slotOn}
                pending={busy}
                disabled={isDaily ? !onBand : !onSlot || chosen === undefined}
                onCheckedChange={(value) => {
                  if (isDaily)
                    onBand?.(value ? defaultBand(series.id) : undefined);
                  else if (chosen !== undefined) onSlot?.(chosen, value);
                }}
              />
            </>
          )}
        </div>
        <div className="v-cal-block">
          <h3>{text.panel.rules}</h3>
          <dl className="v-cal-rules">
            {rules.map(([label, value]) => (
              <div key={label}>
                <dt>{label}</dt>
                <dd>{value}</dd>
              </div>
            ))}
          </dl>
          {series.notes.some((note) => note.includes("tracerudp")) && (
            <p className="v-cal-note v-cal-warn">{text.events.udp}</p>
          )}
        </div>
        {history && (
          <div className="v-cal-block">
            <h3>{text.panel.history}</h3>
            <dl className="v-cal-rules">
              {[
                [text.panel.races, history.count.replace(/ carreras$/u, "")],
                [text.panel.best, history.best],
                // «P7 · +2 SR» son dos datos: puesto y seguridad.
                [text.panel.mean, history.mean.replace(/^P(\d+).*$/u, "$1.º")],
                [
                  calendarSeriesText.security,
                  history.mean.replace(/^.*· /u, ""),
                ],
              ].map(([label, value]) => (
                <div key={label}>
                  <dt>{label}</dt>
                  <dd>{value}</dd>
                </div>
              ))}
            </dl>
          </div>
        )}
        <div className="v-cal-block">
          <Button size="sm" variant="ghost" onClick={onSeriesPage}>
            {text.panel.seriesPage}
            <Glyph name="chevron-right" size={13} />
          </Button>
        </div>
      </div>
      <footer className="v-cal-panel-foot">
        {isNext ? (
          <>
            <Button
              variant="primary"
              disabled={!!race.block}
              title={race.block?.reason}
              aria-describedby={race.block ? hint : undefined}
              onClick={race.start}
            >
              <Glyph name="play" size={15} />
              {text.panel.racing}
              {race.profile?.favorite && (
                <kbd>{calendarText.launchShortcut}</kbd>
              )}
            </Button>
            {race.block && (
              <span className="v-sr-only" id={hint}>
                {race.block.reason}
              </span>
            )}
            {race.program && (
              <span data-calendar-program>
                <Button
                  aria-pressed={race.program.on}
                  busy={race.program.busy}
                  disabled={race.program.disabled}
                  onClick={race.program.toggle}
                >
                  <Glyph name={race.program.on ? "check" : "clock"} size={15} />
                  {race.program.on
                    ? text.panel.programmed(time(race.program.at))
                    : text.panel.program(time(race.program.at))}
                </Button>
              </span>
            )}
          </>
        ) : (
          <Button
            variant="strong"
            disabled={chosen === undefined}
            onClick={() => {
              if (chosen !== undefined) race.choose(series.id, chosen);
            }}
          >
            {text.panel.pick}
          </Button>
        )}
        {raceMinutes(series) >= 60 && (
          <Button onClick={() => navigate("strategy")}>
            {text.panel.strategy}
          </Button>
        )}
      </footer>
    </section>
  );
}
