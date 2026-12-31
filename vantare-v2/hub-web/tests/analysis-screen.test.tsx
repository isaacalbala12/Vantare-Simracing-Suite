// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import type { AnalysisRequest } from "../src/contract/generated/analysis";
import type { HostToUi, Reply } from "../src/contract/generated/contract";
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
import { lapTime } from "../src/renderer/i18n/analysis.es";
import { recordingStatusText as statusText } from "../src/renderer/i18n/recording-status.es";
import Analysis from "../src/renderer/screens/analysis/entry";
import { TooltipProvider } from "../src/renderer/ui/Layers";

const access = {
  ...host.offline.access,
  verified: true,
  blocked: false,
  analysis: true,
};
const observers: {
  node?: Element;
  receive: (entries: { isIntersecting: boolean }[]) => void;
}[] = [];
vi.stubGlobal(
  "IntersectionObserver",
  class {
    entry: (typeof observers)[number];
    constructor(receive: (typeof observers)[number]["receive"]) {
      this.entry = { receive };
      observers.push(this.entry);
    }
    observe(node: Element) {
      this.entry.node = node;
    }
    disconnect() {}
  },
);
function bridge(scene = "catalog") {
  const mock = createMockHost(
    `analysis-qa-${scene}`,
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
function mount(
  request = bridge(),
  analysis = true,
  enabled = true,
  clock = () => analysisQaNow,
  timeZone = "UTC",
  listen?: Client["listen"],
  shared?: QueryClient,
) {
  vi.spyOn(host, "useHost").mockReturnValue({
    client: { request, listen } as unknown as Client,
  });
  vi.spyOn(settings, "useSettings").mockReturnValue({
    view: { general: { grabacion: enabled } },
  } as unknown as ReturnType<typeof settings.useSettings>);
  const cache =
    shared ??
    new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });
  cache.setQueryData(host.coreKey, {
    ...host.offline,
    access: { ...access, analysis },
  });
  return render(
    <QueryClientProvider client={cache}>
      <UiProvider>
        <TooltipProvider>
          <SectionChromeProvider>
            <SectionTabsSlot />
            <Analysis clock={clock} timeZone={timeZone} />
          </SectionChromeProvider>
        </TooltipProvider>
      </UiProvider>
    </QueryClientProvider>,
  );
}
const toList = async () =>
  userEvent.click(await screen.findByRole("tab", { name: "Grabaciones" }));
