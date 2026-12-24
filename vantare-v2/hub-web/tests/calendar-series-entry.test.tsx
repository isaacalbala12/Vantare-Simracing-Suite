// @vitest-environment jsdom

import {
  cleanup,
  fireEvent,
  render as renderTree,
  screen,
  within,
} from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import fixture from "../fixtures/calendar-demo.json";
import type { CalendarView } from "../src/contract/generated/calendar";
import { calendarDefaultAlerts } from "../src/contract/generated/calendar";
import { UiProvider } from "../src/renderer/app/UiState";
import CalendarEntry from "../src/renderer/screens/calendar/entry";
import { clock } from "../src/renderer/ui/calendarDate";
import {
  ToastProvider,
  ToastViewport,
  TooltipProvider,
} from "../src/renderer/ui/Layers";
import { WindowDialogProvider } from "../src/renderer/ui/WindowDialog";

const render = (ui: ReactNode) =>
  renderTree(ui, {
    wrapper: ({ children }) => (
      <WindowDialogProvider>
        <ToastProvider>{children}</ToastProvider>
      </WindowDialogProvider>
    ),
  });
const model = vi.hoisted(() => ({
  client: { request: vi.fn() },
  view: undefined as CalendarView | undefined,
  now: 0,
  failure: undefined as string | undefined,
  preferenceFailure: undefined as
    | "coreUnavailable"
    | "calendarConflict"
    | "calendarScheduleUnavailable"
    | undefined,
  preferenceIntent: undefined as "utc" | "alerts" | undefined,
  discard: vi.fn(),
  reload: vi.fn(),
  alertsState: "ready" as "ready" | "protected" | "unavailable",
  canAlerts: true,
  alert: vi.fn(),
  band: vi.fn(),
}));
vi.mock("../src/renderer/app/SettingsState", () => ({
  useSettings: () => ({
    view: { general: { toasts: true }, protected: false },
  }),
}));
vi.mock("../src/renderer/app/Host", () => ({
  useHost: () => ({ client: model.client, hello: { demo: false } }),
}));
vi.mock("../src/renderer/screens/calendar/CalendarState", () => ({
  useCalendar: () => ({
    view: model.view,
    now: model.now,
    allowed: true,
    connected: true,
    loaded: true,
    busy: false,
    refresh: vi.fn(),
  }),
}));
vi.mock("../src/renderer/screens/calendar/CalendarPreferences", () => ({
  useCalendarPreferences: () => ({
    canFollow: true,
    canUtc: true,
    canAlerts: model.canAlerts,
    failure: model.preferenceFailure,
    failureIntent: model.preferenceIntent,
    canRetry: false,
    retry: vi.fn(),
    discard: model.discard,
    config: {
      documents: { alerts: model.alertsState },
      alerts: calendarDefaultAlerts,
      following: [],
      utc: true,
    },
    alert: model.alert,
    band: model.band,
    follow: vi.fn(),
    utc: vi.fn(),
  }),
}));
vi.mock("../src/renderer/screens/calendar/CalendarLauncher", () => ({
  useCalendarLauncher: () => ({
    canLaunch: true,
    profile: { name: "QA" },
    launch: vi.fn(),
  }),
}));
vi.mock("../src/renderer/screens/calendar/CalendarQARuns", () => ({
  useCalendarQARuns: () => [],
}));
vi.mock("../src/renderer/screens/calendar/CalendarHistory", () => ({
  useCalendarHistory: () => ({ failure: model.failure, reload: model.reload }),
}));
vi.mock("../src/renderer/app/SectionChrome", () => ({
  SectionChrome: ({
    tabs,
    activeTab,
    onTabChange,
  }: {
    tabs: { id: string; etiqueta: string }[];
    activeTab: string;
    onTabChange: (id: string) => void;
  }) => (
    <nav>
      {tabs.map((t) => (
        <button
          type="button"
          data-test-tab={t.id === activeTab}
          key={t.id}
          onClick={() => onTabChange(t.id)}
        >
          {t.etiqueta}
        </button>
      ))}
    </nav>
  ),
  SectionPanel: ({ children }: { children: ReactNode }) => children,
}));
vi.mock("../src/renderer/ui/CalendarFrame", () => ({
  CalendarFrame: ({
    children,
    onAlerts,
    onExport,
  }: {
    children: ReactNode;
    onAlerts: () => void;
    onExport: () => void;
  }) => (
    <>
      <button type="button" onClick={onAlerts}>
        Avisos
      </button>
      <button type="button" onClick={onExport}>
        Exportar ICS
      </button>
      {children}
    </>
  ),
}));
vi.mock("../src/renderer/ui/CalendarRail", () => ({
  CalendarRail: () => null,
}));
vi.mock("../src/renderer/ui/CalendarLiveView", () => ({
  CalendarLiveView: ({
    onSerie,
    onDetail,
  }: {
    onSerie: (id: string) => void;
    onDetail?: (id: string) => void;
  }) => (
    <>
      <button
        type="button"
        data-calendar-series={fixture.series[0].id}
        onClick={() => onSerie(fixture.series[0].id)}
      >
        Open daily
      </button>
      <button type="button" onClick={() => onDetail?.(fixture.series[0].id)}>
        Ficha
      </button>
    </>
  ),
}));
vi.mock("../src/renderer/ui/CalendarEventsView", () => ({
  CalendarEventsView: ({ onSerie }: { onSerie: (id: string) => void }) => (
    <button
      type="button"
      data-calendar-series={fixture.series[0].id}
      onClick={() => onSerie(fixture.series[0].id)}
    >
      Open event
    </button>
  ),
}));
beforeEach(() => {
  const from = Date.parse(fixture.validFrom);
  model.now = from + 12 * 3600_000;
  model.view = {
    official: fixture,
    fallback: null,
    previous: null,
    following: [],
    utc: true,
    checked: (from + 10 * 3600_000) / 1000,
    updated: (from + 9 * 3600_000) / 1000,
    invalidCache: false,
  };
  model.client.request.mockReset().mockResolvedValue({
    method: "calendar.icsPrepare",
    value: {
      calendar: "BEGIN:VCALENDAR\r\nEND:VCALENDAR\r\n",
      preparedHash: "a".repeat(64),
      entries: [],
      total: 0,
      validUntil: fixture.validUntil,
    },
  });
  model.failure = undefined;
  model.preferenceFailure = undefined;
  model.preferenceIntent = undefined;
  model.discard.mockClear();
  model.reload.mockClear();
  model.alert.mockClear();
  model.band.mockClear();
  model.canAlerts = true;
  model.alertsState = "ready";
});
afterEach(cleanup);
it("uses the last checked stamp and restores focus to the source series on return", () => {
  render(
    <UiProvider>
      <CalendarEntry />
    </UiProvider>,
  );
  fireEvent.click(screen.getByRole("button", { name: "Open daily" }));
  expect(document.activeElement).toBe(
    screen.getByRole("heading", { name: fixture.series[0].name }),
  );
  expect(
    screen.getByText(
      new RegExp(
        `actualizado hoy ${clock((model.view?.checked ?? 0) * 1000, true)}`,
      ),
    ),
  ).toBeTruthy();
  fireEvent.click(
    screen.getAllByRole("button", { name: "Próximas" }).at(-1) as HTMLElement,
  );
  expect(document.activeElement).toBe(
    screen.getByRole("button", { name: "Open daily" }),
  );
});
it("returns to Events without its count and routes the missing-series fallback to Upcoming", () => {
  const result = render(
    <UiProvider>
      <CalendarEntry />
    </UiProvider>,
  );
  fireEvent.click(screen.getByRole("button", { name: /Eventos/u }));
  fireEvent.click(screen.getByRole("button", { name: "Open event" }));
  expect(screen.getByRole("button", { name: "Eventos" })).toBeTruthy();
  model.view = {
    ...(model.view as CalendarView),
    official: { ...fixture, series: fixture.series.slice(1) },
  };
  result.rerender(
    <UiProvider>
      <CalendarEntry />
    </UiProvider>,
  );
  fireEvent.click(screen.getByRole("button", { name: "Volver" }));
  expect(screen.getByRole("button", { name: "Open daily" })).toBeTruthy();
});
it("shows a history failure with an explicit retry inside the series page", () => {
  model.failure = "busy";
  render(
    <UiProvider>
      <CalendarEntry />
    </UiProvider>,
  );
  fireEvent.click(screen.getByRole("button", { name: "Open daily" }));
  expect(screen.getByRole("alert")).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "Reintentar" }));
  expect(model.reload).toHaveBeenCalledOnce();
});

