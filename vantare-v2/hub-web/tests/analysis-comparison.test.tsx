// @vitest-environment jsdom
import { setImmediate as nextTurn } from "node:timers/promises";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  act,
  cleanup,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { CSSProperties } from "react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type {
  AnalysisReply,
  AnalysisRequest,
} from "../src/contract/generated/analysis";
import type { HostToUi, Reply } from "../src/contract/generated/contract";
import { analysisQaNow } from "../src/mock/analysis-scenes";
import { createMockHost } from "../src/mock/host";
import { AnalysisController } from "../src/renderer/app/AnalysisController";
import {
  commonRanges,
  comparable,
} from "../src/renderer/app/analysis-comparison";
import * as host from "../src/renderer/app/Host";
import {
  SectionChromeProvider,
  SectionTabsSlot,
} from "../src/renderer/app/SectionChrome";
import * as settings from "../src/renderer/app/SettingsState";
import { UiProvider } from "../src/renderer/app/UiState";
import { type Client, HostFailure } from "../src/renderer/bridge/client";
import { analysisText as at } from "../src/renderer/i18n/analysis.es";
import { comparisonText as t } from "../src/renderer/i18n/comparison.es";
import Analysis from "../src/renderer/screens/analysis/entry";
import { Comparison } from "../src/renderer/ui/analysis/Comparison";
import {
  ComparisonPlot,
  tracePath,
} from "../src/renderer/ui/analysis/ComparisonPlot";
import { TooltipProvider } from "../src/renderer/ui/Layers";
import { controlledAnalysisHost } from "./analysis-controlled-host";

function bridge(scene = "compare") {
  let id = 0;
  const pending = new Map<
    number,
    { resolve: (r: Reply) => void; reject: (e: unknown) => void }
  >();
  const settle = (r: HostToUi) => {
    if (r.kind === "response") pending.get(r.id)?.resolve(r.result);
    if (r.kind === "failure")
      pending.get(r.id)?.reject(new HostFailure(r.error));
    if (r.kind === "response" || r.kind === "failure") pending.delete(r.id);
  };
  const mock = createMockHost(
    `analysis-qa-${scene}`,
    settle,
    () => analysisQaNow,
  );
  return vi.fn(
    (request: AnalysisRequest): Promise<Reply> =>
      new Promise((resolve, reject) => {
        const requestId = ++id;
        pending.set(requestId, { resolve, reject });
        const response = mock({ kind: "request", id: requestId, request });
        if (response) settle(response);
      }),
  );
}
function mount(request = bridge()) {
  vi.spyOn(host, "useHost").mockReturnValue({
    client: { request } as unknown as Client,
  });
  vi.spyOn(settings, "useSettings").mockReturnValue({
    view: { general: { grabacion: true } },
  } as ReturnType<typeof settings.useSettings>);
  const cache = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  cache.setQueryData(host.coreKey, {
    ...host.offline,
    access: {
      ...host.offline.access,
      verified: true,
      blocked: false,
      analysis: true,
    },
  });
  return render(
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
  vi.useRealTimers();
});
async function open() {
  // La pantalla abre sola la grabación más nueva y la compara.
  await screen.findByRole("button", { name: "Ver datos" });
}
const choice = (side: string, lap: number) =>
  screen.getByRole("button", { name: t.select(side, lap) });
const compared = (request: ReturnType<typeof bridge>) =>
  request.mock.calls.filter(([r]) => r.method === "analysis.compare");
