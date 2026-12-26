// @vitest-environment jsdom
// Pantallas del Calendario con la maqueta A. Sustituye a las pruebas de las
// vistas retiradas (ficha flotante, columna derecha, día, semana, mes…).
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { type ComponentProps, useState } from "react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import alertsReference from "../fixtures/calendar-alerts-reference.json";
import fixture from "../fixtures/calendar-demo.json";
import type { CalendarAlerts } from "../src/contract/generated/calendar";
import { calendarReference } from "../src/mock/calendar-reference";
import { calendarRuns } from "../src/mock/calendar-runs";
import { UiProvider } from "../src/renderer/app/UiState";
import { calendarText } from "../src/renderer/i18n/calendar";
import { calendarEventsText } from "../src/renderer/i18n/calendarEvents";
import { calendarHubText as text } from "../src/renderer/i18n/calendarHub";
import { Agenda, type AgendaState } from "../src/renderer/ui/calendar/Agenda";
import { Events } from "../src/renderer/ui/calendar/Events";
import { Expired } from "../src/renderer/ui/calendar/Expired";
import { HeadActions } from "../src/renderer/ui/calendar/HeadActions";
import { Mine } from "../src/renderer/ui/calendar/Mine";
import { SeriesPanel } from "../src/renderer/ui/calendar/SeriesPanel";
import {
  noFilters,
  Upcoming,
  type UpcomingFilters,
} from "../src/renderer/ui/calendar/Upcoming";
import { TooltipProvider } from "../src/renderer/ui/Layers";

const race = vi.hoisted(() => ({
  value: {} as Record<string, unknown>,
}));
vi.mock("../src/renderer/app/Race", () => ({ useRace: () => race.value }));

const view = () => {
  const value = calendarReference();
  value.utc = true;
  return value;
};
const schedule = () => {
  const value = calendarReference().official;
  if (!value) throw new Error("Missing publication");
  return value;
};
const alerts = alertsReference as CalendarAlerts;
const quiet = { ...alerts, bands: [], slots: [] };
const now = Date.parse("2026-10-08T17:47:13Z");
const gt3 = "beginner-lmgt3-fixed";

beforeEach(() => {
  race.value = {
    next: undefined,
    block: undefined,
    profile: { name: "QA", favorite: true },
    program: undefined,
    start: vi.fn(),
    choose: vi.fn(),
  };
});
afterEach(cleanup);
const show = (node: React.ReactNode) =>
  render(
    <TooltipProvider>
      <UiProvider>{node}</UiProvider>
    </TooltipProvider>,
  );

function Table(
  props: Partial<ComponentProps<typeof Upcoming>> & {
    initial?: UpcomingFilters;
  },
) {
  const [filters, setFilters] = useState(props.initial ?? noFilters);
  return (
    <Upcoming
      schedule={schedule()}
      alerts={alerts}
      following={view().following}
      now={now}
      utc
      limit={10000}
      canFollow
      onFollow={() => {}}
      onSelect={() => {}}
      {...props}
      filters={filters}
      onFilters={setFilters}
    />
  );
}
it("orders followed series first, marks alerted departures and selects without mutating", () => {
  const select = vi.fn(),
    follow = vi.fn();
  const source = schedule();
  const before = JSON.stringify(source);
  // Franja de todo el día: el aviso no depende de la hora de la máquina.
  const allDay: CalendarAlerts = {
    ...quiet,
    bands: [{ seriesId: gt3, from: 0, to: 1440, days: "all", mode: "each" }],
  };
  const { container } = show(
    <Table
      schedule={source}
      alerts={allDay}
      onSelect={select}
      onFollow={follow}
    />,
  );
  const names = [...container.querySelectorAll(".v-cal-name b")].map(
    (node) => node.textContent,
  );
  expect(names.slice(0, 3).sort()).toEqual([
    "10 Hours of Road Atlanta",
    "LMGT3 Fixed",
    "WEC Weekly",
  ]);
  const departure = screen.getByRole("button", {
    name: `LMGT3 Fixed a las 18:15, ${text.table.alerted}`,
  });
  fireEvent.click(departure);
  expect(select).toHaveBeenLastCalledWith(
    gt3,
    Date.parse("2026-10-08T18:15:00Z"),
  );
  const name = [...container.querySelectorAll<HTMLElement>(".v-cal-name")];
  fireEvent.click(
    name.find((node) => node.textContent?.startsWith("LMGT3 Fixed")) as Element,
  );
  expect(select).toHaveBeenLastCalledWith(gt3);
  fireEvent.click(
    screen.getByRole("button", {
      name: calendarText.toggleFavorite("LMGT3 Fixed"),
    }),
  );
  expect(follow).toHaveBeenCalledWith(gt3, false);
  expect(JSON.stringify(source)).toBe(before);
});
it("filters by favorites and text, and says when nothing matches", () => {
  const { container } = show(<Table />);
  fireEvent.click(screen.getByRole("button", { name: text.filters.favorites }));
  expect(container.querySelectorAll(".v-cal-name")).toHaveLength(3);
  fireEvent.change(screen.getByRole("searchbox"), {
    target: { value: "no-hay-serie" },
  });
  expect(screen.getByText(text.table.empty)).toBeTruthy();
});
it("keeps favorite stars disabled when the document cannot be written", () => {
  const follow = vi.fn();
  show(<Table canFollow={false} onFollow={follow} />);
  for (const star of screen.getAllByRole("button", {
    name: /^Alternar favorita:/u,
  })) {
    expect(star).toHaveProperty("disabled", true);
    fireEvent.click(star);
  }
  expect(follow).not.toHaveBeenCalled();
});

