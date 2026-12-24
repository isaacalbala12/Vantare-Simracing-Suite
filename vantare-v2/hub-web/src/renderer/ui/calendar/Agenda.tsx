import { type ReactNode, useLayoutEffect, useRef, useState } from "react";
import type {
  CalendarAlerts,
  CalendarSchedule,
  CalendarView,
} from "../../../contract/generated/calendar";
import { Glyph } from "../../assets/icons/Glyph";
import { Icon } from "../../assets/icons/Icon";
import { calendarDayText } from "../../i18n/calendarDay";
import { calendarHubText as text } from "../../i18n/calendarHub";
import { calendarMonthText } from "../../i18n/calendarMonth";
import type { CalendarRun } from "../../screens/calendar/CalendarRun";
import { weekDates } from "../../screens/calendar/grid";
import { monthWeeks } from "../../screens/calendar/month";
import { Button, IconButton } from "../Button";
import { civilDay, datePart } from "../calendarDate";
import { Segmented } from "../Forms";
import { PageHead } from "../kit/Page";
import { WindowDialog as Dialog } from "../WindowDialog";
import { DayGrid } from "./DayGrid";
import { capital } from "./format";
import { MonthGrid } from "./MonthGrid";
import { WeekGrid } from "./WeekGrid";

export interface AgendaState {
  span: "day" | "week" | "month";
  /** Días, semanas o meses desde hoy, según la vista. */
  offset: number;
}
const long = (at: number, utc: boolean, options: Intl.DateTimeFormatOptions) =>
  new Intl.DateTimeFormat("es", {
    ...options,
    ...(utc ? { timeZone: "UTC" } : {}),
  }).format(at);