it("opens with the second best against the best already compared", async () => {
  const request = bridge();
  mount(request);
  await screen.findByRole("img", { name: t.speed });
  expect(compared(request)).toHaveLength(1);
  const first = compared(request)[0][0];
  // Vuelta 9 (la segunda) como A y vuelta 7 (la mejor) como B.
  expect(first).toMatchObject({ a: 8, b: 6 });
});
it("selects exclusive A/B, allows sealed gaps and offers no choice on incomplete laps", async () => {
  const request = bridge();
  mount(request);
  await open();
  await screen.findByRole("img", { name: t.speed });
  expect(screen.queryByRole("button", { name: t.select(t.a, 1) })).toBeNull();
  await userEvent.click(choice(t.a, 9));
  await userEvent.click(choice(t.b, 7));
  await userEvent.click(choice(t.a, 7));
  expect(choice(t.b, 9).getAttribute("aria-pressed")).toBe("true");
  await userEvent.click(choice(t.a, 5));
  expect(choice(t.a, 5).getAttribute("aria-pressed")).toBe("true");
  await waitFor(() =>
    expect(compared(request).at(-1)?.[0]).toMatchObject({ a: 4, b: 8 }),
  );
  await waitFor(() =>
    expect(screen.getAllByText(t.noDelta).length).toBeGreaterThan(0),
  );
  const paths = screen
    .getByRole("img", { name: t.speed })
    .querySelectorAll("path.v-an-trace-line");
  expect(paths[0].classList.contains("v-an-series-a")).toBe(true);
  expect(paths[1].classList.contains("v-an-series-b")).toBe(true);
  expect(paths[0].getAttribute("d")?.match(/M/g)).toHaveLength(2);
  expect(
    document.querySelector(".v-an-values-table")?.hasAttribute("open"),
  ).toBe(false);
});
it("compares and exchanges laps using native keyboard controls and individual elapsed axes", async () => {
  const request = bridge();
  mount(request);
  await open();
  const svg = await screen.findByRole("img", { name: t.speed });
  const before = svg.querySelector("path.v-an-series-b")?.getAttribute("d");
  await userEvent.click(screen.getByRole("button", { name: t.time }));
  expect(svg.querySelector("path.v-an-series-b")?.getAttribute("d")).not.toBe(
    before,
  );
  await userEvent.click(screen.getByRole("button", { name: t.swap }));
  await waitFor(() => expect(compared(request)).toHaveLength(2));
  expect(compared(request).at(-1)?.[0]).toMatchObject({ a: 6, b: 8 });
  choice(t.a, 9).focus();
  await userEvent.keyboard("{Enter}");
  await waitFor(() =>
    expect(compared(request).at(-1)?.[0]).toMatchObject({ a: 8 }),
  );
  choice(t.a, 5).focus();
  await userEvent.keyboard(" ");
  await waitFor(() =>
    expect(compared(request).at(-1)?.[0]).toMatchObject({ a: 4 }),
  );
});
it("says an incomparable pair cannot be compared and leaves the list to choose another", async () => {
  const request = bridge("compare-error");
  mount(request);
  await open();
  expect(
    await screen.findByRole("heading", { name: t.incomparable }),
  ).toBeTruthy();
  const before = compared(request).length;
  await userEvent.click(choice(t.a, 9));
  await waitFor(() => expect(compared(request).length).toBeGreaterThan(before));
});
it.each([
  ["compare-timeout", t.timeout],
  ["compare-cancelled", t.cancelled],
])(
  "renders approved %s and retries invalid sessions with the same pair on a new token",
  async (scene, title) => {
    const request = bridge(scene);
    mount(request);
    await open();
    expect(await screen.findByRole("heading", { name: title })).toBeTruthy();
    const first = compared(request)[0][0];
    await userEvent.click(screen.getByRole("button", { name: t.reopen }));
    await screen.findByRole("img", { name: t.speed });
    const calls = compared(request).map(([r]) => r);
    expect(calls).toHaveLength(2);
    expect(calls[1]).toMatchObject({
      a: first?.method === "analysis.compare" ? first.a : -1,
      b: first?.method === "analysis.compare" ? first.b : -1,
    });
    expect((calls[1] as { session: string }).session).not.toBe(
      (calls[0] as { session: string }).session,
    );
  },
);
it("keeps the old result while changing a pending pair, cancels and reopens silently", async () => {
  const request = bridge("compare-loading");
  mount(request);
  await open();
  await screen.findByRole("img", { name: t.speed });
  await userEvent.click(screen.getByRole("button", { name: t.swap }));
  await screen.findByRole("status", { name: t.updating });
  await userEvent.click(screen.getByRole("button", { name: t.swap }));
  await waitFor(() =>
    expect(
      request.mock.calls.filter(([r]) => r.method === "analysis.open"),
    ).toHaveLength(2),
  );
  expect(screen.queryByRole("heading", { name: t.cancelled })).toBeNull();
  expect(document.querySelector(".h-an-traces[data-updating]")).toBeTruthy();
  const calls = request.mock.calls
    .map(([r]) => r)
    .filter((r) => r.method === "analysis.compare");
  await waitFor(() =>
    expect(
      request.mock.calls.filter(([r]) => r.method === "analysis.compare"),
    ).toHaveLength(3),
  );
  const fresh = request.mock.calls
    .map(([r]) => r)
    .filter((r) => r.method === "analysis.compare")
    .at(-1);
  expect(fresh?.session).not.toBe(calls[0].session);
  await userEvent.click(screen.getByRole("button", { name: "Cancelar" }));
  expect(
    await screen.findByRole("heading", { name: t.cancelled }),
  ).toBeTruthy();
});
it("retries Busy with a wait on one reader lane and cancels on unmount", async () => {
  vi.useFakeTimers();
  const real = bridge();
  let busy = true;
  const request = vi.fn((r: AnalysisRequest) =>
    r.method === "analysis.compare" && busy
      ? Promise.reject(new HostFailure({ kind: "busy" }))
      : real(r),
  );
  const ui = mount(request);
  const attempts = () =>
    request.mock.calls.filter(([r]) => r.method === "analysis.compare").length;
  for (let i = 0; i < 10 && !attempts(); i++)
    await act(() => vi.advanceTimersByTimeAsync(0));
  expect(attempts()).toBe(1);
  await act(() => vi.advanceTimersByTimeAsync(499));
  expect(attempts()).toBe(1);
  busy = false;
  await act(() => vi.advanceTimersByTimeAsync(1));
  expect(attempts()).toBe(2);
  ui.unmount();
  expect(request).toHaveBeenLastCalledWith({ method: "analysis.cancel" });
});
it("asks for another lap when there are fewer than two timed laps", async () => {
  const real = bridge();
  const short = vi.fn(async (r: AnalysisRequest) => {
    const result = await real(r);
    return result.method === "analysis.open"
      ? { ...result, laps: result.laps.slice(0, 2) }
      : result;
  });
  mount(short);
  await open();
  expect(
    await screen.findByRole("heading", { level: 1, name: at.needTwo }),
  ).toBeTruthy();
  expect(short.mock.calls.some(([r]) => r.method === "analysis.compare")).toBe(
    false,
  );
});
it("never bridges segments or missing elapsed; subtracts overlapping gaps without changing u64 strings", async () => {
  const points = [
    { distance: 0, elapsed: 0, value: 1, segment: 0 },
    { distance: 10, elapsed: null, value: 2, segment: 0 },
    { distance: 20, elapsed: 3, value: 4, segment: 1 },
    { distance: 30, elapsed: 4, value: 5, segment: 1 },
  ];
  expect(
    tracePath(
      points,
      { time: false, range: [0, 30], distance: [0, 30] },
      (n) => n,
    ).match(/M/g),
  ).toHaveLength(2);
  expect(
    tracePath(
      points,
      { time: true, range: [0, 4], distance: [0, 30] },
      (n) => n,
    ).match(/M/g),
  ).toHaveLength(2);
  const request = bridge();
  const c = new AnalysisController({ request });
  c.load();
  await waitFor(() => expect(c.snapshot().loading).toBe(false));
  c.open(c.snapshot().rows[1]);
  await waitFor(() => expect(c.snapshot().opened).toBeTruthy());
  const opened = c.snapshot().opened;
  expect(opened?.watermark).toBe("18446744073709551615");
  if (!opened) throw Error("missing opened recording");
  expect(comparable(opened.laps[4])).toBe(true);
  expect(comparable(opened.laps[0])).toBe(false);
  expect(comparable(opened.laps[13])).toBe(false);
  expect(
    commonRanges({
      distanceRange: [0, 5000],
      gaps: { a: [{ from: 1000, to: 2000 }], b: [{ from: 1500, to: 3000 }] },
    } as Extract<AnalysisReply, { method: "analysis.compare" }> & {
      a: number;
      b: number;
    }),
  ).toEqual([
    [0, 1000],
    [3000, 5000],
  ]);
  c.compare();
  await waitFor(() => expect(c.snapshot().comparison).toBeTruthy());
  const data = c.snapshot().comparison;
  if (!data) throw Error("missing comparison");
  const axis = {
    time: false,
    gaps: [],
    range: [0, 30] as [number, number],
    distance: [0, 30] as [number, number],
  };
  const plot = render(
    <ComparisonPlot
      data={{
        ...data,
        delta: points.map((p, i) => ({ ...p, segment: i === 1 ? 1 : 0 })),
      }}
      signal="delta"
      axis={axis}
    />,
  );
  expect(plot.container.querySelector(".v-an-delta-area")).toBeNull();
  plot.rerender(
    <ComparisonPlot
      data={{ ...data, delta: points.map((p) => ({ ...p, segment: 0 })) }}
      signal="delta"
      axis={{ ...axis, time: true, range: [0, 4] }}
    />,
  );
  expect(plot.container.querySelector(".v-an-delta-area")).toBeNull();
  c.dispose();
});
it("cuts the delta line where the distance goes back, without shading it as a gap", () => {
  // La proyección marca el retroceso de distancia con un segmento nuevo, así
  // que la gráfica parte la línea en ese punto (no hay zigzag) y no la sombrea
  // como un hueco de grabación.
  const axis = {
    time: false,
    range: [0, 40] as [number, number],
    distance: [0, 40] as [number, number],
  };
  const point = (distance: number, value: number, segment: number) => ({
    distance,
    elapsed: distance / 10,
    value,
    segment,
  });
  const retreat = [
    point(0, 0, 0),
    point(10, 1, 0),
    point(20, 2, 0),
    point(15, 3, 1),
    point(25, 4, 1),
  ];
  const path = tracePath(retreat, axis, (n) => n);
  expect(path.match(/M/g)).toHaveLength(2);
  expect(path).toContain("M325.00,3.00");
  expect(path).not.toContain("L325.00,3.00");
  const monotone = retreat.map((p) => ({ ...p, segment: 0 }));
  expect(tracePath(monotone, axis, (n) => n).match(/M/g)).toHaveLength(1);
});
it("keeps the chosen pair while loading and never shows the previous result for a failed pair", async () => {
  const c = new AnalysisController({ request: bridge() });
  c.load();
  await waitFor(() => expect(c.snapshot().loading).toBe(false));
  c.open(c.snapshot().rows[1]);
  await waitFor(() => expect(c.snapshot().opened).toBeTruthy());
  const view = (state: ReturnType<typeof c.snapshot>) => (
    <TooltipProvider>
      <Comparison state={state} updates={() => {}} timeZone="UTC" />
    </TooltipProvider>
  );
  const ui = render(
    view({ ...c.snapshot(), pair: { a: 8, b: 6 }, comparing: true }),
  );
  const pressed = (side: string, lap: number) =>
    screen
      .getByRole("button", { name: t.select(side, lap) })
      .getAttribute("aria-pressed");
  expect(pressed(t.a, 9)).toBe("true");
  expect(pressed(t.b, 7)).toBe("true");
  expect(
    screen.getByRole("heading", { level: 1, name: t.loading }),
  ).toBeTruthy();
  c.compare();
  await waitFor(() => expect(c.snapshot().comparison).toBeTruthy());
  ui.rerender(
    view({
      ...c.snapshot(),
      pair: { a: 6, b: 8 },
      compareError: "analysisTimeout",
      comparing: false,
    }),
  );
  expect(pressed(t.a, 7)).toBe("true");
  expect(pressed(t.b, 9)).toBe("true");
  expect(
    screen.getByRole("heading", { level: 1, name: t.noHeadline }),
  ).toBeTruthy();
  expect(screen.queryByRole("img", { name: t.speed })).toBeNull();
  expect(screen.queryByRole("button", { name: /km.*s$/ })).toBeNull();
  c.dispose();
});
it("waits for both the abandoned reader and cancel acknowledgement before reopening, ignoring a late result", async () => {
  const real = bridge();
  let release: ((value: Reply) => void) | undefined;
  let old: Reply | undefined;
  let count = 0;
  const request = vi.fn(async (r: AnalysisRequest): Promise<Reply> => {
    if (r.method === "analysis.compare" && ++count === 2) {
      old = await real(r);
      return new Promise((done) => {
        release = done;
      });
    }
    return real(r);
  });
  const c = new AnalysisController({ request });
  c.load();
  await waitFor(() => expect(c.snapshot().loading).toBe(false));
  c.open(c.snapshot().rows[1]);
  await waitFor(() => expect(c.snapshot().opened).toBeTruthy());
  c.compare();
  await waitFor(() => expect(c.snapshot().comparison).toBeTruthy());
  c.select("a", 8);
  await waitFor(() => expect(release).toBeDefined());
  c.select("a", 7);
  await waitFor(() =>
    expect(
      request.mock.calls.filter(([r]) => r.method === "analysis.cancel"),
    ).toHaveLength(3),
  );
  expect(
    request.mock.calls.filter(([r]) => r.method === "analysis.open"),
  ).toHaveLength(1);
  expect(count).toBe(2);
  if (!release || !old) throw Error("missing pending comparison");
  release(old);
  await waitFor(() => expect(c.snapshot().comparing).toBe(false));
  expect(c.snapshot().comparison).toMatchObject({ a: 7, b: 6 });
  const sessions = request.mock.calls
    .map(([r]) => r)
    .filter((r) => r.method === "analysis.compare")
    .map((r) => r.session);
  expect(sessions[2]).not.toBe(sessions[1]);
  c.dispose();
});