function Panel(props: Partial<ComponentProps<typeof SeriesPanel>>) {
  const source = schedule();
  const [at, setAt] = useState(props.at);
  return (
    <SeriesPanel
      schedule={source}
      series={source.series.find((s) => s.id === gt3) ?? source.series[0]}
      now={now}
      utc
      limit={10000}
      alerts={alerts}
      onSeriesPage={() => {}}
      {...props}
      at={at}
      onPick={setAt}
    />
  );
}
it("picks a departure, keeps it across a clock tick and offers «Corro esta»", () => {
  const { rerender } = show(<Panel />);
  fireEvent.click(screen.getByRole("button", { name: "18:15" }));
  rerender(
    <TooltipProvider>
      <UiProvider>
        <Panel now={now + 1000} />
      </UiProvider>
    </TooltipProvider>,
  );
  expect(
    screen.getByRole("button", { name: "18:15", pressed: true }),
  ).toBeTruthy();
  expect(screen.getByText("18:26")).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: text.panel.pick }));
  expect(race.value.choose).toHaveBeenCalledWith(
    gt3,
    Date.parse("2026-10-08T18:15:00Z"),
  );
});
it("launches and programs only the next race, and respects the block", () => {
  const at = Date.parse("2026-10-08T18:00:00Z");
  const toggle = vi.fn();
  race.value = {
    ...race.value,
    next: { series: { id: gt3 }, at },
    program: { at: at - 180_000, on: false, toggle },
  };
  const { unmount } = show(<Panel />);
  fireEvent.click(screen.getByRole("button", { name: /^Lanzar/u }));
  expect(race.value.start).toHaveBeenCalledOnce();
  fireEvent.click(screen.getByRole("button", { name: "Abrir a las 17:57" }));
  expect(toggle).toHaveBeenCalledOnce();
  unmount();
  race.value = {
    ...race.value,
    block: { reason: "Ya estás en pista" },
    start: vi.fn(),
  };
  show(<Panel />);
  const launch = screen.getByRole("button", { name: /^Lanzar/u });
  expect(launch).toHaveProperty("disabled", true);
  fireEvent.click(launch);
  expect(race.value.start).not.toHaveBeenCalled();
});
it("shows and launches your next race even beyond the first eight departures", () => {
  // A las 17:47, con aviso desde las 20:00, la próxima es la novena salida.
  const at = Date.parse("2026-10-08T20:00:00Z");
  race.value = {
    ...race.value,
    next: { series: { id: gt3 }, at },
    program: { at: at - 180_000, on: false, toggle: vi.fn() },
  };
  show(<Panel />);
  expect(
    screen.getByRole("button", { name: "20:00" }).getAttribute("aria-pressed"),
  ).toBe("true");
  screen.getByRole("button", { name: /^Lanzar/u });
  screen.getByRole("button", { name: "Abrir a las 19:57" });
});
it("toggles the daily band from the ficha and only when it can be saved", () => {
  const band = vi.fn();
  const first = show(<Panel alerts={quiet} onBand={band} />);
  fireEvent.click(
    screen.getByRole("switch", { name: text.panel.remindSeries }),
  );
  expect(band).toHaveBeenCalledWith({
    seriesId: gt3,
    from: 1200,
    to: 1380,
    days: "all",
    mode: "each",
  });
  first.unmount();
  show(<Panel alerts={quiet} />);
  expect(
    screen
      .getByRole("switch", { name: text.panel.remindSeries })
      .getAttribute("aria-disabled"),
  ).toBe("true");
});
it("toggles one departure of an event, marks the fallback and the launch option", () => {
  const source = schedule();
  const event = source.series.find(
    (s) => s.id === "weekly-10-hours-of-road-atlanta",
  );
  if (!event) throw new Error("Missing event");
  const slot = vi.fn(),
    page = vi.fn();
  show(
    <Panel
      series={{ ...event, source: "racecontrol" }}
      alerts={quiet}
      onSlot={slot}
      onSeriesPage={page}
    />,
  );
  fireEvent.click(screen.getByRole("switch", { name: text.panel.remind }));
  expect(slot).toHaveBeenCalledWith(expect.any(Number), true);
  expect(screen.getByText(text.panel.fallback)).toBeTruthy();
  expect(screen.getByText(text.events.udp)).toBeTruthy();
  expect(
    screen.getByRole("button", { name: text.panel.strategy }),
  ).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: text.panel.seriesPage }));
  expect(page).toHaveBeenCalledOnce();
});

