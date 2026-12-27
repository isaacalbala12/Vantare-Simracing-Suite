// @vitest-environment jsdom
// Programar el lanzamiento en el cambio de hora: un fallo aquí abre el juego
// una hora mal. Sustituye a la prueba de la vista retirada, sobre la ficha.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import {
  calendarDefaultAlerts,
  calendarLaunchLeadMs,
} from "../src/contract/generated/calendar";
import { calendarReference } from "../src/mock/calendar-reference";
import { RaceProvider } from "../src/renderer/app/Race";
import { UiProvider } from "../src/renderer/app/UiState";
import { SeriesPanel } from "../src/renderer/ui/calendar/SeriesPanel";
import { TooltipProvider } from "../src/renderer/ui/Layers";

const model = vi.hoisted(() => ({
  arm: vi.fn(),
  now: 0,
  utc: false,
  view: undefined as unknown,
  following: [] as string[],
}));
vi.mock("../src/renderer/screens/calendar/CalendarState", () => ({
  useCalendar: () => ({
    view: model.view,
    now: model.now,
    allowed: true,
    loaded: true,
    connected: true,
    reload: vi.fn(),
  }),
}));
vi.mock("../src/renderer/screens/calendar/CalendarPreferences", () => ({
  useCalendarPreferences: () => ({
    config: {
      following: model.following,
      alerts: { ...calendarDefaultAlerts, bands: [], slots: [] },
      utc: model.utc,
    },
    reload: vi.fn(),
  }),
}));
vi.mock("../src/renderer/screens/calendar/CalendarLauncher", () => ({
  useCalendarLauncher: () => ({ canLaunch: true, capture: () => undefined }),
  defaultCalendarProfile: (profiles: unknown[]) => profiles[0],
}));
vi.mock("../src/renderer/screens/calendar/CalendarLaunch", () => ({
  useCalendarLaunch: () => ({ busy: false, arm: model.arm, cancel: vi.fn() }),
}));
vi.mock("../src/renderer/screens/launcher/state", () => ({
  launcherKey: ["launcher"],
  launcherSelectionKey: ["launcher", "selection"],
  useLauncherSnapshot: () => ({
    view: {
      profiles: [{ id: "p", name: "QA", apps: ["a"], launchable: true }],
      apps: [],
      resident: true,
    },
  }),
}));
vi.mock("../src/renderer/screens/launcher/resident", () => ({
  useResident: () => undefined,
}));
vi.mock("../src/renderer/screens/launcher/resident-control", () => ({
  useResidentControl: () => ({}),
}));
vi.mock("../src/renderer/screens/launcher/resident-answer", () => ({
  useResidentAnswer: () => ({ available: () => false }),
}));
vi.mock("../src/renderer/app/LauncherRequest", () => ({
  useLauncherRequest: () => ({ pending: false }),
}));
vi.mock("../src/renderer/app/LauncherLaunch", () => ({
  useLauncherLaunch: () => ({}),
  launcherAccess: () => undefined,
}));

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  model.arm.mockReset();
});

// La hora que se enseña es la de apertura: tres minutos antes de la salida.
it.each([
  // Salto de marzo: se abre antes del salto y la salida cae después.
  ["marzo", "2026-03-29T01:01:00Z", "01:58", "00:58"],
  // Octubre: las 02:01 pasan dos veces; son dos instantes distintos.
  ["octubre, primera", "2026-10-25T00:04:00Z", "02:01", "00:01"],
  ["octubre, repetida", "2026-10-25T01:04:00Z", "02:01", "01:01"],
])(
  "programa el instante que enseña (%s), en Madrid y en UTC",
  (_, date, madrid, inUtc) => {
    const Native = Intl.DateTimeFormat;
    vi.spyOn(Intl, "DateTimeFormat").mockImplementation(
      function madridFormatter(locales, options) {
        return new Native(locales, {
          ...options,
          timeZone: options?.timeZone ?? "Europe/Madrid",
        });
      },
    );
    const official = calendarReference().official;
    if (!official) throw new Error("Missing schedule");
    const at = Date.parse(date);
    const series = {
      ...official.series[0],
      recurrence: {
        kind: "weekly",
        intervalMinutes: 0,
        days: ["Sun"],
        timesUTC: [date.slice(11, 16)],
      },
    };
    const schedule = {
      ...official,
      validFrom: `${date.slice(0, 10)}T00:00:00Z`,
      validUntil: `${date.slice(0, 10)}T23:59:59Z`,
      series: [series],
    };
    for (const utc of [false, true]) {
      Object.assign(model, {
        utc,
        // Lo justo para llegar: más atrás queda fuera del horario de ejemplo.
        now: at - 4 * 60_000,
        following: [series.id],
        view: { official: schedule, fallback: null, previous: null, utc },
      });
      const ui = render(
        <QueryClientProvider client={new QueryClient()}>
          <TooltipProvider>
            <UiProvider>
              <RaceProvider>
                <SeriesPanel
                  schedule={schedule}
                  series={series}
                  now={model.now}
                  utc={utc}
                  limit={10000}
                  alerts={{ ...calendarDefaultAlerts, bands: [], slots: [] }}
                  onPick={() => {}}
                  onSeriesPage={() => {}}
                />
              </RaceProvider>
            </UiProvider>
          </TooltipProvider>
        </QueryClientProvider>,
      );
      fireEvent.click(
        screen.getByRole("button", {
          name: `Abrir a las ${utc ? inUtc : madrid}`,
        }),
      );
      expect(model.arm).toHaveBeenLastCalledWith({
        kind: "once",
        seriesId: series.id,
        startAt: at,
      });
      expect(calendarLaunchLeadMs).toBe(180_000);
      ui.unmount();
    }
    expect(model.arm).toHaveBeenCalledTimes(2);
  },
);
