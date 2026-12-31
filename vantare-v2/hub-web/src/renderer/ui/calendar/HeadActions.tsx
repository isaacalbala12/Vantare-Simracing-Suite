import type { CalendarView } from "../../../contract/generated/calendar";
import { Glyph } from "../../assets/icons/Glyph";
import { calendarText } from "../../i18n/calendar";
import { calendarHubText as text } from "../../i18n/calendarHub";
import { Button } from "../Button";
import { civilDay, clock, datePart } from "../calendarDate";
import { MenuButton } from "../kit/Menu";
import { cityName, dayName } from "./format";

export type CalendarHealth =
  | "ok"
  | "fallback"
  | "offline"
  | "expired"
  | "missing"
  | "loading";
const labels: Record<CalendarHealth, string> = {
  ok: calendarText.upToDate,
  fallback: calendarText.backup,
  offline: calendarText.offline,
  expired: calendarText.waiting,
  missing: calendarText.withoutSchedule,
  loading: calendarText.loading,
};
/** LMU suele publicar la semana nueva el lunes, sobre las 08:00 UTC. */
function nextPublication(now: number) {
  const date = new Date(now);
  date.setUTCHours(8, 0, 0, 0);
  date.setUTCDate(date.getUTCDate() + ((8 - date.getUTCDay()) % 7));
  if (date.getTime() <= now) date.setUTCDate(date.getUTCDate() + 7);
  return date.getTime();
}

export function HeadActions({
  view,
  health,
  now,
  busy,
  check,
  canUtc,
  onAlerts,
  onExport,
  onRefresh,
  onUtc,
}: {
  view?: CalendarView;
  health: CalendarHealth;
  now: number;
  busy: boolean;
  check?: "working" | "done" | "failed";
  canUtc: boolean;
  onAlerts?: () => void;
  onExport?: () => void;
  onRefresh: () => void;
  onUtc: (utc: boolean) => void;
}) {
  const utc = view?.utc ?? false;
  const stamp = view?.updated ? view.updated * 1000 : undefined;
  const updated =
    stamp === undefined
      ? text.schedule.never
      : text.schedule.updated(
          civilDay(stamp, 0, utc) === civilDay(now, 0, utc)
            ? `${calendarText.today} ${clock(stamp, utc)}`
            : `${dayName(stamp, now, utc)} ${clock(stamp, utc)}`,
        );
  const publication = nextPublication(now);
  const city = cityName();
  return (
    <>
      <span role="status" className="v-cal-check" data-check={check}>
        {check && text.check[check]}
      </span>
      <Button onClick={onAlerts} disabled={!onAlerts}>
        <Glyph name="bell" size={15} />
        {text.actions.alerts}
      </Button>
      <Button onClick={onExport} disabled={!onExport}>
        <Glyph name="calendar" size={15} />
        {text.actions.export}
      </Button>
      <MenuButton
        label={text.actions.more}
        chevron={false}
        align="end"
        items={[
          {
            id: "state",
            label: labels[health],
            detail: `${text.schedule.official}, ${updated}`,
            icon: health === "offline" ? "wifi-off" : "check",
            onSelect: onRefresh,
          },
          {
            id: "refresh",
            label: text.actions.refresh,
            detail: text.schedule.next(
              `${datePart(publication, "weekday", utc)} ${datePart(publication, "day", utc)}`,
            ),
            icon: "refresh-cw",
            disabled: busy || health === "offline",
            onSelect: onRefresh,
          },
          { id: "line", separator: true },
          {
            id: "local",
            label: city ? text.actions.local(city) : text.actions.localUnknown,
            icon: "clock",
            checked: !utc,
            disabled: !canUtc,
            onSelect: () => onUtc(false),
          },
          {
            id: "utc",
            label: text.actions.utc,
            icon: "clock",
            checked: utc,
            disabled: !canUtc,
            onSelect: () => onUtc(true),
          },
        ]}
      >
        <span aria-hidden="true">{text.more}</span>
        <span className="v-sr-only">{text.actions.more}</span>
      </MenuButton>
    </>
  );
}