it("exposes every trace value to keyboard and table, centers a 250 m window and resets the whole lap", async () => {
  mount();
  await open();
  const slider = await screen.findByRole("slider", { name: t.cursor });
  expect(slider.getAttribute("aria-valuetext")).toContain("Velocidad A");
  expect(slider.getAttribute("aria-valuetext")).toContain("Freno B");
  slider.focus();
  await userEvent.keyboard("{ArrowRight}");
  expect(
    slider.getAttribute("aria-valuenow") ?? slider.getAttribute("value"),
  ).toBe("1");
  await userEvent.keyboard("{ArrowLeft}");
  expect((slider as HTMLInputElement).value).toBe("0");
  expect(document.activeElement).toBe(slider);
  await userEvent.keyboard("{Escape}");
  expect(slider.parentElement?.hasAttribute("data-cursor-dismissed")).toBe(
    true,
  );
  await userEvent.keyboard("{ArrowRight}");
  expect(slider.parentElement?.hasAttribute("data-cursor-dismissed")).toBe(
    false,
  );
  const choices = within(
    screen.getByRole("region", { name: t.changes }),
  ).getAllByRole("button");
  expect(choices.length).toBeGreaterThanOrEqual(3);
  for (const item of choices) expect(item.textContent).toMatch(/km.*s$/);
  await userEvent.click(choices[0]);
  const from = Number(slider.getAttribute("min"));
  expect(Number(slider.getAttribute("max")) - from).toBe(250);
  await userEvent.click(
    document.querySelector(".v-an-values-table summary") as HTMLElement,
  );
  const table = screen.getByRole("table", { name: t.table });
  expect(within(table).getAllByRole("columnheader")).toHaveLength(8);
  expect(
    within(table)
      .getAllByRole("rowheader")
      .map((cell) => cell.textContent),
  ).toEqual(["0 m", "1 000 m", "2 000 m", "3 000 m", "4 000 m", "5 000 m"]);
  await userEvent.click(screen.getByRole("button", { name: t.whole }));
  expect(slider.getAttribute("min")).toBe("0");
  expect(slider.getAttribute("max")).toBe("5000");
});
it.each([
  [0, 5000, true],
  [1000, 5000, false],
] as const)(
  "retains zoom only when contained in the new result %s–%s",
  async (from, to, kept) => {
    const real = bridge();
    let release: ((r: Reply) => void) | undefined;
    let result: Reply | undefined;
    let count = 0;
    const request = vi.fn(async (r: AnalysisRequest): Promise<Reply> => {
      const reply = await real(r);
      if (
        r.method === "analysis.compare" &&
        ++count === 2 &&
        reply.method === "analysis.compare"
      ) {
        result = { ...reply, distanceRange: [from, to] };
        return new Promise((done) => {
          release = done;
        });
      }
      return reply;
    });
    const c = new AnalysisController({ request });
    c.load();
    await waitFor(() => expect(c.snapshot().loading).toBe(false));
    c.open(c.snapshot().rows[1]);
    await waitFor(() => expect(c.snapshot().opened).toBeTruthy());
    c.compare();
    await waitFor(() => expect(c.snapshot().comparison).toBeTruthy());
    c.zoom([250, 500]);
    const old = c.snapshot().comparison;
    c.select("a", 8);
    await waitFor(() => expect(release).toBeDefined());
    expect(c.snapshot().comparison).toBe(old);
    expect(c.snapshot().zoom).toEqual([250, 500]);
    expect(c.snapshot().comparing).toBe(true);
    if (!release || !result) throw Error("missing pending result");
    release(result);
    await waitFor(() => expect(c.snapshot().comparing).toBe(false));
    expect(c.snapshot().zoom).toEqual(kept ? [250, 500] : undefined);
    expect(c.snapshot().comparison?.distanceRange).toEqual([from, to]);
    c.dispose();
  },
);