it("navigates from the real drawer to its series and gives focus to the title", () => {
  render(
    <TooltipProvider>
      <UiProvider>
        <CalendarEntry />
      </UiProvider>
    </TooltipProvider>,
  );
  fireEvent.click(screen.getByRole("button", { name: "Ficha" }));
  expect(screen.getByRole("dialog")).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "Ver serie" }));
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(document.activeElement).toBe(
    screen.getByRole("heading", { name: fixture.series[0].name }),
  );
});

it("clears the drawer on schedule expiry and never reopens it when a new publication arrives", async () => {
  const content = () => (
    <TooltipProvider>
      <button type="button" role="tab" aria-selected="true">
        Calendar fallback
      </button>
      <UiProvider>
        <CalendarEntry />
      </UiProvider>
    </TooltipProvider>
  );
  const result = render(content());
  const trigger = screen.getByRole("button", { name: "Ficha" });
  trigger.focus();
  fireEvent.click(trigger);
  expect(screen.getByRole("dialog")).toBeTruthy();
  const publication = model.view;
  model.view = undefined;
  result.rerender(content());
  expect(screen.queryByRole("dialog")).toBeNull();
  await vi.waitFor(() =>
    expect(document.activeElement).toBe(
      screen.getByRole("tab", { name: "Calendar fallback" }),
    ),
  );
  model.view = publication;
  result.rerender(content());
  expect(screen.queryByRole("dialog")).toBeNull();
});
it("returns from a series departure drawer to the exact departure button", async () => {
  render(
    <TooltipProvider>
      <UiProvider>
        <CalendarEntry />
      </UiProvider>
    </TooltipProvider>,
  );
  fireEvent.click(screen.getByRole("button", { name: "Open daily" }));
  const trigger = screen
    .getAllByRole("button")
    .find((node) => /^\d{2}:\d{2}$/.test(node.textContent ?? ""));
  if (!trigger) throw new Error("series departure missing");
  trigger.focus();
  fireEvent.click(trigger);
  fireEvent.click(screen.getByRole("button", { name: "Cerrar (Esc)" }));
  await vi.waitFor(() => expect(document.activeElement).toBe(trigger));
});