function AgendaHarness({
  initial,
  ...props
}: Partial<ComponentProps<typeof Agenda>> & { initial?: AgendaState }) {
  const [state, setState] = useState<AgendaState>(
    initial ?? { span: "week", offset: 0 },
  );
  const [only, setOnly] = useState("all");
  return (
    <Agenda
      view={view()}
      alerts={alerts}
      now={now}
      limit={10000}
      runs={[]}
      expired={false}
      canFollow
      onFollow={() => {}}
      onSeries={() => {}}
      onOpen={() => {}}
      {...props}
      state={state}
      onState={setState}
      only={only}
      onOnly={setOnly}
    />
  );
}
const title = () => screen.getByRole("heading", { level: 1 }).textContent;
it("moves between weeks: unpublished is empty and the past one is read-only", () => {
  show(<AgendaHarness />);
  expect(title()).toBe("6 oct a 12 oct");
  fireEvent.click(screen.getByRole("button", { name: text.agenda.next }));
  expect(screen.getByText(text.agenda.unpublished)).toBeTruthy();
  expect(screen.getByRole("button", { name: text.agenda.next })).toHaveProperty(
    "disabled",
    true,
  );
  fireEvent.click(screen.getByRole("button", { name: text.agenda.today }));
  fireEvent.click(screen.getByRole("button", { name: text.agenda.previous }));
  expect(screen.getByText(text.agenda.past)).toBeTruthy();
  for (const star of screen.getAllByRole("button", {
    name: /^Alternar favorita:/u,
  }))
    expect(star).toHaveProperty("disabled", true);
});
it("opens a series and a departure from the week, and the favorite by id", () => {
  const series = vi.fn(),
    open = vi.fn(),
    follow = vi.fn();
  show(<AgendaHarness onSeries={series} onOpen={open} onFollow={follow} />);
  fireEvent.click(screen.getByRole("button", { name: /^WEC Weekly/u }));
  expect(series).toHaveBeenCalledWith("weekly-wec-weekly");
  fireEvent.click(screen.getByRole("button", { name: "20:00" }));
  expect(open).toHaveBeenCalledWith(
    "weekly-wec-weekly",
    Date.parse("2026-10-08T20:00:00Z"),
  );
  fireEvent.click(
    screen.getByRole("button", {
      name: calendarText.toggleFavorite("LMGT3 Fixed"),
    }),
  );
  expect(follow).toHaveBeenCalledWith(gt3, false);
});
it("shows the day with every departure of an event and moves day by day", () => {
  const open = vi.fn();
  show(<AgendaHarness initial={{ span: "day", offset: 0 }} onOpen={open} />);
  expect(title()).toBe("Jueves 8 de octubre");
  fireEvent.click(
    screen.getByRole("button", { name: /^WEC Weekly a las 20:00/u }),
  );
  expect(open).toHaveBeenCalledWith(
    "weekly-wec-weekly",
    Date.parse("2026-10-08T20:00:00Z"),
  );
  fireEvent.click(screen.getByRole("button", { name: text.agenda.next }));
  expect(title()).toBe("Viernes 9 de octubre");
});
it.each(["week", "day"] as const)(
  "filters the %s by favorites and keeps the filter when moving",
  (span) => {
    const stars = () =>
      screen.queryAllByRole("button", { name: /^Alternar favorita:/u });
    const first = show(<AgendaHarness initial={{ span, offset: 0 }} />);
    expect(stars().length).toBeGreaterThan(3);
    fireEvent.click(
      screen.getByRole("button", { name: text.filters.favorites }),
    );
    expect(stars()).toHaveLength(3);
    for (const star of stars())
      expect(star.getAttribute("aria-pressed")).toBe("true");
    fireEvent.click(screen.getByRole("button", { name: text.agenda.previous }));
    fireEvent.click(screen.getByRole("button", { name: text.agenda.today }));
    expect(stars()).toHaveLength(3);
    first.unmount();
    show(
      <AgendaHarness
        initial={{ span, offset: 0 }}
        view={{ ...view(), following: [] }}
      />,
    );
    fireEvent.click(
      screen.getByRole("button", { name: text.filters.favorites }),
    );
    expect(stars()).toHaveLength(0);
    expect(screen.getByText(text.agenda.noFavorites)).toBeTruthy();
  },
);
it("launches from Mis carreras and from every event, and says why it cannot", () => {
  const start = vi.fn();
  race.value = { ...race.value, start };
  const launch = { name: /^Lanzar/u };
  const first = show(mine());
  // Solo la primera de lo que viene: es la que se corre ahora.
  fireEvent.click(screen.getByRole("button", launch));
  expect(start).toHaveBeenCalledOnce();
  first.unmount();
  const second = show(events());
  const cards = screen.getAllByRole("article");
  expect(screen.getAllByRole("button", launch)).toHaveLength(cards.length);
  fireEvent.click(within(cards[0]).getByRole("button", launch));
  expect(start).toHaveBeenCalledTimes(2);
  second.unmount();
  race.value = { ...race.value, block: { reason: "Ya estás en pista" } };
  for (const node of [mine(), events()]) {
    const shown = show(node);
    const button = screen.getAllByRole("button", launch)[0];
    expect(button).toHaveProperty("disabled", true);
    expect(button.getAttribute("aria-describedby")).toBeTruthy();
    expect(screen.getAllByText("Ya estás en pista").length).toBeGreaterThan(0);
    fireEvent.click(button);
    shown.unmount();
  }
  expect(start).toHaveBeenCalledTimes(2);
});
it("shows the month, opens a day and an event, and navigates", () => {
  const open = vi.fn();
  show(<AgendaHarness initial={{ span: "month", offset: 0 }} onOpen={open} />);
  expect(title()).toBe("Octubre 2026");
  fireEvent.click(
    screen.getAllByRole("button", { name: "10 Hours of Road Atlanta" })[0],
  );
  expect(open).toHaveBeenCalledWith(
    "weekly-10-hours-of-road-atlanta",
    expect.any(Number),
  );
  fireEvent.click(screen.getByRole("button", { name: text.agenda.next }));
  expect(title()).toBe("Noviembre 2026");
  fireEvent.click(screen.getByRole("button", { name: text.agenda.today }));
  expect(title()).toBe("Octubre 2026");
  fireEvent.click(screen.getByRole("button", { name: /^8\b/u }));
  expect(title()).toBe("Jueves 8 de octubre");
});
it.each(["escape", "button"])(
  "keeps window controls and restores focus on full screen %s exit",
  async (mode) => {
    show(
      <>
        <div className="v-window-controls">
          <button type="button">Cerrar ventana QA</button>
        </div>
        <AgendaHarness />
      </>,
    );
    const trigger = screen.getByRole("button", { name: text.agenda.full });
    trigger.focus();
    fireEvent.click(trigger);
    const dialog = screen.getByRole("dialog", {
      name: calendarText.calendar,
    });
    const control = screen.getByRole("button", { name: "Cerrar ventana QA" });
    control.focus();
    expect(document.activeElement).toBe(control);
    expect(control.closest('[inert], [aria-hidden="true"]')).toBeNull();
    dialog.focus();
    if (mode === "escape")
      fireEvent.keyDown(dialog, { key: "Escape", code: "Escape" });
    else
      fireEvent.click(
        screen.getByRole("button", { name: text.agenda.exitFull }),
      );
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await waitFor(() =>
      expect(document.activeElement).toBe(
        screen.getByRole("button", { name: text.agenda.full }),
      ),
    );
  },
);

