import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
// @vitest-environment jsdom
import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import {
  type Reply,
  roadmapRefreshMs,
  type UpdatesView,
} from "../src/contract/generated/contract";
import { isHostMessage, isUiMessage } from "../src/contract/validation";
import { createMockHost } from "../src/mock/host";
import * as host from "../src/renderer/app/Host";
import { SectionChromeProvider } from "../src/renderer/app/SectionChrome";
import { UiProvider } from "../src/renderer/app/UiState";
import type { Client } from "../src/renderer/bridge/client";
import { pollRoadmap } from "../src/renderer/screens/roadmap/poll";
import { Roadmap } from "../src/renderer/screens/roadmap/Roadmap";
import {
  type NewsProps,
  RoadmapLayout,
} from "../src/renderer/ui/RoadmapLayout";

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});
function publication() {
  const response = createMockHost("roadmap-published")({
    kind: "request",
    id: 1,
    request: { method: "roadmap.cached" },
  });
  if (
    response?.kind !== "response" ||
    response.result.method !== "roadmap.cached"
  )
    throw Error("fixture");
  return response.result.value.publication;
}
it("rejects open parameters and malformed public views", () => {
  expect(
    isUiMessage({
      kind: "request",
      id: 1,
      request: { method: "roadmap.refresh", url: "https://example.com" },
    }),
  ).toBe(false);
  const response = createMockHost("roadmap-published")({
    kind: "request",
    id: 1,
    request: { method: "roadmap.cached" },
  });
  expect(isHostMessage(response)).toBe(true);
  expect(
    isHostMessage({
      kind: "response",
      id: 1,
      result: {
        method: "roadmap.cached",
        value: {
          publication: {
            id: "x",
            publishedAt: "x",
            items: [{ section: "unknown" }],
          },
          stale: false,
        },
      },
    }),
  ).toBe(false);
  expect(
    isHostMessage({
      kind: "response",
      id: 1,
      result: {
        method: "roadmap.cached",
        value: { publication: null, stale: false, token: "no" },
      },
    }),
  ).toBe(false);
});
it("loads cache then refreshes, preserves publication on failure, throttles retry and stops when disposed", async () => {
  vi.useFakeTimers();
  let current = publication();
  let failed = false;
  const initial = current;
  const request = vi
    .fn()
    .mockResolvedValueOnce({
      method: "roadmap.cached",
      value: { publication: current, stale: true },
    })
    .mockRejectedValue(Error("offline"));
  const stop = pollRoadmap(
    { request },
    (value, error) => {
      if (value?.publication) current = value.publication;
      failed = error;
    },
    () => true,
    { lastRefresh: -Infinity },
  );
  await vi.advanceTimersByTimeAsync(0);
  expect(request).toHaveBeenCalledTimes(2);
  expect(failed).toBe(true);
  expect(current).toEqual(initial);
  await vi.advanceTimersByTimeAsync(roadmapRefreshMs - 1);
  expect(request).toHaveBeenCalledTimes(2);
  await vi.advanceTimersByTimeAsync(1);
  expect(request).toHaveBeenCalledTimes(3);
  stop();
  await vi.advanceTimersByTimeAsync(roadmapRefreshMs);
  expect(request).toHaveBeenCalledTimes(3);
});
it("does not overlap requests or dispatch while hidden and ignores a late reply", async () => {
  vi.useFakeTimers();
  let visible = true;
  let resolve: (r: Reply) => void = () => {};
  const request = vi.fn(
    () =>
      new Promise<Reply>((done) => {
        resolve = done;
      }),
  );
  const publish = vi.fn();
  const stop = pollRoadmap({ request }, publish, () => visible, {
    lastRefresh: -Infinity,
  });
  await vi.advanceTimersByTimeAsync(roadmapRefreshMs * 2);
  expect(request).toHaveBeenCalledTimes(1);
  stop();
  resolve({
    method: "roadmap.cached",
    value: { publication: publication(), stale: false },
  });
  await vi.advanceTimersByTimeAsync(0);
  expect(publish).toHaveBeenCalledTimes(1);
  visible = false;
  const stopHidden = pollRoadmap({ request }, publish, () => visible, {
    lastRefresh: -Infinity,
  });
  await vi.advanceTimersByTimeAsync(roadmapRefreshMs);
  expect(request).toHaveBeenCalledTimes(1);
  stopHidden();
});