it("exposes gap coordinates and dash meanings outside SVG, with native keyboard table order", async () => {
  mount();
  await open();
  await userEvent.click(screen.getByRole("button", { name: t.select(t.a, 5) }));
  const slider = await screen.findByRole("slider", { name: t.cursor });
  expect(
    await screen.findByText("Sin datos entre 2 323 m y 2 520 m en A"),
  ).toBeTruthy();
  slider.focus();
  await userEvent.tab();
  const summary = document.querySelector(".v-an-values-table summary");
  expect(document.activeElement).toBe(summary);
  await userEvent.click(summary as HTMLElement);
  await userEvent.tab();
  const region = screen.getByRole("region", { name: t.table });
  expect(document.activeElement).toBe(region);
  const description = document.getElementById(
    region.getAttribute("aria-describedby") ?? "",
  );
  expect(description?.textContent).toContain(
    "Sin datos entre 2 323 m y 2 520 m en A",
  );
  const table = screen.getByRole("table", { name: t.table });
  expect(
    within(table)
      .getAllByRole("columnheader")
      .every((cell) => cell.getAttribute("scope") === "col"),
  ).toBe(true);
  expect(
    within(table)
      .getAllByRole("rowheader")
      .every((cell) => cell.getAttribute("scope") === "row"),
  ).toBe(true);
  const unavailable = within(table).getAllByRole("cell", { name: t.noData });
  expect(unavailable.length).toBeGreaterThan(0);
  expect(unavailable.every((cell) => cell.textContent === "—")).toBe(true);
});
it("does not traverse trace points when the shared cursor moves; data and zoom still rebuild the paths", async () => {
  const c = new AnalysisController({ request: bridge() });
  c.load();
  await waitFor(() => expect(c.snapshot().loading).toBe(false));
  c.open(c.snapshot().rows[1]);
  await waitFor(() => expect(c.snapshot().opened).toBeTruthy());
  c.compare();
  await waitFor(() => expect(c.snapshot().comparison).toBeTruthy());
  const original = c.snapshot().comparison;
  if (!original) throw Error("Missing comparison");
  let reads = 0;
  const watched = original.speed.a.map((p) => ({
    ...p,
    get distance() {
      reads++;
      return p.distance;
    },
  }));
  const data = { ...original, speed: { ...original.speed, a: watched } };
  const axis = {
    time: false,
    gaps: [],
    distance: data.distanceRange,
    range: data.distanceRange,
  };
  const plot = render(
    <div style={{ "--cursor-position": "30%" } as CSSProperties}>
      <ComparisonPlot data={data} signal="speed" axis={axis} />
    </div>,
  );
  const before = reads;
  expect(before).toBeGreaterThan(0);
  const path = plot.container
    .querySelector(".v-an-series-a")
    ?.getAttribute("d");
  plot.rerender(
    <div style={{ "--cursor-position": "40%" } as CSSProperties}>
      <ComparisonPlot data={data} signal="speed" axis={axis} />
    </div>,
  );
  expect(reads).toBe(before);
  const zoom = {
    ...axis,
    range: [0, 250] as [number, number],
    distance: [0, 250] as [number, number],
  };
  plot.rerender(
    <div>
      <ComparisonPlot data={data} signal="speed" axis={zoom} />
    </div>,
  );
  expect(reads).toBeGreaterThan(before);
  expect(
    plot.container.querySelector(".v-an-series-a")?.getAttribute("d"),
  ).not.toBe(path);
  const zoomPath = plot.container
    .querySelector(".v-an-series-a")
    ?.getAttribute("d");
  plot.rerender(
    <div>
      <ComparisonPlot
        data={{
          ...data,
          speed: {
            ...data.speed,
            a: watched.map((p) => ({ ...p, value: p.value + 20 })),
          },
        }}
        signal="speed"
        axis={zoom}
      />
    </div>,
  );
  expect(
    plot.container.querySelector(".v-an-series-a")?.getAttribute("d"),
  ).not.toBe(zoomPath);
  c.dispose();
});
it.each(["unmount", "cancel"])(
  "closes the correct valid session after %s with compare delivery still in flight",
  async (action) => {
    const h = controlledAnalysisHost();
    const ui = mount(h.request);
    await open();
    await waitFor(() => expect(h.pending()).toBe(true));
    const session = h.sessions[0];
    expect(session).toBeTruthy();
    if (action === "unmount") ui.unmount();
    else
      await userEvent.click(screen.getByRole("button", { name: "Cancelar" }));
    h.finish();
    // All fixture replies are microtasks: the next event-loop turn drains the reader lane and cancel acknowledgement.
    await nextTurn();
    expect(h.closes()).toEqual([session]);
    expect(h.outstanding.size).toBe(0);
    if (action === "cancel") {
      ui.unmount();
      await nextTurn();
      expect(h.closes()).toEqual([session]);
      expect(h.outstanding.size).toBe(0);
    }
  },
);
it.each(["unmount", "cancel"])(
  "does not close a token invalidated by host cancellation on %s",
  async (action) => {
    const h = controlledAnalysisHost(true);
    const ui = mount(h.request);
    await open();
    await waitFor(() => expect(h.pending()).toBe(true));
    if (action === "unmount") ui.unmount();
    else
      await userEvent.click(screen.getByRole("button", { name: "Cancelar" }));
    await nextTurn();
    expect(h.pending()).toBe(false);
    expect(h.closes()).toEqual([]);
    expect(h.outstanding.size).toBe(0);
    if (action === "cancel") {
      ui.unmount();
      await nextTurn();
      expect(h.closes()).toEqual([]);
      expect(h.outstanding.size).toBe(0);
    }
  },
);
it.each(["analysisCancelled", "analysisTimeout"] as const)(
  "reopens after %s without resending its invalid token",
  async (kind) => {
    const h = controlledAnalysisHost();
    mount(h.request);
    await open();
    await waitFor(() => expect(h.pending()).toBe(true));
    const old = h.sessions[0];
    act(() => h.fail(kind));
    await screen.findByRole("heading", {
      name: kind === "analysisTimeout" ? t.timeout : t.cancelled,
    });
    await userEvent.click(screen.getByRole("button", { name: t.reopen }));
    await waitFor(() => expect(h.sessions).toHaveLength(2));
    expect(h.sessions[1]).not.toBe(old);
    expect(h.closes()).not.toContain(old);
    act(() => h.finish());
    await screen.findByRole("img", { name: t.speed });
    cleanup();
    await nextTurn();
    expect(h.closes()).toEqual([h.sessions[1]]);
    expect(h.outstanding.size).toBe(0);
  },
);
it("never retries close after the host reports an already closed session", async () => {
  const h = controlledAnalysisHost();
  const c = new AnalysisController({ request: h.request });
  c.load();
  await waitFor(() => expect(c.snapshot().loading).toBe(false));
  c.open(c.snapshot().rows[1]);
  await waitFor(() => expect(c.snapshot().opened).toBeTruthy());
  c.compare();
  await waitFor(() => expect(h.pending()).toBe(true));
  const session = h.sessions[0];
  h.closeExternally(session);
  c.dispose();
  h.finish();
  await nextTurn();
  c.dispose();
  await nextTurn();
  expect(h.closes()).toEqual([session]);
  expect(h.outstanding.size).toBe(0);
});
it("an obsolete timeout cannot send a new cancel after another pair was selected", async () => {
  const h = controlledAnalysisHost();
  const c = new AnalysisController({ request: h.request });
  c.load();
  await waitFor(() => expect(c.snapshot().loading).toBe(false));
  c.open(c.snapshot().rows[1]);
  await waitFor(() => expect(c.snapshot().opened).toBeTruthy());
  c.compare();
  await waitFor(() => expect(h.pending()).toBe(true));
  const before = h.cancels();
  h.fail("analysisTimeout");
  // The raw request has classified its rejection; the outer cleanup is the following microtask.
  await Promise.resolve();
  c.select("a", 8);
  await nextTurn();
  expect(h.cancels()).toBe(before + 1);
  expect(h.sessions).toHaveLength(2);
  expect(h.pending()).toBe(true);
  h.finish();
  await nextTurn();
  expect(c.snapshot().comparison?.a).toBe(8);
  c.dispose();
  await nextTurn();
  expect(h.outstanding.size).toBe(0);
});