function mine(props: Partial<ComponentProps<typeof Mine>> = {}) {
  return (
    <Mine
      schedule={schedule()}
      alerts={alerts}
      following={view().following}
      now={now}
      utc
      limit={1000}
      runs={[]}
      canEdit
      onSheet={() => {}}
      onSettings={() => {}}
      onChange={() => {}}
      {...props}
    />
  );
}
it("lists what is ahead, removes alerts and says there is no history", () => {
  const change = vi.fn(),
    sheet = vi.fn(),
    settings = vi.fn();
  show(mine({ onChange: change, onSheet: sheet, onSettings: settings }));
  expect(screen.getByText(text.mine.noRuns)).toBeTruthy();
  fireEvent.click(
    screen.getByRole("button", { name: text.mine.remove("LMGT3 Fixed") }),
  );
  expect(change).toHaveBeenCalledWith({
    kind: "band",
    id: gt3,
    enabled: false,
    patch: {},
  });
  fireEvent.click(
    screen.getByRole("button", { name: text.mine.remove("WEC Weekly") }),
  );
  expect(change).toHaveBeenLastCalledWith(
    expect.objectContaining({ kind: "slot", enabled: false }),
  );
  fireEvent.click(screen.getAllByRole("button", { name: text.mine.sheet })[0]);
  expect(sheet).toHaveBeenCalledOnce();
  fireEvent.click(screen.getByRole("button", { name: text.mine.settings }));
  expect(settings).toHaveBeenCalledOnce();
});
it("shows published-week runs and filters departures without alert", () => {
  const before = JSON.stringify(calendarRuns);
  show(mine({ runs: calendarRuns, alerts: quiet }));
  expect(screen.getByText("4.º en 2:01.384")).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: text.mine.alerted }));
  expect(screen.getByText(text.mine.nothing)).toBeTruthy();
  expect(screen.getByText(text.mine.noAlerts)).toBeTruthy();
  expect(JSON.stringify(calendarRuns)).toBe(before);
});

