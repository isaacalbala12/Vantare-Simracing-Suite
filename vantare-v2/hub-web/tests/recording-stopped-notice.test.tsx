// @vitest-environment jsdom
import { CSPProvider } from "@base-ui/react/csp-provider";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { afterEach, beforeAll, beforeEach, expect, it, vi } from "vitest";
import {
  type AnalysisRecordingStatus,
  analysisRecordingCauses,
} from "../src/contract/generated/analysis";
import type {
  CoreStatus,
  HostToUi,
  SettingsView,
} from "../src/contract/generated/contract";
import { AccountProvider } from "../src/renderer/app/AccountState";
import {
  coreKey,
  HostProvider,
  settingsKey,
  useHost,
} from "../src/renderer/app/Host";
import { PilotProvider } from "../src/renderer/app/PilotState";
import { RecordingStoppedNotice } from "../src/renderer/app/RecordingStoppedNotice";
import { SettingsProvider } from "../src/renderer/app/SettingsState";
import { Shell } from "../src/renderer/app/Shell";
import { UiProvider } from "../src/renderer/app/UiState";
import type { Client } from "../src/renderer/bridge/client";
import { useNotifications } from "../src/renderer/screens/notifications/NotificationsState";
import { ToastProvider, TooltipProvider } from "../src/renderer/ui/Layers";
import { WindowDialogProvider } from "../src/renderer/ui/WindowDialog";
import { NotificationsProvider } from "./notifications-provider";

// The mock host keeps the whole bridge; only the recording status, and the
// access or preference under test, are decided here.
const host = vi.hoisted(() => ({
  status: null as AnalysisRecordingStatus | null,
  reads: 0,
  access: {} as Partial<CoreStatus["access"]>,
  rights: undefined as CoreStatus["rights"] | undefined,
  analysisBeta: true,
}));
vi.mock("../src/mock/host", async (original) => {
  const actual = await original<typeof import("../src/mock/host")>();
  const patch = (message: HostToUi): HostToUi => {
    const next = structuredClone(message);
    const core =
      next.kind === "event" && next.event.topic === "core"
        ? next.event.value
        : next.kind === "response" && next.result.method === "core.get"
          ? next.result.value
          : undefined;
    if (core) {
      Object.assign(core.access, host.access);
      if (host.rights) core.rights = host.rights;
    }
    if (next.kind === "response" && next.result.method === "settings.get")
      next.result.value.general.analisisBeta = host.analysisBeta;
    return next;
  };
  return {
    ...actual,
    createMockHost: (scene?: string, emit?: (message: HostToUi) => void) => {
      const mock = actual.createMockHost(
        scene,
        emit && ((message) => emit(patch(message))),
      );
      return (value: unknown) => {
        const message = value as {
          kind: string;
          id: number;
          request?: { method: string };
        };
        if (message.request?.method === "analysis.status") {
          host.reads += 1;
          return {
            kind: "response",
            id: message.id,
            result: { method: "analysis.status", status: host.status },
          } satisfies HostToUi;
        }
        const reply = mock(value);
        return reply && patch(reply);
      };
    },
  };
});

const words =
  "La grabación de la última sesión se paró antes de terminar. Lo guardado hasta ahora se conserva.";
const noticeKey = ["analysis", "stoppedRecording"];
const status = (
  state: AnalysisRecordingStatus["state"],
  cause: AnalysisRecordingStatus["cause"],
  startedAtMs = 1_000,
): AnalysisRecordingStatus => ({
  state,
  cause,
  rowId: null,
  startedAtMs,
  durableWatermark: null,
  attempted: null,
  limits: { maxRecordings: 200, maxBytes: 5_000_000_000 },
  lastPrune: { atMs: 500, items: [] },
});

// The client loads the mock host on demand: pay that cold import before any
// test, so no wait below depends on how fast the disk is.
beforeAll(() => import("../src/mock/host"), 120_000);
let caches: QueryClient[] = [];
beforeEach(() => {
  Object.assign(host, {
    status: status("degraded", "writerDown"),
    reads: 0,
    access: {},
    rights: undefined,
    analysisBeta: true,
  });
  localStorage.clear();
  vi.stubGlobal("matchMedia", () => ({
    matches: false,
    addEventListener() {},
    removeEventListener() {},
  }));
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      disconnect() {}
    },
  );
  window.history.replaceState(null, "", "/?escena=analysis-qa-reopen-stopped");
});
afterEach(() => {
  cleanup();
  for (const cache of caches) cache.clear();
  caches = [];
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  window.history.replaceState(null, "", "/");
});
const newCache = () => {
  const cache = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  caches.push(cache);
  return cache;
};