it("connects the series band and global lead controls to typed alert intents", () => {
  render(
    <UiProvider>
      <CalendarEntry />
    </UiProvider>,
  );
  fireEvent.click(screen.getByRole("button", { name: "Open daily" }));
  fireEvent.click(
    screen.getByRole("switch", { name: "Avisar por franja horaria" }),
  );
  expect(model.band).toHaveBeenCalledWith(fixture.series[0].id, {
    seriesId: fixture.series[0].id,
    from: 1200,
    to: 1380,
    days: "all",
    mode: "each",
  });
  fireEvent.click(screen.getByRole("button", { name: "15′" }));
  expect(model.alert).toHaveBeenCalledWith({ kind: "lead", value: 15 });
});
it("keeps series alert controls read-only when the document cannot be saved", () => {
  model.canAlerts = false;
  render(
    <UiProvider>
      <CalendarEntry />
    </UiProvider>,
  );
  fireEvent.click(screen.getByRole("button", { name: "Open daily" }));
  const toggle = screen.getByRole("switch", {
    name: "Avisar por franja horaria",
  });
  expect(toggle.getAttribute("aria-disabled")).toBe("true");
  fireEvent.click(toggle);
  fireEvent.click(screen.getByRole("button", { name: "15′" }));
  expect(model.band).not.toHaveBeenCalled();
  expect(model.alert).not.toHaveBeenCalled();
});

