// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { AnalysisRequest } from "../src/contract/generated/analysis";
import type { Reply } from "../src/contract/generated/contract";
import { analysisQaNow } from "../src/mock/analysis-scenes";
import { createMockHost } from "../src/mock/host";
import { AnalysisController } from "../src/renderer/app/AnalysisController";
import * as host from "../src/renderer/app/Host";
import {
  SectionChromeProvider,
  SectionTabsSlot,
} from "../src/renderer/app/SectionChrome";
import * as settings from "../src/renderer/app/SettingsState";
import { UiProvider } from "../src/renderer/app/UiState";
import { type Client, HostFailure } from "../src/renderer/bridge/client";
import Analysis from "../src/renderer/screens/analysis/entry";
import { TooltipProvider } from "../src/renderer/ui/Layers";

const access = {
  ...host.offline.access,
  verified: true,
  blocked: false,
  analysis: true,
};
function bridge() {
  const mock = createMockHost(
    "analysis-qa-catalog",
    undefined,
    () => analysisQaNow,
  );
  let id = 0;
  return vi.fn(async (request: AnalysisRequest): Promise<Reply> => {
    const r = mock({ kind: "request", id: ++id, request });
    if (r?.kind === "response") return r.result;
    if (r?.kind === "failure") throw new HostFailure(r.error);
    throw Error("fixture has no response");
  });
}
function mount(request = bridge(), timeZone = "UTC") {
  vi.spyOn(host, "useHost").mockReturnValue({
    client: { request } as unknown as Client,
  });
  vi.spyOn(settings, "useSettings").mockReturnValue({
    view: { general: { grabacion: true } },
  } as unknown as ReturnType<typeof settings.useSettings>);
  const cache = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  cache.setQueryData(host.coreKey, { ...host.offline, access });
  const ui = render(
    <QueryClientProvider client={cache}>
      <UiProvider>
        <TooltipProvider>
          <SectionChromeProvider>
            <SectionTabsSlot />
            <Analysis clock={() => analysisQaNow} timeZone={timeZone} />
          </SectionChromeProvider>
        </TooltipProvider>
      </UiProvider>
    </QueryClientProvider>,
  );
  return ui;
}
beforeEach(() =>
  vi.stubGlobal(
    "IntersectionObserver",
    class {
      observe() {}
      disconnect() {}
    },
  ),
);
afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});
const toList = async () =>
  userEvent.click(await screen.findByRole("tab", { name: "Grabaciones" }));
const selectRow = async (index = 1) => {
  await toList();
  await userEvent.click(
    (
      await screen.findAllByRole("button", { name: /Circuito sin identificar/ })
    )[index],
  );
};
const openData = async () =>
  userEvent.click(await screen.findByRole("button", { name: "Datos" }));