function events(props: Partial<ComponentProps<typeof Events>> = {}) {
  return (
    <Events
      schedule={schedule()}
      alerts={alerts}
      following={view().following}
      now={now}
      utc
      limit={1000}
      busy={false}
      canFollow
      onFollow={() => {}}
      onSeries={() => {}}
      onSheet={() => {}}
      onStrategy={() => {}}
      actions={null}
      {...props}
    />
  );
}
it("toggles event slots and favorites, keeps focus while saving", () => {
  const toggle = vi.fn(),
    follow = vi.fn();
  const result = show(events({ onToggle: toggle, onFollow: follow }));
  const card = () => screen.getByRole("article", { name: "WEC Weekly" });
  const slot = within(card()).getByRole("button", { name: "18:00" });
  slot.focus();
  fireEvent.click(slot);
  expect(toggle).toHaveBeenCalledWith(
    "weekly-wec-weekly",
    Date.parse("2026-10-08T18:00:00Z"),
  );
  result.rerender(
    <TooltipProvider>
      <UiProvider>{events({ onToggle: toggle, busy: true })}</UiProvider>
    </TooltipProvider>,
  );
  expect(document.activeElement).toBe(slot);
  expect(slot.getAttribute("aria-disabled")).toBe("true");
  fireEvent.click(slot);
  expect(toggle).toHaveBeenCalledOnce();
});
it("never toggles a departed slot and does not invent events", () => {
  const source = schedule();
  const weekly = source.series.find((s) => s.id === "weekly-wec-weekly");
  if (!weekly) throw new Error("weekly series missing");
  const first = show(
    events({
      now: Date.parse("2026-10-08T21:00:00Z"),
      schedule: {
        ...source,
        series: [
          {
            ...weekly,
            recurrence: {
              kind: "weekly-slots",
              intervalMinutes: 0,
              days: ["Thu"],
              timesUTC: ["20:00", "22:00"],
            },
          },
        ],
      },
    }),
  );
  // Lo que ya salió se cuenta, pero no se ofrece: no hay botón que pulsar.
  expect(screen.queryByRole("button", { name: "20:00" })).toBeNull();
  expect(screen.getByText(text.events.gone(1))).toBeTruthy();
  first.unmount();
  show(events({ schedule: { ...source, series: [source.series[0]] } }));
  expect(screen.getByText(calendarEventsText.emptyHelp)).toBeTruthy();
  expect(screen.queryByRole("article")).toBeNull();
});