/** Día, semana y mes, en la misma tarjeta. */
export function Agenda({
  view,
  alerts,
  now,
  limit,
  runs,
  expired,
  state,
  onState,
  only,
  onOnly,
  canFollow,
  onFollow,
  onSeries,
  onOpen,
  notice,
}: {
  view: CalendarView;
  alerts: CalendarAlerts;
  now: number;
  limit: number;
  runs: readonly CalendarRun[];
  expired: boolean;
  state: AgendaState;
  onState: (value: AgendaState) => void;
  /** «Todas» o «Favoritas»: el mismo filtro que en Próximas. */
  only: string;
  onOnly: (value: string) => void;
  canFollow: boolean;
  onFollow: (id: string, followed: boolean) => void;
  onSeries: (id: string) => void;
  onOpen: (id: string, at?: number) => void;
  notice?: ReactNode;
}) {
  const { span, offset } = state;
  const utc = view.utc;
  const [full, setFull] = useState(false);
  const toggle = useRef<HTMLButtonElement>(null);
  const wasFull = useRef(false);
  useLayoutEffect(() => {
    if (wasFull.current && !full)
      toggle.current?.focus({ preventScroll: true });
    wasFull.current = full;
  }, [full]);
  const go = (value: number) => onState({ span, offset: value });
  const openDay = (at: number) =>
    onState({
      span: "day",
      offset: Math.round((at - civilDay(now, 0, utc)) / 86_400_000),
    });
  const published = [view.official, view.previous, view.fallback];
  const filtered = (schedule: CalendarSchedule) =>
    only === "all"
      ? schedule
      : {
          ...schedule,
          series: schedule.series.filter((series) =>
            view.following.includes(series.id),
          ),
        };
  const none = <p className="v-cal-note">{text.agenda.noFavorites}</p>;
  let title: string, detail: string, body: ReactNode;
  const empty = (past: boolean) => (
    <p className="v-cal-note">
      {past ? text.agenda.missingPast : text.agenda.unpublished}
    </p>
  );
  if (span === "day") {
    const day = civilDay(now, offset, utc);
    const next = civilDay(day, 1, utc);
    title = capital(
      long(day, utc, {
        weekday: "long",
        day: "numeric",
        month: "long",
      }).replace(",", ""),
    );
    detail = text.agenda.dayDetail;
    const schedule = published.find(
      (s) =>
        s && Date.parse(s.validFrom) < next && Date.parse(s.validUntil) > day,
    );
    const list = schedule && filtered(schedule);
    body = !list ? (
      empty(offset < 0)
    ) : !list.series.length ? (
      none
    ) : (
      <DayGrid
        schedule={list}
        day={day}
        alerts={alerts}
        following={view.following}
        now={now}
        utc={utc}
        limit={limit}
        canFollow={canFollow}
        onFollow={onFollow}
        onOpen={onOpen}
      />
    );
  } else if (span === "week") {
    const date = new Date(now);
    const start =
      Date.UTC(
        date.getUTCFullYear(),
        date.getUTCMonth(),
        date.getUTCDate() - ((date.getUTCDay() + 5) % 7),
      ) +
      offset * 7 * 86_400_000;
    const dates = weekDates(start, utc);
    const name = (at: number) =>
      `${datePart(at, "day", utc)} ${datePart(at, "month", utc)}`;
    title = text.agenda.range(name(dates[0]), name(dates[6]));
    const schedule = published.find(
      (s) => s && Date.parse(s.validFrom) === start,
    );
    detail = offset < 0 && schedule ? text.agenda.past : text.agenda.weekDetail;
    const list = schedule && filtered(schedule);
    body = !list ? (
      empty(offset < 0)
    ) : !list.series.length ? (
      none
    ) : (
      <WeekGrid
        schedule={list}
        dates={dates}
        alerts={alerts}
        following={view.following}
        now={now}
        utc={utc}
        limit={limit}
        runs={runs}
        readOnly={offset < 0}
        canFollow={canFollow}
        onFollow={onFollow}
        onSeries={offset < 0 ? undefined : onSeries}
        onOpen={offset < 0 ? undefined : onOpen}
        onDay={openDay}
      />
    );
  } else {
    const model = monthWeeks(
      view,
      Math.floor(now / 60_000) * 60_000,
      offset,
      utc,
      alerts,
      limit,
      expired,
    );
    const first = new Date(model.first);
    title = `${calendarMonthText.months[first.getUTCMonth()]} ${first.getUTCFullYear()}`;
    detail = text.agenda.monthDetail;
    body = (
      <MonthGrid
        model={model}
        now={now}
        utc={utc}
        limit={limit}
        runs={runs}
        onDay={openDay}
        onOpen={onOpen}
      />
    );
  }
  const content = (
    <>
      <PageHead
        title={title}
        detail={detail}
        actions={
          <>
            {span !== "month" && (
              <Segmented
                label={text.filters.label}
                value={only}
                onChange={onOnly}
                options={[
                  { value: "all", label: text.filters.all },
                  { value: "favorites", label: text.filters.favorites },
                ]}
              />
            )}
            <IconButton
              label={text.agenda.previous}
              onClick={() => go(offset - 1)}
            >
              <Glyph name="chevron-left" size={16} />
            </IconButton>
            <Button disabled={offset === 0} onClick={() => go(0)}>
              {text.agenda.today}
            </Button>
            <IconButton
              label={text.agenda.next}
              disabled={span === "week" && offset >= 1}
              onClick={() => go(offset + 1)}
            >
              <Glyph name="chevron-right" size={16} />
            </IconButton>
            <Segmented
              label={text.agenda.span}
              value={span}
              onChange={(value) =>
                onState({ span: value as AgendaState["span"], offset: 0 })
              }
              options={(["day", "week", "month"] as const).map((value) => ({
                value,
                label: text.agenda.spans[value],
              }))}
            />
            <IconButton
              ref={toggle}
              variant="ghost"
              label={full ? text.agenda.exitFull : text.agenda.full}
              aria-pressed={full}
              onClick={() => setFull(!full)}
            >
              <Icon name={full ? "shrink" : "expand"} />
            </IconButton>
          </>
        }
      />
      {notice}
      <section className="h-panel v-cal-table" data-view={span}>
        {body}
      </section>
    </>
  );
  return (
    <Dialog.Root modal={false} open={full} onOpenChange={setFull}>
      {full ? (
        <Dialog.Portal>
          <Dialog.Backdrop className="v-cal-full-backdrop" />
          <Dialog.Popup
            className="h v-cal-full"
            finalFocus={() =>
              toggle.current?.isConnected ? toggle.current : false
            }
          >
            <Dialog.Title className="v-sr-only">
              {calendarDayText.calendar}
            </Dialog.Title>
            {content}
          </Dialog.Popup>
        </Dialog.Portal>
      ) : (
        content
      )}
    </Dialog.Root>
  );
}