it("shares the refresh budget across leaving and re-entering the section", async () => {
  vi.useFakeTimers();
  const budget = { lastRefresh: -Infinity };
  const request = vi.fn().mockImplementation(async ({ method }) => ({
    method,
    value: { publication: publication(), stale: false },
  }));
  for (let entry = 0; entry < 5; entry++) {
    const stop = pollRoadmap(
      { request },
      () => {},
      () => true,
      budget,
    );
    await vi.advanceTimersByTimeAsync(0);
    stop();
  }
  expect(
    request.mock.calls.filter(([r]) => r.method === "roadmap.cached"),
  ).toHaveLength(5);
  expect(
    request.mock.calls.filter(([r]) => r.method === "roadmap.refresh"),
  ).toHaveLength(1);
  await vi.advanceTimersByTimeAsync(roadmapRefreshMs);
  const stop = pollRoadmap(
    { request },
    () => {},
    () => true,
    budget,
  );
  await vi.advanceTimersByTimeAsync(0);
  expect(
    request.mock.calls.filter(([r]) => r.method === "roadmap.refresh"),
  ).toHaveLength(2);
  stop();
});
it("accepts an empty publication", () => {
  const empty = { id: "empty", publishedAt: "2026-11-10T00:00:00Z", items: [] };
  expect(
    isHostMessage({
      kind: "response",
      id: 1,
      result: {
        method: "roadmap.cached",
        value: { publication: empty, stale: false },
      },
    }),
  ).toBe(true);
});

const note = (tag: string, title: string) => ({
  schemaVersion: 1,
  tag,
  channel: "testers",
  kind: "Mejora",
  title,
  summary: "",
});
const view: UpdatesView = {
  installation: "installed",
  version: "0.1.0.7-testers.2",
  channel: "testers",
  previous: false,
  beta: null,
  registrationWarning: null,
  restartAvailable: false,
  news: [
    note("v0.1.0.7-testers.2", "Lo de la última"),
    note("v0.1.0.7-testers.2", "Otra de la última"),
    note("v0.1.0.7-testers.1", "Lo anterior"),
  ],
};
function show(props: Partial<NewsProps> = {}) {
  const actions = {
    onRetry: vi.fn(),
    onHistory: vi.fn(),
    onReport: vi.fn(),
  };
  render(
    <RoadmapLayout
      view={view}
      unreadable={false}
      info={null}
      seen={null}
      roadmap={{
        publication: publication() ?? null,
        loading: false,
        failed: false,
      }}
      restart={{ veto: false, failed: false, busy: false, run: vi.fn() }}
      {...actions}
      {...props}
    />,
  );
  return actions;
}
const title = () => screen.getByRole("heading", { level: 1 }).textContent;

