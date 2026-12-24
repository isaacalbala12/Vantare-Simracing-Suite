import { type ReactNode, useId } from "react";
import {
  type CalendarSchedule,
  calendarDefaultAlerts,
} from "../../../contract/generated/calendar";
import { calendarText as text } from "../../i18n/calendar";
import { Button } from "../Button";
import {
  type AlertsDocumentState,
  CalendarAlertsStatus,
} from "../CalendarAlertsStatus";
import { weekDays, weekTitle } from "../calendarDate";
import { Switch } from "../Forms";
import { PageHead } from "../kit/Page";
import { Empty } from "../kit/State";
import { WeekGrid } from "./WeekGrid";

/** Sin horario vigente: se dice qué pasa y se enseña la semana anterior. */
export function Expired({
  previous,
  utc,
  now,
  following,
  limit,
  notifyWeek,
  alertsState = "ready",
  notifyDisabled,
  notifyDisabledReason,
  notifyBusy,
  onNotifyWeek,
  onRefresh,
  busy,
  actions,
  notice,
}: {
  previous: CalendarSchedule | null;
  utc: boolean;
  now: number;
  following: readonly string[];
  limit: number;
  notifyWeek: boolean;
  alertsState?: AlertsDocumentState;
  notifyDisabled: boolean;
  notifyDisabledReason?: string;
  notifyBusy: boolean;
  onNotifyWeek: (value: boolean) => void;
  onRefresh: () => void;
  busy: boolean;
  actions?: ReactNode;
  notice?: ReactNode;
}) {
  const hint = useId();
  if (!previous)
    return (
      <>
        <PageHead
          title={text.missing}
          detail={text.missingHelp}
          actions={actions}
        />
        {notice}
        <Empty
          icon="wifi-off"
          title={text.withoutSchedule}
          action={
            <Button onClick={onRefresh} busy={busy}>
              {text.retry}
            </Button>
          }
        />
      </>
    );
  const from = Date.parse(previous.validFrom);
  return (
    <>
      <PageHead
        title={text.expiredTitle(
          weekTitle(from, true),
          weekTitle(Date.parse(previous.validUntil), true),
        )}
        detail={text.expiredHelp(following.length)}
        actions={actions}
      />
      {notice}
      <div className="v-cal-notify">
        <Button onClick={onRefresh} busy={busy}>
          {text.searchNow}
        </Button>
        {alertsState === "ready" ? (
          <>
            <Switch
              disabled={notifyDisabled}
              pending={notifyBusy}
              onCheckedChange={(value) => {
                if (!notifyDisabled) onNotifyWeek(value);
              }}
              label={text.notifyWeek}
              checked={notifyWeek}
              aria-describedby={hint}
            />
            <small id={hint} role="status">
              {notifyDisabledReason ?? text.notifyWeekHelp}
            </small>
          </>
        ) : (
          <CalendarAlertsStatus state={alertsState} />
        )}
      </div>
      <section
        className="h-panel v-cal-table"
        aria-label={text.lastWeek(weekTitle(from, utc))}
      >
        <div className="h-panel-title">
          <h2>{text.lastWeek(weekTitle(from, utc))}</h2>
          <small>{text.readonly}</small>
        </div>
        <WeekGrid
          schedule={previous}
          dates={weekDays(from, utc)}
          alerts={{
            ...calendarDefaultAlerts,
            bands: [],
            slots: [],
            channels: { ...calendarDefaultAlerts.channels },
          }}
          following={following}
          now={now}
          utc={utc}
          limit={limit}
          runs={[]}
          readOnly
        />
      </section>
    </>
  );
}