it("opens on Vueltas with the newest recording and both tabs live", async () => {
  const request = bridge();
  mount(request);
  await screen.findByRole("button", { name: "Datos" });
  expect(
    screen.getByRole("tab", { name: "Vueltas" }).getAttribute("aria-selected"),
  ).toBe("true");
  expect(screen.queryByRole("tab", { name: /Mapa|Comparar/ })).toBeNull();
  // La grabación que se está grabando (la primera) no se abre sola.
  expect(
    request.mock.calls.filter(([r]) => r.method === "analysis.open"),
  ).toHaveLength(1);
});
it("opens the host mock, renders approximate reduced signals and closes its token on returning", async () => {
  const request = bridge();
  mount(request);
  await selectRow();
  await openData();
  await screen.findByText("Detalle técnico de la grabación");
  const data = within(document.querySelector(".h-an-dialog") as HTMLElement);
  expect(data.getByText("≈1:51.6", { selector: "strong" })).toBeTruthy();
  const bestRow = data
    .getByRole("rowheader", { name: "Vuelta 7" })
    .closest("tr");
  if (!bestRow) throw Error("missing best row");
  expect(within(bestRow).getByText("mejor")).toBeTruthy();
  expect(within(bestRow).getByText("183,6")).toBeTruthy();
  expect(within(bestRow).getByText("70 %")).toBeTruthy();
  expect(
    within(bestRow)
      .getByRole("meter", { name: "Acelerador %" })
      .getAttribute("value"),
  ).toBe("0.7");
  expect(data.getByText("de 10 vueltas completas")).toBeTruthy();
  expect(
    data.getByText("10 completas · 1 con huecos · 3 sin tiempo"),
  ).toBeTruthy();
  expect(
    data.getByRole("heading", { name: "Diferencia con tu mejor vuelta" }),
  ).toBeTruthy();
  expect(data.getAllByRole("img")).toHaveLength(14);
  expect(data.getAllByText("Incompleta").length).toBeGreaterThan(0);
  expect(data.getByText("Con huecos")).toBeTruthy();
  expect(data.getByText("≈ parte estimada")).toBeTruthy();
  expect(data.getByText("Sin cerrar")).toBeTruthy();
  await userEvent.click(screen.getByRole("button", { name: "Cerrar" }));
  await toList();
  await waitFor(() =>
    expect(
      request.mock.calls.some(([r]) => r.method === "analysis.close"),
    ).toBe(true),
  );
});
it.each([
  ["UTC", "Hoy, 16:05, 21,4 MB"],
  ["Europe/Madrid", "Hoy, 17:05, 21,4 MB"],
])(
  "uses the injected clock and zone %s in the recording heading",
  async (zone, metadata) => {
    mount(bridge(), zone);
    await selectRow();
    await openData();
    expect(await screen.findByText(metadata)).toBeTruthy();
  },
);
it("keeps technical counters folded and preserves u64 strings exactly", async () => {
  const real = bridge();
  const request = vi.fn(async (r: AnalysisRequest) => {
    const reply = await real(r);
    return reply.method === "analysis.open"
      ? {
          ...reply,
          attempted: "18446744073709551614",
          total: "18446744073709551613",
        }
      : reply;
  });
  mount(request);
  await selectRow();
  await openData();
  const summary = await screen.findByText("Detalle técnico de la grabación");
  const details = summary.closest("details");
  expect(details?.open).toBe(false);
  await userEvent.click(summary);
  expect(details?.open).toBe(true);
  for (const value of [
    "18446744073709551615",
    "18446744073709551614",
    "18446744073709551613",
  ])
    expect(screen.getByText(value)).toBeTruthy();
});
it("shows no invented zero for missing speed and no best lap for incomplete data", async () => {
  const real = bridge();
  mount(
    vi.fn(async (r: AnalysisRequest) => {
      const reply = await real(r);
      return reply.method === "analysis.open"
        ? {
            ...reply,
            laps: reply.laps.map((lap) => ({
              ...lap,
              sealed: false,
              speed: { ...lap.speed, min: null, mean: null, max: null },
            })),
          }
        : reply;
    }),
  );
  await selectRow();
  await screen.findByRole("button", { name: "Datos" });
  expect(
    screen.getByText("Velocidad máx.", { selector: "dt" }).nextElementSibling
      ?.textContent,
  ).toBe("—");
  await openData();
  expect(
    screen
      .getAllByText("Velocidad máx.")[1]
      .parentElement?.querySelector("strong")?.textContent,
  ).toBe("—");
});
it("does not open the database of the current recording", async () => {
  const request = bridge();
  mount(request);
  await selectRow(0);
  expect(
    await screen.findByText("Esta sesión se está grabando ahora"),
  ).toBeTruthy();
  // La fila que se graba es la primera: nunca se pide abrirla.
  const catalog = await request({ method: "analysis.catalog" });
  const live =
    catalog.method === "analysis.catalog"
      ? catalog.recordings.find((row) => row.recording)?.id
      : undefined;
  expect(live).toBeTruthy();
  expect(
    request.mock.calls.some(
      ([r]) => r.method === "analysis.open" && r.id === live,
    ),
  ).toBe(false);
});
it.each([
  ["analysisChanged", "La grabación ha cambiado", 1],
  ["analysisTooLarge", "Esta grabación es demasiado grande para abrirla", 1],
  ["analysisNotFound", "Esta grabación ya no está", 1],
  ["analysisLocked", "Otro programa tiene abierta esta grabación", 2],
  ["analysisUnreadable", "No se puede leer esta grabación", 2],
  ["analysisIncompatible", "Esta grabación es de otra versión de Vantare", 2],
  ["analysisTimeout", "El lector no responde", 2],
] as const)(
  "renders approved typed %s without exposing host text",
  async (kind, title, actions) => {
    const real = bridge();
    mount(
      vi.fn(async (r: AnalysisRequest) => {
        if (r.method === "analysis.open") throw new HostFailure({ kind });
        return real(r);
      }),
    );
    await selectRow();
    const heading = await screen.findByRole("heading", { name: title });
    const parent = heading.parentElement;
    if (!parent) throw Error("missing error container");
    expect(within(parent).getAllByRole("button")).toHaveLength(actions);
    expect(
      screen.getAllByRole("button", { name: "Volver a la lista" }),
    ).toHaveLength(1);
  },
);
it("returns silently after host cancellation", async () => {
  const real = bridge();
  mount(
    vi.fn(async (r: AnalysisRequest) => {
      if (r.method === "analysis.open")
        throw new HostFailure({ kind: "analysisCancelled" });
      return real(r);
    }),
  );
  await selectRow();
  await waitFor(() =>
    expect(screen.getAllByText("Coche sin identificar")).toHaveLength(10),
  );
  expect(screen.queryByRole("alert")).toBeNull();
});
it("cancels an in-flight opening before reloading the list", async () => {
  const real = bridge();
  let reject: ((e: HostFailure) => void) | undefined;
  const request = vi.fn((r: AnalysisRequest) => {
    if (r.method === "analysis.open")
      return new Promise<Reply>((_, fail) => {
        reject = fail;
      });
    if (r.method === "analysis.cancel" && reject) {
      reject(new HostFailure({ kind: "analysisCancelled" }));
      reject = undefined;
    }
    return real(r);
  });
  mount(request);
  await screen.findByRole("button", { name: "Cancelar" });
  await userEvent.click(screen.getByRole("button", { name: "Cancelar" }));
  await screen.findAllByText("Coche sin identificar");
  expect(screen.queryByText("Leyendo vueltas…")).toBeNull();
});
it("closes a late open token after unmount", async () => {
  const real = bridge();
  let release: (r: Reply) => void = () => {};
  const request = vi.fn((r: AnalysisRequest) =>
    r.method === "analysis.open"
      ? new Promise<Reply>((done) => {
          release = done;
        })
      : real(r),
  );
  const ui = mount(request);
  await waitFor(() =>
    expect(request.mock.calls.some(([r]) => r.method === "analysis.open")).toBe(
      true,
    ),
  );
  ui.unmount();
  release({
    method: "analysis.open",
    session: "f".repeat(64),
    watermark: "0",
    attempted: "0",
    total: "0",
    lostBlocks: "0",
    lostTailBlocks: "0",
    finished: true,
    laps: [],
    sessions: [],
  });
  await waitFor(() =>
    expect(request).toHaveBeenCalledWith({
      method: "analysis.close",
      session: "f".repeat(64),
    }),
  );
});
it("closes the preceding token before opening a different recording", async () => {
  const request = bridge();
  const c = new AnalysisController({ request });
  c.load();
  await waitFor(() => expect(c.snapshot().loading).toBe(false));
  c.open(c.snapshot().rows[1]);
  await waitFor(() => expect(c.snapshot().opened).toBeTruthy());
  c.open(c.snapshot().rows[2]);
  await waitFor(() =>
    expect(
      request.mock.calls.filter(([r]) => r.method === "analysis.open"),
    ).toHaveLength(2),
  );
  c.dispose();
  await waitFor(() =>
    expect(
      request.mock.calls.filter(([r]) => r.method === "analysis.close"),
    ).toHaveLength(2),
  );
  expect(
    request.mock.calls
      .map(([r]) => r.method)
      .filter((m) => m === "analysis.open" || m === "analysis.close"),
  ).toEqual([
    "analysis.open",
    "analysis.close",
    "analysis.open",
    "analysis.close",
  ]);
});