function expired(props: Partial<ComponentProps<typeof Expired>> = {}) {
  return (
    <Expired
      previous={fixture}
      utc
      now={Date.parse(fixture.validUntil) + 1000}
      following={[]}
      limit={1000}
      notifyWeek
      notifyDisabled={false}
      notifyBusy={false}
      onNotifyWeek={() => {}}
      onRefresh={() => {}}
      busy={false}
      {...props}
    />
  );
}
it("offers a retry without a cached publication", () => {
  const refresh = vi.fn();
  show(expired({ previous: null, onRefresh: refresh }));
  fireEvent.click(screen.getByRole("button", { name: calendarText.retry }));
  expect(refresh).toHaveBeenCalledOnce();
  expect(screen.queryByText(fixture.series[0].name)).toBeNull();
});
it("keeps the expired week read-only, refreshes and saves the notice once", () => {
  const refresh = vi.fn(),
    notify = vi.fn();
  const result = show(expired({ onRefresh: refresh, onNotifyWeek: notify }));
  for (const series of fixture.series)
    expect(screen.getByText(series.name)).toBeTruthy();
  for (const star of screen.getAllByRole("button", {
    name: /^Alternar favorita:/u,
  }))
    expect(star).toHaveProperty("disabled", true);
  fireEvent.click(screen.getByRole("button", { name: calendarText.searchNow }));
  expect(refresh).toHaveBeenCalledOnce();
  const control = screen.getByRole("switch", {
    name: calendarText.notifyWeek,
  });
  control.focus();
  fireEvent.click(control);
  expect(notify).toHaveBeenCalledExactlyOnceWith(false);
  result.rerender(
    <TooltipProvider>
      <UiProvider>
        {expired({ notifyBusy: true, onNotifyWeek: notify })}
      </UiProvider>
    </TooltipProvider>,
  );
  expect(document.activeElement).toBe(control);
  fireEvent.click(control);
  expect(notify).toHaveBeenCalledOnce();
});
it.each(["protected", "unavailable", "loading"] as const)(
  "does not invent a next-week value for %s alerts",
  (alertsState) => {
    show(expired({ alertsState, notifyDisabled: true }));
    expect(
      screen.queryByRole("switch", { name: calendarText.notifyWeek }),
    ).toBeNull();
    expect(screen.getByRole("status").textContent).toBeTruthy();
  },
);

it("changes hours, refreshes, opens alerts and export from the header", () => {
  const utc = vi.fn(),
    refresh = vi.fn(),
    openAlerts = vi.fn(),
    exported = vi.fn();
  show(
    <HeadActions
      view={view()}
      health="ok"
      now={now}
      busy={false}
      canUtc
      onAlerts={openAlerts}
      onExport={exported}
      onRefresh={refresh}
      onUtc={utc}
    />,
  );
  fireEvent.click(screen.getByRole("button", { name: text.actions.alerts }));
  fireEvent.click(screen.getByRole("button", { name: text.actions.export }));
  expect(openAlerts).toHaveBeenCalledOnce();
  expect(exported).toHaveBeenCalledOnce();
  const menu = () =>
    fireEvent.click(screen.getByRole("button", { name: text.actions.more }));
  menu();
  fireEvent.click(screen.getByRole("menuitem", { name: text.actions.utc }));
  expect(utc).toHaveBeenCalledWith(true);
  menu();
  expect(screen.getByRole("menuitem", { name: /^Al día/u })).toBeTruthy();
  fireEvent.click(
    screen.getByRole("menuitem", { name: /^Buscar horario nuevo/u }),
  );
  expect(refresh).toHaveBeenCalledOnce();
});