it("forgets a session the host no longer recognizes before returning to the list", async () => {
  const h = controlledAnalysisHost();
  const c = new AnalysisController({ request: h.request });
  c.load();
  await waitFor(() => expect(c.snapshot().loading).toBe(false));
  c.open(c.snapshot().rows[1]);
  await waitFor(() => expect(c.snapshot().opened).toBeTruthy());
  c.compare();
  await waitFor(() => expect(h.pending()).toBe(true));
  h.fail("analysisNotFound");
  await nextTurn();
  expect(c.snapshot().compareError).toBe("analysisNotFound");
  c.load();
  await waitFor(() => expect(c.snapshot().loading).toBe(false));
  expect(h.closes()).toEqual([]);
  c.dispose();
  await nextTurn();
  expect(h.outstanding.size).toBe(0);
});
it("opens with a sentence that says where you lose, from the worst 250 m", async () => {
  const request = bridge();
  mount(request);
  await open();
  await screen.findByRole("img", { name: t.speed });
  const title = screen.getByRole("heading", { level: 1 }).textContent ?? "";
  expect(title).toMatch(
    /^Pierdes \d+,\d{2} s entre \d+,\d{2} y \d+,\d{2} km$|^No pierdes/,
  );
});
it("keeps A and B when you go to Grabaciones and come back", async () => {
  const request = bridge();
  mount(request);
  await open();
  await screen.findByRole("img", { name: t.speed });
  await userEvent.click(choice(t.a, 5));
  await waitFor(() =>
    expect(compared(request).at(-1)?.[0]).toMatchObject({ a: 4 }),
  );
  await userEvent.click(screen.getByRole("tab", { name: "Grabaciones" }));
  await screen.findByRole("columnheader", { name: at.state });
  await userEvent.click(screen.getByRole("tab", { name: "Vueltas" }));
  await waitFor(() =>
    expect(choice(t.a, 5).getAttribute("aria-pressed")).toBe("true"),
  );
  await waitFor(() =>
    expect(compared(request).at(-1)?.[0]).toMatchObject({ a: 4, b: 6 }),
  );
});
it("changes recording from the header menu and offers the whole list", async () => {
  const request = bridge();
  mount(request);
  await open();
  await userEvent.click(screen.getByRole("button", { name: /18:42|Hoy|Spa/ }));
  const items = await screen.findAllByRole("menuitem");
  await userEvent.click(items[2]);
  await waitFor(() =>
    expect(
      request.mock.calls.filter(([r]) => r.method === "analysis.open"),
    ).toHaveLength(2),
  );
  await userEvent.click(
    await screen.findByRole("button", { name: /Ayer|Hoy|\d/, expanded: false }),
  );
  await userEvent.click(await screen.findByRole("menuitem", { name: at.all }));
  expect(
    screen
      .getByRole("tab", { name: "Grabaciones" })
      .getAttribute("aria-selected"),
  ).toBe("true");
});