it("renders the 1300 laps of a 24 h race", async () => {
  const real = bridge();
  const request = vi.fn(async (r: AnalysisRequest) => {
    const reply = await real(r);
    if (reply.method !== "analysis.open" || !("laps" in reply)) return reply;
    const laps = Array.from({ length: 1300 }, (_, i) => ({
      ...reply.laps[i % reply.laps.length],
      index: i,
      lap: i + 1,
    }));
    return { ...reply, laps };
  });
  const start = performance.now();
  mount(request);
  await waitFor(
    () =>
      expect(
        document.querySelectorAll(".h-an-lap").length,
      ).toBeGreaterThanOrEqual(1300),
    { timeout: 60_000 },
  );
  console.info(
    `1300 laps: ${Math.round(performance.now() - start)} ms (jsdom)`,
  );
  // Choosing a lap renders the list again.
  const choice = document.querySelector<HTMLButtonElement>(
    ".h-an-lap .h-an-choice[aria-pressed='false']",
  );
  if (!choice) throw Error("no comparable lap");
  const pick = performance.now();
  fireEvent.click(choice);
  await waitFor(() => expect(choice.getAttribute("aria-pressed")).toBe("true"));
  console.info(`choose a lap: ${Math.round(performance.now() - pick)} ms`);
}, 120_000);