it("counts what changed since the last look and lists only that", async () => {
  const actions = show({
    seen: {
      at: Date.parse("2026-01-05T10:00:00"),
      tags: ["v0.1.0.7-testers.1"],
    },
  });
  expect(title()).toBe("2 cambios");
  expect(
    screen.getByText("Desde la última vez que miraste, el 5 de enero."),
  ).toBeTruthy();
  expect(screen.queryByText("Lo anterior")).toBeNull();
  await userEvent.click(
    screen.getByRole("button", { name: "Ver todas las versiones" }),
  );
  expect(actions.onHistory).toHaveBeenCalledOnce();
});
it("says one change in singular", () => {
  show({
    view: { ...view, news: view.news.slice(2) },
    seen: { at: 0, tags: [] },
  });
  expect(title()).toBe("1 cambio");
});
it("is up to date when nothing is new and keeps the last version at hand", () => {
  show({
    seen: {
      at: Date.now(),
      tags: ["v0.1.0.7-testers.1", "v0.1.0.7-testers.2"],
    },
  });
  expect(title()).toBe("Al día");
  expect(screen.getByRole("heading", { name: "Lo último que salió" }));
  expect(screen.getByText("Lo de la última")).toBeTruthy();
});
it("shows what is coming without any dates or finished work", () => {
  const value = publication();
  if (!value) throw Error("fixture");
  const item = (section: string, title: string) => ({
    id: section,
    section,
    title,
    body: "",
    area: null,
    version: "9.9",
    dueDate: "2027-01-01",
  });
  show({
    roadmap: {
      publication: {
        ...value,
        items: [
          item("now", "Ahora"),
          item("later", "Luego"),
          item("done", "Ya"),
        ],
      },
      loading: false,
      failed: false,
    },
  });
  expect(screen.getByText("Ahora")).toBeTruthy();
  expect(screen.getByText("Luego")).toBeTruthy();
  expect(screen.queryByText("Ya")).toBeNull();
  expect(document.body.textContent).not.toMatch(/2027|9\.9/);
});
it("shows each line's text under its title, never the old status text", () => {
  const value = publication();
  if (!value) throw Error("fixture");
  const item = (id: string, title: string, body: string) => ({
    id,
    section: "now",
    title,
    body,
    area: "Área de prueba",
    version: null,
    dueDate: null,
  });
  show({
    roadmap: {
      publication: {
        ...value,
        items: [
          item("a", "Hub nuevo", "Inicio y Ajustes, rehechos."),
          item("b", "Lo de antes", "Estado: En curso"),
        ],
      },
      loading: false,
      failed: false,
    },
  });
  expect(screen.getByText("Inicio y Ajustes, rehechos.")).toBeTruthy();
  expect(screen.getByText("Lo de antes")).toBeTruthy();
  expect(screen.queryByText(/Estado:/)).toBeNull();
  // El área repetía el título; no se enseña.
  expect(screen.queryByText("Área de prueba")).toBeNull();
});
it("says when there is nothing published and offers where to look", async () => {
  const actions = show({
    view: { ...view, news: [] },
    roadmap: { publication: null, loading: false, failed: false },
  });
  expect(title()).toBe("Sin novedades aún");
  expect(screen.getByText("Aún sin publicar.")).toBeTruthy();
  await userEvent.click(screen.getByRole("button", { name: "Contarlo" }));
  expect(actions.onReport).toHaveBeenCalledOnce();
});
it("keeps the saved news when the server does not answer", () => {
  show({
    roadmap: {
      publication: publication() ?? null,
      loading: false,
      failed: true,
    },
  });
  expect(title()).toBe("2 cambios");
  expect(
    screen.getByText("Es lo último que se guardó. Puede haber más."),
  ).toBeTruthy();
  expect(screen.getByText("No se sabe si hay otra")).toBeTruthy();
});
it("offers to retry when nothing could be read", async () => {
  const actions = show({
    view: { ...view, news: [] },
    roadmap: { publication: null, loading: false, failed: true },
  });
  expect(title()).toBe("No se han podido leer");
  await userEvent.click(
    screen.getByRole("button", { name: "Volver a intentarlo" }),
  );
  expect(actions.onRetry).toHaveBeenCalledOnce();
});
it("offers to install the downloaded version", () => {
  show({
    view: {
      ...view,
      restartAvailable: true,
      beta: {
        schema: 1,
        state: "ready",
        message: "",
        version: "0.1.0.8",
        notes: "",
        rejectedVersion: null,
      },
    },
  });
  expect(title()).toBe("Versión lista");
  expect(
    screen.getByRole("button", { name: "Reiniciar e instalar" }),
  ).toBeTruthy();
});
it("remembers on this PC what was looked at", async () => {
  const saved = new Map<string, string>();
  vi.stubGlobal("localStorage", {
    getItem: (key: string) => saved.get(key) ?? null,
    setItem: (key: string, value: string) => saved.set(key, value),
  });
  vi.spyOn(host, "useHost").mockReturnValue({
    client: {
      listen: () => () => {},
      subscribe: () => () => {},
      onCloseVeto: () => () => {},
      request: vi.fn(async ({ method }) =>
        method === "updates.get"
          ? { method, value: view }
          : { method, value: { publication: null, stale: false } },
      ),
    } as unknown as Client,
  });
  const mount = () =>
    render(
      <QueryClientProvider client={new QueryClient()}>
        <UiProvider>
          <SectionChromeProvider>
            <Roadmap />
          </SectionChromeProvider>
        </UiProvider>
      </QueryClientProvider>,
    );
  const first = mount();
  expect(
    await screen.findByRole("heading", { name: "2 cambios" }),
  ).toBeTruthy();
  first.unmount();
  mount();
  expect(await screen.findByRole("heading", { name: "Al día" })).toBeTruthy();
});