let client: Client | undefined;
let cleanupNotices: string[] = [];
function Probe() {
  client = useHost().client;
  cleanupNotices = useNotifications()
    .records.map((record) => record.dedupeKey)
    .filter((key) => key.startsWith("analysis.prune."));
  return null;
}
/** One opening of the Hub: a new window state over the same storage. */
function openHub() {
  const cache = newCache();
  const view = render(
    <QueryClientProvider client={cache}>
      <HostProvider>
        <ToastProvider>
          <SettingsProvider>
            <NotificationsProvider>
              <main tabIndex={-1}>
                <RecordingStoppedNotice />
              </main>
              <Probe />
            </NotificationsProvider>
          </SettingsProvider>
        </ToastProvider>
      </HostProvider>
    </QueryClientProvider>,
  );
  return { cache, ...view };
}
/** The status answered and React painted what follows from it. */
async function read(cache: QueryClient) {
  await waitFor(() =>
    expect(cache.getQueryState(noticeKey)?.status).toBe("success"),
  );
  await act(async () => {});
}
const notices = () => screen.queryAllByText(words);

it.each(["degraded", "stopped"] as const)(
  "says once, in the approved words, that saving stopped the recording (%s)",
  async (state) => {
    host.status = status(state, "writerDown");
    openHub();
    await screen.findByText(words);
    expect(notices()).toHaveLength(1);
    expect(screen.getByRole("button", { name: "Entendido" })).toBeTruthy();
    expect(host.reads).toBe(1);
  },
);

const silent: [string, AnalysisRecordingStatus | null][] = [
  ["nothing was ever recorded", null],
  ["a new recording is running", status("recording", null, 2_000)],
  // A complete recording, one with losses under load (#2883) and one whose Core
  // died (#2871, seen by the host without a writer) all end without a cause.
  ["it ended without a cause", status("stopped", null)],
  ["it is losing data but saving", status("degraded", null)],
  ["a running recording", status("recording", "writerDown")],
  ...analysisRecordingCauses
    .filter((cause) => cause !== "writerDown")
    .flatMap((cause) =>
      (["stopped", "degraded"] as const).map(
        (state): [string, AnalysisRecordingStatus] => [
          `${state} by ${cause}`,
          status(state, cause),
        ],
      ),
    ),
];
it.each(silent)("says nothing when %s", async (_, value) => {
  host.status = value;
  const { cache } = openHub();
  await read(cache);
  expect(notices()).toHaveLength(0);
  expect(screen.queryByRole("button", { name: "Entendido" })).toBeNull();
});

it("is dismissed for good: the next opening does not repeat that recording", async () => {
  openHub();
  await screen.findByText(words);
  fireEvent.click(screen.getByRole("button", { name: "Entendido" }));
  expect(notices()).toHaveLength(0);
  expect(document.activeElement).toBe(screen.getByRole("main"));
  cleanup();
  const { cache } = openHub();
  await read(cache);
  expect(host.reads).toBe(2);
  expect(notices()).toHaveLength(0);
});

it("speaks again for another recording after one was dismissed", async () => {
  openHub();
  await screen.findByText(words);
  fireEvent.click(screen.getByRole("button", { name: "Entendido" }));
  cleanup();
  host.status = status("stopped", "writerDown", 9_000);
  openHub();
  await screen.findByText(words);
});

it("stays at the next opening while nobody dismisses it", async () => {
  openHub();
  await screen.findByText(words);
  cleanup();
  openHub();
  await screen.findByText(words);
});

it("still shows and can be dismissed when storage fails", async () => {
  const fail = () => {
    throw new Error("storage unavailable");
  };
  const get = vi.spyOn(Storage.prototype, "getItem").mockImplementation(fail);
  const set = vi.spyOn(Storage.prototype, "setItem").mockImplementation(fail);
  openHub();
  await screen.findByText(words);
  fireEvent.click(screen.getByRole("button", { name: "Entendido" }));
  expect(notices()).toHaveLength(0);
  expect(get).toHaveBeenCalled();
  expect(set).toHaveBeenCalledTimes(1);
});