afterEach(() => {
  cleanup();
  observers.length = 0;
  vi.restoreAllMocks();
  vi.useRealTimers();
});
it("formats approximate times with one decimal and carries rounding", () => {
  expect(lapTime(111600)).toBe("≈1:51.6");
  expect(lapTime(119999)).toBe("≈2:00.0");
  expect(lapTime(null)).toBe("—");
});
it("loads newest first, groups by local day, never invents car names and does not inspect offscreen rows", async () => {
  const request = bridge();
  mount(request);
  await toList();
  await screen.findAllByText("Coche sin identificar");
  expect(screen.getAllByText("Coche sin identificar")).toHaveLength(10);
  expect(screen.queryByText(/Coche #/)).toBeNull();
  expect(
    request.mock.calls.filter(([r]) => r.method === "analysis.inspect"),
  ).toHaveLength(0);
  await act(async () => {
    observers[0].receive([{ isIntersecting: true }]);
  });
  await screen.findByText("≈1:51.6");
  expect(
    request.mock.calls.filter(([r]) => r.method === "analysis.inspect"),
  ).toHaveLength(1);
  const c = new AnalysisController({ request });
  c.load();
  await waitFor(() => expect(c.snapshot().loading).toBe(false));
  expect(c.snapshot().rows[0].startedAtMs).toBeGreaterThan(
    c.snapshot().rows[1].startedAtMs,
  );
  c.dispose();
});
it("filters locally and clears search by keyboard", async () => {
  const request = bridge();
  mount(request);
  await toList();
  await screen.findAllByText("Coche sin identificar");
  const before = request.mock.calls.length;
  await userEvent.type(screen.getByRole("searchbox"), "unknown");
  expect(
    screen.getByText("Ninguna grabación coincide con la búsqueda"),
  ).toBeTruthy();
  await userEvent.clear(screen.getByRole("searchbox"));
  expect(screen.getAllByText("Coche sin identificar")).toHaveLength(10);
  // Buscando se leen las que faltan (#3049); no se relee el catálogo.
  expect(request.mock.calls.slice(before).map(([r]) => r.method)).not.toContain(
    "analysis.catalog",
  );
});
it("lists the date in words, concise, and the unidentified fallback text", async () => {
  mount();
  await toList();
  await screen.findAllByText("Coche sin identificar");
  for (const label of ["Hoy, 18:42", "Ayer, 21:10"])
    expect(screen.getByText(label, { selector: "time" })).toBeTruthy();
  expect(
    screen.getAllByText("Circuito sin identificar", { selector: "em" }),
  ).toHaveLength(10);
  expect(screen.getByRole("columnheader", { name: "Abrir" })).toBeTruthy();
  expect(screen.queryByRole("columnheader", { name: "—" })).toBeNull();
});
it.each([
  ["UTC", "Ayer", "23:30"],
  ["Europe/Madrid", "Hoy", "00:30"],
])(
  "groups the same recording with injected clock and zone %s",
  async (zone, label, time) => {
    const real = bridge();
    const request = vi.fn(async (r: AnalysisRequest) => {
      const reply = await real(r);
      return reply.method === "analysis.catalog"
        ? {
            ...reply,
            recordings: [
              {
                ...reply.recordings[0],
                startedAtMs: Date.parse("2026-11-16T23:30:00Z"),
              },
            ],
          }
        : reply;
    });
    mount(request, true, true, () => Date.parse("2026-11-17T00:30:00Z"), zone);
    await toList();
    expect(
      await screen.findByText(`${label}, ${time}`, { selector: "time" }),
    ).toBeTruthy();
  },
);
it("opens on Vueltas and moves between the two tabs by keyboard", async () => {
  mount();
  await screen.findByRole("button", { name: "Ver datos" });
  const laps = screen.getByRole("tab", { name: "Vueltas" });
  expect(laps.getAttribute("aria-selected")).toBe("true");
  laps.focus();
  await userEvent.keyboard("{ArrowDown}");
  expect(
    screen
      .getByRole("tab", { name: "Grabaciones" })
      .getAttribute("aria-selected"),
  ).toBe("true");
  await screen.findAllByText("Coche sin identificar");
});
it("inspects visible rows in series, retries Busy after 500ms, and cancels the queue on exit", async () => {
  vi.useFakeTimers();
  const real = bridge();
  let active = 0;
  let max = 0;
  let inspections = 0;
  const request = vi.fn(async (r: AnalysisRequest) => {
    if (r.method === "analysis.inspect") {
      ++active;
      max = Math.max(active, max);
      ++inspections;
      await Promise.resolve();
      --active;
      if (inspections === 1) throw new HostFailure({ kind: "busy" });
    }
    return real(r);
  });
  const c = new AnalysisController({ request });
  c.load();
  await vi.advanceTimersByTimeAsync(0);
  c.visibleRow("1".padStart(64, "0"), true);
  c.visibleRow("2".padStart(64, "0"), true);
  await vi.advanceTimersByTimeAsync(499);
  expect(inspections).toBe(1);
  await vi.advanceTimersByTimeAsync(1);
  expect(inspections).toBe(3);
  expect(max).toBe(1);
  c.dispose();
  await vi.advanceTimersByTimeAsync(5000);
  expect(inspections).toBe(3);
  expect(request).toHaveBeenLastCalledWith({ method: "analysis.cancel" });
});
it("abandons Busy retry when its row leaves view", async () => {
  vi.useFakeTimers();
  const real = bridge();
  const request = vi.fn(async (r: AnalysisRequest) => {
    if (r.method === "analysis.inspect")
      throw new HostFailure({ kind: "busy" });
    return real(r);
  });
  const c = new AnalysisController({ request });
  c.load();
  await vi.advanceTimersByTimeAsync(0);
  c.visibleRow("1", true);
  await vi.advanceTimersByTimeAsync(0);
  c.visibleRow("1", false);
  await vi.advanceTimersByTimeAsync(1000);
  expect(
    request.mock.calls.filter(([r]) => r.method === "analysis.inspect"),
  ).toHaveLength(1);
  c.dispose();
});
it("renders every row state including current recording without opening it", async () => {
  const request = bridge();
  mount(request);
  await toList();
  await screen.findAllByText("Coche sin identificar");
  await act(async () => {
    for (const o of observers) o.receive([{ isIntersecting: true }]);
  });
  for (const text of [
    "Completa",
    "Incompleta",
    "No se puede leer",
    "Abierta por otro programa",
    "De otra versión",
  ])
    expect(await screen.findAllByText(text)).toBeTruthy();
  expect(screen.getAllByText("Grabando ahora")).toBeTruthy();
  // La lista no abre ninguna: solo la entrada en Vueltas abre la más nueva.
  expect(
    request.mock.calls.filter(([r]) => r.method === "analysis.open").length,
  ).toBeLessThanOrEqual(1);
});
it("does no reader work without permission", () => {
  const request = bridge();
  mount(request, false);
  expect(
    screen.getByText("Análisis no está incluido en tu acceso"),
  ).toBeTruthy();
  expect(request).not.toHaveBeenCalled();
});
it.each([
  ["empty", true, "Todavía no hay grabaciones"],
  ["disabled-empty", false, "La grabación automática está apagada"],
  ["catalog-error", true, "No se puede leer la carpeta de grabaciones"],
] as const)("renders list state %s", async (scene, enabled, text) => {
  mount(bridge(scene), true, enabled);
  expect(await screen.findByText(text)).toBeTruthy();
});
it("says in Grabaciones that new sessions are not saved while recording is off", async () => {
  mount(bridge("disabled"), true, false);
  await toList();
  expect(await screen.findByText(statusText.disabledHelp)).toBeTruthy();
  expect(
    screen
      .getByRole("switch", { name: "Grabar mis vueltas" })
      .getAttribute("aria-checked"),
  ).toBe("false");
});
it("says in the main area why there are no recordings when their folder is not a folder", async () => {
  mount(bridge("status-folderUnusable"));
  // The same clear message the status panel gives, where the user is looking.
  const title = await screen.findByRole("heading", {
    name: statusText.folderUnusable,
  });
  const notice = title.closest(".v-an-notice");
  expect(notice?.textContent).toContain(statusText.folderUnusableHelp);
  // Trying again does not turn a link into a folder: no such button, and no
  // sign of the passing failure it is offered for.
  expect(
    screen.queryByRole("button", { name: "Volver a intentar" }),
  ).toBeNull();
  expect(
    screen.queryByText("No se puede leer la carpeta de grabaciones"),
  ).toBeNull();
  // Announced once: the notice repeats the text, not the announcement.
  expect(notice?.querySelector("[role=status], [role=alert]")).toBeNull();
});
it("shows the unusable folder as an error and measures no space without limits", async () => {
  // Con grabaciones en la lista y un estado sin límites, el panel sigue
  // diciendo por qué no se graba, en rojo, y no mide el espacio contra nada.
  const unusable = bridge("status-folderUnusable");
  const catalog = bridge();
  mount(
    vi.fn((request: AnalysisRequest) =>
      request.method === "analysis.status"
        ? unusable(request)
        : catalog(request),
    ),
  );
  const said = await screen.findByText(statusText.folderUnusable, {
    selector: "[role=status]",
  });
  expect(said.closest(".v-badge")?.classList).toContain("v-badge--err");
  await toList();
  await screen.findAllByText("Circuito sin identificar");
  // Ni el bloque «Espacio» del panel ni la línea de uso de la tira.
  expect(screen.queryByText(statusText.space)).toBeNull();
  expect(document.body.textContent).not.toMatch(/\d\s+de\s+0\b/);
});
it("shows the loading skeleton after 300ms and cancels on unmount", async () => {
  vi.useFakeTimers();
  const request = vi.fn((r: AnalysisRequest) =>
    r.method === "analysis.catalog"
      ? new Promise<Reply>(() => {})
      : Promise.resolve({
          method: "analysis.cancel",
          cancelled: false,
        } as Reply),
  );
  const ui = mount(request);
  await act(async () => {
    screen.getByRole("tab", { name: "Grabaciones" }).click();
  });
  await act(() => vi.advanceTimersByTimeAsync(299));
  expect(
    screen.queryByRole("status", { name: "Buscando grabaciones…" }),
  ).toBeNull();
  await act(() => vi.advanceTimersByTimeAsync(1));
  expect(
    screen.getByRole("status", { name: "Buscando grabaciones…" }),
  ).toBeTruthy();
  ui.unmount();
  expect(request).toHaveBeenLastCalledWith({ method: "analysis.cancel" });
});
it("accepts the full 256-row catalog", async () => {
  const real = bridge();
  const request = vi.fn(async (r: AnalysisRequest) => {
    const reply = await real(r);
    return reply.method === "analysis.catalog"
      ? {
          ...reply,
          recordings: Array.from({ length: 256 }, (_, i) => ({
            ...reply.recordings[0],
            id: i.toString(16).padStart(64, "0"),
          })),
        }
      : reply;
  });
  const c = new AnalysisController({ request });
  c.load();
  await waitFor(() => expect(c.snapshot().rows).toHaveLength(256));
  c.dispose();
});

it("limits repeated Busy retries to 500ms and cancels without marking the file unreadable", async () => {
  vi.useFakeTimers();
  const real = bridge();
  let attempts = 0;
  const request = vi.fn(async (r: AnalysisRequest) => {
    if (r.method === "analysis.inspect") {
      attempts++;
      throw new HostFailure({ kind: "busy" });
    }
    return real(r);
  });
  const controller = new AnalysisController({ request });
  controller.load();
  await vi.advanceTimersByTimeAsync(0);
  controller.visibleRow("1".padStart(64, "0"), true);
  await vi.advanceTimersByTimeAsync(0);
  expect(attempts).toBe(1);
  for (const expected of [2, 3]) {
    await vi.advanceTimersByTimeAsync(499);
    expect(attempts).toBe(expected - 1);
    await vi.advanceTimersByTimeAsync(1);
    expect(attempts).toBe(expected);
  }
  expect(controller.snapshot().rowErrors).toEqual({});
  controller.dispose();
  await vi.advanceTimersByTimeAsync(10_000);
  expect(attempts).toBe(3);
  expect(request).toHaveBeenLastCalledWith({ method: "analysis.cancel" });
});

it("announces unavailability only after the first status query fails", async () => {
  const base = bridge("status-unavailable");
  let finish: () => void = () => {};
  const request = vi.fn(async (input: AnalysisRequest) => {
    if (input.method === "analysis.status")
      await new Promise<void>((resolve) => {
        finish = resolve;
      });
    return base(input);
  });
  mount(request);
  await waitFor(() =>
    expect(request).toHaveBeenCalledWith(
      { method: "analysis.status" },
      undefined,
      expect.any(AbortSignal),
    ),
  );
  expect(screen.queryByText(statusText.unavailable)).toBeNull();
  await act(async () => finish());
  expect(await screen.findByText(statusText.unavailable)).toBeTruthy();
});

it.each([
  ["quotaUnmet", "No se pudo cumplir el límite de espacio"],
  ["pruneIncomplete", statusText.pruneIncompleteHelp],
] as const)("explains the actual %s recording problem", async (cause, copy) => {
  const base = bridge("status-degraded");
  mount(
    vi.fn(async (input: AnalysisRequest) => {
      const reply = await base(input);
      return reply.method === "analysis.status" && reply.status
        ? { ...reply, status: { ...reply.status, cause } }
        : reply;
    }),
  );
  expect(await screen.findByText(copy)).toBeTruthy();
  expect(screen.queryByText(statusText.degraded)).toBeNull();
  expect(screen.queryByText(statusText.limitHelp)).toBeNull();
});

it.each([
  [0, /^Empezó a las 11:40\./],
  [1, /^Empezó el 16 nov 2026, 11:40\./],
] as const)(
  "labels the recording start relative to the current day (%s)",
  async (days, copy) => {
    const base = bridge("status-recording");
    mount(
      vi.fn(async (input: AnalysisRequest) => {
        const reply = await base(input);
        return reply.method === "analysis.status" && reply.status
          ? {
              ...reply,
              status: {
                ...reply.status,
                startedAtMs: reply.status.startedAtMs - days * 86400000,
              },
            }
          : reply;
      }),
    );
    await toList();
    expect(await screen.findByText(copy)).toBeTruthy();
  },
);

it("shows the deletion notice again only when a new batch arrives", async () => {
  const catalog = bridge();
  const pruning = bridge("status-limit");
  let batch = 0;
  const request = vi.fn(async (input: AnalysisRequest) => {
    const reply = await (input.method === "analysis.status"
      ? pruning
      : catalog)(input);
    return reply.method === "analysis.status" && reply.status
      ? {
          ...reply,
          status: {
            ...reply.status,
            lastPrune: {
              ...reply.status.lastPrune,
              atMs: reply.status.lastPrune.atMs + batch,
            },
          },
        }
      : reply;
  });
  const title = statusText.pruneTitle(3);
  mount(request);
  await toList();
  await userEvent.click(
    await screen.findByRole("button", { name: statusText.acknowledge }),
  );
  expect(screen.queryByText(title)).toBeNull();
  const reads = () =>
    request.mock.calls.filter(([input]) => input.method === "analysis.status")
      .length;
  const reload = async () => {
    const before = reads();
    const row = (
      await screen.findAllByRole("button", { name: /Circuito sin identificar/ })
    )[1];
    await userEvent.click(row);
    await screen.findByRole("button", { name: "Ver datos" });
    await toList();
    await waitFor(() => expect(reads()).toBeGreaterThan(before));
  };
  await reload();
  expect(screen.queryByText(title)).toBeNull();
  batch = 1;
  await reload();
  expect(await screen.findByText(title)).toBeTruthy();
});
it("lists what was deleted when asked, with focus on it", async () => {
  mount(bridge("status-limit"));
  await toList();
  await userEvent.click(
    await screen.findByRole("button", { name: statusText.seePrune }),
  );
  const list = await screen.findByText(/3 grabaciones para dejar sitio/);
  expect(document.activeElement).toBe(list);
});

it("updates the live title in place, pauses in the background and stops on exit", async () => {
  vi.useFakeTimers();
  const hidden = vi.spyOn(document, "hidden", "get").mockReturnValue(true);
  const base = bridge("status-recording");
  let reads = 0;
  let defer = false;
  let signal: AbortSignal | undefined;
  let resolveLast: (() => void) | undefined;
  const request = vi.fn(
    async (
      input: AnalysisRequest,
      _onSent?: () => void,
      abort?: AbortSignal,
    ) => {
      const reply = await base(input);
      if (reply.method !== "analysis.status") return reply;
      reads++;
      signal = abort;
      if (defer)
        await new Promise<void>((resolve) => {
          resolveLast = resolve;
        });
      return reads === 1 ? { ...reply, status: null } : reply;
    },
  );
  const tick = (ms: number) => act(() => vi.advanceTimersByTimeAsync(ms));
  const show = (visible: boolean) =>
    act(() => {
      hidden.mockReturnValue(!visible);
      document.dispatchEvent(new Event("visibilitychange"));
    });
  let receive: ((message: HostToUi) => void) | undefined;
  const unsubscribe = vi.fn();
  const { unmount } = mount(
    request,
    true,
    true,
    undefined,
    "UTC",
    (listener) => {
      receive = listener;
      return unsubscribe;
    },
  );
  await tick(24_000);
  expect(reads).toBe(0);
  show(true);
  await tick(0);
  expect(reads).toBe(1);
  const live = screen.getByText(statusText.idle).closest('[role="status"]');
  if (!live) throw Error("Missing live recording title");
  expect(live.textContent).toBe(statusText.idle);
  await tick(12_000);
  expect(live.textContent).toBe(statusText.recording);
  expect(
    request.mock.calls.filter(([input]) => input.method === "analysis.catalog"),
  ).toHaveLength(1);
  const changes: MutationRecord[] = [];
  const observer = new MutationObserver((records) => changes.push(...records));
  observer.observe(live, {
    subtree: true,
    childList: true,
    characterData: true,
  });
  await tick(12_000);
  expect(reads).toBe(3);
  expect(changes).toEqual([]);
  observer.disconnect();
  show(false);
  await tick(36_000);
  expect(reads).toBe(3);
  defer = true;
  show(true);
  await tick(0);
  expect(reads).toBe(4);
  act(() => receive?.({ kind: "closeRequested", reason: "window" }));
  expect(signal?.aborted).toBe(true);
  unmount();
  expect(unsubscribe).toHaveBeenCalledOnce();
  resolveLast?.();
  await tick(36_000);
  expect(reads).toBe(4);
});

it("turns recording off from the list", async () => {
  const update = vi.fn();
  vi.spyOn(host, "useHost").mockReturnValue({
    client: { request: bridge() } as unknown as Client,
  });
  vi.spyOn(settings, "useSettings").mockReturnValue({
    view: { general: { grabacion: true }, protected: false },
    update,
  } as unknown as ReturnType<typeof settings.useSettings>);
  const cache = new QueryClient();
  cache.setQueryData(host.coreKey, { ...host.offline, access });
  render(
    <QueryClientProvider client={cache}>
      <UiProvider>
        <TooltipProvider>
          <SectionChromeProvider>
            <SectionTabsSlot />
            <Analysis clock={() => analysisQaNow} timeZone="UTC" />
          </SectionChromeProvider>
        </TooltipProvider>
      </UiProvider>
    </QueryClientProvider>,
  );
  await toList();
  await userEvent.click(
    screen.getByRole("switch", { name: "Grabar mis vueltas" }),
  );
  expect(update).toHaveBeenCalledWith({ field: "grabacion", value: false });
});

function sharedCache() {
  const cache = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  cache.setQueryData(host.coreKey, { ...host.offline, access });
  return cache;
}
it("al volver enseña las grabaciones al momento y no pisa lo leído (#3049)", async () => {
  const request = bridge();
  const cache = sharedCache();
  const first = mount(request, true, true, undefined, "UTC", undefined, cache);
  await toList();
  await screen.findAllByText("Coche sin identificar");
  await userEvent.type(screen.getByRole("searchbox"), "coche");
  first.unmount();
  const silent = vi.fn(() => new Promise<never>(() => {}));
  mount(silent, true, true, undefined, "UTC", undefined, cache);
  expect(screen.getAllByText("Coche sin identificar")).toHaveLength(10);
  expect(screen.getByRole<HTMLInputElement>("searchbox").value).toBe("coche");
  expect(screen.queryByText("Leyendo las grabaciones…")).toBeNull();
});
it("busca en las grabaciones que no se han pintado y dice que sigue leyendo (#3049)", async () => {
  const real = bridge();
  let release: () => void = () => {};
  const gate = new Promise<void>((resolve) => {
    release = resolve;
  });
  const request = vi.fn(async (r: AnalysisRequest) => {
    if (r.method === "analysis.inspect") await gate;
    return real(r);
  });
  mount(request);
  await toList();
  await screen.findAllByText("Coche sin identificar");
  // Nada se ha visto en pantalla: ninguna se ha leído todavía.
  await userEvent.type(screen.getByRole("searchbox"), "≈no-existe");
  expect(screen.getByText(/Sigue leyendo: faltan/)).toBeTruthy();
  expect(
    screen.queryByText("Ninguna grabación coincide con la búsqueda"),
  ).toBeNull();
  release();
  await screen.findByText("Ninguna grabación coincide con la búsqueda");
  expect(
    request.mock.calls.filter(([r]) => r.method === "analysis.inspect").length,
  ).toBeGreaterThan(1);
});
it("con más de 100 grabaciones solo dibuja las que se ven (#3049)", async () => {
  const real = bridge();
  mount(
    vi.fn(async (r: AnalysisRequest) => {
      const reply = await real(r);
      if (reply.method !== "analysis.catalog") return reply;
      const one = reply.recordings[0] as (typeof reply.recordings)[number];
      return {
        ...reply,
        recordings: Array.from({ length: 300 }, (_, index) => ({
          ...one,
          id: `r${index}`,
          recording: false,
          startedAtMs: one.startedAtMs - index * 86_400_000,
        })),
      };
    }),
  );
  await toList();
  await screen.findByRole("heading", { name: /300/ });
  const drawn = screen.getAllByRole("row").length;
  expect(drawn).toBeGreaterThan(1);
  expect(drawn).toBeLessThan(100);
  // Anchos fijos: si no, las columnas bailan al desplazar (visto en Chromium).
  expect(screen.getByRole("table").classList.contains("h-an-long")).toBe(true);
});