it("connects alert edits from the actual drawer to the same typed preferences", () => {
  render(
    <TooltipProvider>
      <UiProvider>
        <CalendarEntry />
      </UiProvider>
    </TooltipProvider>,
  );
  fireEvent.click(screen.getByRole("button", { name: "Ficha" }));
  fireEvent.click(
    screen.getByRole("switch", { name: "Avisar por franja horaria" }),
  );
  expect(model.band).toHaveBeenCalledWith(fixture.series[0].id, {
    seriesId: fixture.series[0].id,
    from: 1200,
    to: 1380,
    days: "all",
    mode: "each",
  });
  fireEvent.click(screen.getByRole("button", { name: "15′" }));
  expect(model.alert).toHaveBeenCalledWith({ kind: "lead", value: 15 });
});

it("keeps unrelated UTC errors outside Avisos and explains its own conflict without a blind retry", () => {
  model.preferenceFailure = "coreUnavailable";
  model.preferenceIntent = "utc";
  const result = render(
    <TooltipProvider>
      <UiProvider>
        <CalendarEntry />
      </UiProvider>
    </TooltipProvider>,
  );
  fireEvent.click(screen.getByRole("button", { name: /^Avisos\b/ }));
  const dialog = screen.getByRole("dialog");
  expect(within(dialog).queryByRole("alert")).toBeNull();
  model.preferenceFailure = "calendarConflict";
  model.preferenceIntent = "alerts";
  result.rerender(
    <TooltipProvider>
      <UiProvider>
        <CalendarEntry />
      </UiProvider>
    </TooltipProvider>,
  );
  expect(within(dialog).getByRole("alert").textContent).toContain(
    "Se ha actualizado desde otro sitio; revisa y repite",
  );
  expect(
    within(dialog).queryByRole("button", { name: "Reintentar" }),
  ).toBeNull();
});

it("opens the ICS dialog from the real detail drawer and returns to it on cancel", async () => {
  render(
    <TooltipProvider>
      <UiProvider>
        <CalendarEntry />
      </UiProvider>
    </TooltipProvider>,
  );
  fireEvent.click(screen.getByRole("button", { name: "Ficha" }));
  const trigger = screen.getByRole("button", {
    name: "Añadir a mi calendario",
  });
  trigger.focus();
  fireEvent.click(trigger);
  expect(
    screen.getByRole("dialog", { name: "Añadir a mi calendario" }),
  ).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "Cancelar" }));
  expect(
    screen.queryByRole("dialog", { name: "Añadir a mi calendario" }),
  ).toBeNull();
  await vi.waitFor(() => expect(document.activeElement).toBe(trigger));
});

it("blocks background switches until the active calendar dialog is closed", () => {
  render(
    <TooltipProvider>
      <UiProvider>
        <CalendarEntry />
      </UiProvider>
    </TooltipProvider>,
  );
  fireEvent.click(screen.getByRole("button", { name: /^Avisos\b/ }));
  expect(screen.getByRole("dialog", { name: /^Avisos\b/ })).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "Exportar ICS" }));
  expect(
    screen.queryByRole("dialog", { name: "Añadir a mi calendario" }),
  ).toBeNull();
  fireEvent.keyDown(screen.getByRole("dialog", { name: /^Avisos\b/ }), {
    key: "Escape",
  });
  fireEvent.click(screen.getByRole("button", { name: "Exportar ICS" }));
  expect(screen.queryByRole("dialog", { name: /^Avisos\b/ })).toBeNull();
  expect(
    screen.getByRole("dialog", { name: "Añadir a mi calendario" }),
  ).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: /^Avisos\b/ }));
  expect(screen.queryByRole("dialog", { name: /^Avisos\b/ })).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "Cancelar" }));
  fireEvent.click(screen.getByRole("button", { name: /^Avisos\b/ }));
  expect(
    screen.queryByRole("dialog", { name: "Añadir a mi calendario" }),
  ).toBeNull();
  expect(screen.getByRole("dialog", { name: /^Avisos\b/ })).toBeTruthy();
});