it("reads the status once for each opening of the Hub", async () => {
  const { cache } = openHub();
  await screen.findByText(words);
  const core = cache.getQueryData<CoreStatus>(coreKey);
  if (!core) throw new Error("core");
  // Losing and regaining the connection neither asks nor warns again.
  act(() => {
    cache.setQueryData<CoreStatus>(coreKey, {
      ...core,
      rights: "unavailable",
    });
  });
  await waitFor(() => expect(notices()).toHaveLength(0));
  act(() => {
    cache.setQueryData<CoreStatus>(coreKey, { ...core, live: true });
  });
  await screen.findByText(words);
  expect(notices()).toHaveLength(1);
  expect(host.reads).toBe(1);
});

it.each([
  ["without a verified account", { access: { verified: false } }],
  ["with a blocked account", { access: { blocked: true } }],
  ["without the Analysis right", { access: { analysis: false } }],
  ["outside the testers", { access: { tester: false } }],
  ["without a connection for rights", { rights: "incompatible" as const }],
  ["with the Analysis section off", { analysisBeta: false }],
])("does not even ask %s", async (_, blocked) => {
  Object.assign(host, blocked);
  const { cache } = openHub();
  await waitFor(() => {
    expect(cache.getQueryData<CoreStatus>(coreKey)).toMatchObject(
      "rights" in blocked
        ? { rights: blocked.rights }
        : {
            rights: "connected",
            access: "access" in blocked ? blocked.access : {},
          },
    );
    expect(cache.getQueryData(settingsKey)).toBeDefined();
  });
  await act(async () => {});
  expect(host.reads).toBe(0);
  expect(notices()).toHaveLength(0);
  // The same window asks as soon as the right is there.
  const core = cache.getQueryData<CoreStatus>(coreKey);
  const settings = cache.getQueryData<SettingsView>(settingsKey);
  if (!core || !settings) throw new Error("state");
  act(() => {
    cache.setQueryData<CoreStatus>(coreKey, {
      ...core,
      rights: "connected",
      access: {
        ...core.access,
        verified: true,
        blocked: false,
        tester: true,
        analysis: true,
      },
    });
    cache.setQueryData<SettingsView>(settingsKey, {
      ...settings,
      general: { ...settings.general, analisisBeta: true },
    });
  });
  await screen.findByText(words);
  expect(host.reads).toBe(1);
});

it("leaves the notification centre to the Analysis screen's own reads", async () => {
  const pruned = status("degraded", "writerDown");
  pruned.lastPrune = {
    atMs: 700,
    items: [
      {
        name: "series-1-2.duckdb",
        sizeBytes: 10,
        modifiedAtMs: 600,
        reason: "count",
        result: "deleted",
      },
    ],
  };
  host.status = pruned;
  openHub();
  await screen.findByText(words);
  expect(cleanupNotices).toEqual([]);
  await act(async () => {
    await client?.request({ method: "analysis.status" });
  });
  expect(cleanupNotices).toEqual(["analysis.prune.700"]);
});

it("is part of the Hub's frame, keeps out of Studio and returns the focus", async () => {
  const cache = newCache();
  render(
    <QueryClientProvider client={cache}>
      <HostProvider>
        <UiProvider>
          <CSPProvider disableStyleElements>
            <TooltipProvider delay={0}>
              <ToastProvider>
                <AccountProvider>
                  <PilotProvider>
                    <SettingsProvider>
                      <WindowDialogProvider>
                        <Shell />
                      </WindowDialogProvider>
                    </SettingsProvider>
                  </PilotProvider>
                </AccountProvider>
              </ToastProvider>
            </TooltipProvider>
          </CSPProvider>
        </UiProvider>
      </HostProvider>
    </QueryClientProvider>,
  );
  const text = await screen.findByText(words, undefined, { timeout: 5000 });
  const main = screen.getByRole("main");
  expect(main.contains(text)).toBe(true);
  const sidebar = within(screen.getByRole("navigation"));
  fireEvent.click(sidebar.getByRole("button", { name: /Studio/ }));
  expect(notices()).toHaveLength(0);
  fireEvent.click(sidebar.getByRole("button", { name: /^Inicio/ }));
  expect(notices()).toHaveLength(1);
  fireEvent.click(screen.getByRole("button", { name: "Entendido" }));
  expect(notices()).toHaveLength(0);
  expect(document.activeElement).toBe(main);
});