it("keeps ICS open during export then closes it with a visible saved notice", async () => {
  let finish!: (value: unknown) => void;
  model.client.request
    .mockImplementationOnce(async () => ({
      method: "calendar.icsPrepare",
      value: {
        calendar: "BEGIN:VCALENDAR\r\nEND:VCALENDAR\r\n",
        preparedHash: "a".repeat(64),
        entries: [],
        total: 0,
        validUntil: fixture.validUntil,
      },
    }))
    .mockImplementationOnce(
      () =>
        new Promise((r) => {
          finish = r;
        }),
    );
  render(
    <TooltipProvider>
      <UiProvider>
        <CalendarEntry />
      </UiProvider>
      <ToastViewport closeLabel="Cerrar aviso" />
    </TooltipProvider>,
  );
  fireEvent.click(screen.getByRole("button", { name: "Exportar ICS" }));
  await vi.waitFor(() =>
    expect(
      screen
        .getByRole("button", { name: "Descargar .ics" })
        .getAttribute("aria-disabled"),
    ).toBe("false"),
  );
  fireEvent.click(screen.getByRole("button", { name: "Descargar .ics" }));
  fireEvent.click(screen.getByRole("button", { name: "Cancelar" }));
  fireEvent.click(screen.getByRole("button", { name: "Cerrar (Esc)" }));
  expect(
    screen.getByRole("dialog", { name: "Añadir a mi calendario" }),
  ).toBeTruthy();
  finish({ method: "calendar.icsExport", status: "saved" });
  await vi.waitFor(() =>
    expect(
      screen.queryByRole("dialog", { name: "Añadir a mi calendario" }),
    ).toBeNull(),
  );
  expect(screen.getByText("Calendario guardado.")).toBeTruthy();
});

it.each([true, false])(
  "wires replacement answer=%s with the opaque id and acknowledges a saved result",
  async (replace) => {
    const prepared = {
      method: "calendar.icsPrepare",
      value: {
        calendar: "BEGIN:VCALENDAR\r\nEND:VCALENDAR\r\n",
        preparedHash: "a".repeat(64),
        entries: [],
        total: 0,
        validUntil: fixture.validUntil,
      },
    };
    model.client.request
      .mockResolvedValueOnce(prepared)
      .mockResolvedValueOnce({
        method: "calendar.icsExport",
        status: "replacementRequired",
        confirmationId: "b".repeat(64),
      })
      .mockResolvedValueOnce({
        method: "calendar.icsReplace",
        status: replace ? "saved" : "cancelled",
      })
      .mockResolvedValueOnce(prepared);
    render(
      <TooltipProvider>
        <UiProvider>
          <CalendarEntry />
        </UiProvider>
        <ToastViewport closeLabel="Cerrar aviso" />
      </TooltipProvider>,
    );
    fireEvent.click(screen.getByRole("button", { name: "Exportar ICS" }));
    await vi.waitFor(() =>
      expect(
        screen
          .getByRole("button", { name: "Descargar .ics" })
          .getAttribute("aria-disabled"),
      ).toBe("false"),
    );
    fireEvent.click(screen.getByRole("button", { name: "Descargar .ics" }));
    await vi.waitFor(() =>
      expect(
        screen.getByRole("alertdialog", { name: "¿Reemplazar?" }),
      ).toBeTruthy(),
    );
    const question = screen.getByRole("alertdialog", { name: "¿Reemplazar?" });
    fireEvent.click(
      within(question).getByRole("button", {
        name: replace ? "Reemplazar" : "Cancelar",
      }),
    );
    await vi.waitFor(() =>
      expect(model.client.request).toHaveBeenCalledWith({
        method: "calendar.icsReplace",
        confirmationId: "b".repeat(64),
        replace,
      }),
    );
    if (replace) {
      await vi.waitFor(() =>
        expect(
          screen.queryByRole("dialog", { name: "Añadir a mi calendario" }),
        ).toBeNull(),
      );
      expect(screen.getByText("Calendario guardado.")).toBeTruthy();
    } else {
      await vi.waitFor(() =>
        expect(
          screen.queryByRole("alertdialog", { name: "¿Reemplazar?" }),
        ).toBeNull(),
      );
      expect(
        screen.getByRole("dialog", { name: "Añadir a mi calendario" }),
      ).toBeTruthy();
      expect(screen.queryByText("Calendario guardado.")).toBeNull();
    }
  },
);

vi.mock("../src/renderer/screens/calendar/CalendarLaunch", () => ({
  useCalendarLaunch: () => ({
    view: undefined,
    busy: false,
    arm: vi.fn(),
    cancel: vi.fn(),
  }),
}));
