// @vitest-environment jsdom
// Salir a pista cierra el Hub: ida y vuelta de lo que había a medias (#3049).
// La interfaz es la real; el proceso principal, su archivo en una carpeta temporal.

import * as fs from "node:fs";
import {
  existsSync,
  mkdtempSync,
  readFileSync,
  rmSync,
  writeFileSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, renderHook, waitFor } from "@testing-library/react";
import { afterEach, beforeAll, beforeEach, expect, it, vi } from "vitest";
import type { AccountIdentity } from "../src/contract/modules/account";
import { strategyFormKeys } from "../src/contract/modules/strategy";
import { draftsFile } from "../src/main/drafts-file";
import { AccountProvider, useAccount } from "../src/renderer/app/AccountState";
import { DraftCloseGuard } from "../src/renderer/app/DraftCloseGuard";
import { DraftKeeper } from "../src/renderer/app/DraftKeeper";
import { useDrafts } from "../src/renderer/app/drafts";
import { HostProvider } from "../src/renderer/app/Host";
import { PilotProvider, usePilot } from "../src/renderer/app/PilotState";
import { UiProvider, useUi } from "../src/renderer/app/UiState";
import {
  ReportsProvider,
  useReports,
} from "../src/renderer/screens/testing/ReportsState";
import { ToastProvider, useToastManager } from "../src/renderer/ui/Layers";
import { initial } from "../src/renderer/ui/strategy/StrategyForm";

const ana = "a".repeat(64);
const luis = "b".repeat(64);
let directory: string;
let main: ReturnType<typeof draftsFile>;
let peer: MessagePort | undefined;
const sent: unknown[] = [];
const path = () => join(directory, "drafts.json");

beforeAll(async () => {
  await import("../src/mock/host");
});
beforeEach(() => {
  directory = mkdtempSync(join(tmpdir(), "vantare-drafts-"));
  main = draftsFile(directory);
  vi.stubGlobal("matchMedia", () => ({
    matches: false,
    addEventListener() {},
    removeEventListener() {},
  }));
  window.history.replaceState(null, "", "/?escena=testing-tester-reports");
  const Real = globalThis.MessageChannel;
  vi.stubGlobal(
    "MessageChannel",
    class extends Real {
      constructor() {
        super();
        const port = this.port2;
        peer = port;
        port.addEventListener("message", ({ data }) => {
          sent.push(data);
          main.receive(data, (answer) => port.postMessage(answer));
        });
      }
    },
  );
});
afterEach(() => {
  cleanup();
  sent.length = 0;
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  window.history.replaceState(null, "", "/");
  rmSync(directory, { recursive: true, force: true });
});

const settle = (ms = 80) =>
  act(async () => {
    await new Promise((done) => setTimeout(done, ms));
  });
async function open() {
  const hook = renderHook(
    () => ({
      account: useAccount(),
      reports: useReports(),
      pilot: usePilot(),
      drafts: useDrafts(),
      section: useUi((state) => state.section),
      navigate: useUi((state) => state.navigate),
      toasts: useToastManager().toasts,
    }),
    {
      wrapper: ({ children }) => (
        <QueryClientProvider client={new QueryClient()}>
          <HostProvider>
            <UiProvider>
              <ToastProvider>
                <AccountProvider>
                  <PilotProvider>
                    <ReportsProvider>
                      <DraftCloseGuard />
                      <DraftKeeper />
                      {children}
                    </ReportsProvider>
                  </PilotProvider>
                </AccountProvider>
              </ToastProvider>
            </UiProvider>
          </HostProvider>
        </QueryClientProvider>
      ),
    },
  );
  await waitFor(() => expect(hook.result.current.reports.available).toBe(true));
  return hook;
}
type Hub = Awaited<ReturnType<typeof open>>;
async function signIn(hub: Hub, person: string | undefined, name?: string) {
  const current = hub.result.current.account.value as AccountIdentity;
  const { person: _, ...rest } = current;
  const value = {
    ...rest,
    name: name ?? current.name,
    ...(person ? { person } : {}),
  };
  await act(async () => {
    peer?.postMessage({ kind: "event", event: { topic: "account", value } });
  });
  await settle();
}
const step = { key: null, appId: "app-1", delaySeconds: 2 };
const profile = {
  revision: "c".repeat(64),
  draft: {
    id: "profile-1",
    name: "Domingo a medias",
    favorite: false,
    description: "",
    notes: "",
    advanced: false,
    hotkey: "",
    startup: false,
    steps: [{ ...step, hasCustomArguments: false }],
    policy: {
      alreadyRunning: "reuse",
      failure: "stop",
      cancel: "leave",
      exit: "leave",
      retry: "failed",
      retries: 0,
      firstStepDelay: 0,
    },
  },
  original: {} as object,
  pending: false,
  isNew: false,
  stepKeys: ["k1"],
};
profile.original = { ...profile.draft, name: "Domingo" };
const wizard = { ...initial, track: "Fuji Speedway" };

async function write(hub: Hub) {
  await act(async () => {
    await hub.result.current.pilot.load();
  });
  act(() => {
    hub.result.current.navigate("strategy");
    hub.result.current.drafts.set("strategy.screen", "wizard");
    hub.result.current.drafts.set("strategy.form.wizard", wizard);
    hub.result.current.drafts.set("launcher.profile", profile);
    hub.result.current.reports.editLocal({ title: "Nota", body: "Mi nota" });
    hub.result.current.reports.setAnswerDraft({ score: 4, note: "Bien" });
    hub.result.current.reports.triage.editTitle("Fallo");
    hub.result.current.pilot.edit((fields) => ({
      ...fields,
      description: "Presentación a medio escribir",
    }));
  });
  await settle();
}
async function close(hub: Hub, reason: "live" | "window") {
  await act(async () => {
    peer?.postMessage({ kind: "closeRequested", reason });
  });
  await settle();
  hub.unmount();
}
const everything = (hub: Hub) => ({
  section: hub.result.current.section,
  wizard: hub.result.current.drafts.get<typeof wizard>("strategy.form.wizard")
    ?.track,
  launcher:
    hub.result.current.drafts.get<typeof profile>("launcher.profile")?.draft
      .name,
  note: hub.result.current.reports.localNotes.body,
  answer: hub.result.current.reports.answerDraft.note,
  triage: hub.result.current.reports.triage.title,
  pilot: hub.result.current.pilot.draft?.description,
});
const written = {
  section: "strategy",
  wizard: "Fuji Speedway",
  launcher: "Domingo a medias",
  note: "Mi nota",
  answer: "Bien",
  triage: "Fallo",
  pilot: "Presentación a medio escribir",
};
async function leaveForTheTrack() {
  const hub = await open();
  await signIn(hub, ana);
  await write(hub);
  await close(hub, "live");
}

it("al volver, la misma persona lo encuentra todo y se le avisa", async () => {
  await leaveForTheTrack();
  expect(sent).toContainEqual({ kind: "closeAnswer", allow: true });
  // nada se da por definitivo al salir a pista
  expect(JSON.stringify(sent)).not.toMatch(/pilot\.save|profile\.save/);
  expect(readFileSync(path(), "utf8")).not.toContain('photo":"');
  const hub = await open();
  await signIn(hub, ana);
  await waitFor(() => expect(everything(hub)).toEqual(written));
  expect(hub.result.current.pilot.dirty).toBe(true);
  expect(hub.result.current.toasts).toHaveLength(1);
  // se borra en cuanto se ha devuelto
  expect(existsSync(path())).toBe(false);
});

it("un perfil recuperado que aún no se ha visto retiene la X", async () => {
  await leaveForTheTrack();
  const hub = await open();
  await signIn(hub, ana);
  await waitFor(() => expect(everything(hub)).toEqual(written));
  for (const _ of [1, 2]) {
    sent.length = 0;
    await act(async () => {
      peer?.postMessage({ kind: "closeRequested", reason: "window" });
    });
    await settle();
    expect(sent).toContainEqual({ kind: "closeAnswer", allow: false });
  }
});

it("sin huella no se restaura; cuando llega la misma, sí", async () => {
  await leaveForTheTrack();
  const hub = await open();
  await settle(200);
  expect(hub.result.current.reports.localNotes.body).toBe("");
  expect(existsSync(path())).toBe(true);
  await signIn(hub, ana);
  await waitFor(() => expect(everything(hub)).toEqual(written));
});

it("otra persona no ve nada y el archivo se borra", async () => {
  await leaveForTheTrack();
  const hub = await open();
  await signIn(hub, luis);
  await waitFor(() => expect(existsSync(path())).toBe(false));
  await settle();
  expect(hub.result.current.reports.localNotes.body).toBe("");
  expect(hub.result.current.drafts.get("strategy.form.wizard")).toBeUndefined();
  expect(hub.result.current.drafts.get("launcher.profile")).toBeUndefined();
  expect(hub.result.current.toasts).toHaveLength(0);
});

it("un cierre normal no escribe nada, ni uno a pista sin huella", async () => {
  const normal = await open();
  await signIn(normal, ana);
  await write(normal);
  await close(normal, "window");
  expect(existsSync(path())).toBe(false);
  const rust = await open();
  await write(rust);
  await close(rust, "live");
  expect(existsSync(path())).toBe(false);
});

it.each([
  ["cortado", '{"version":1,"per'],
  [
    "de otra versión",
    JSON.stringify({ version: 2, person: ana, savedAtMs: 1, drafts: {} }),
  ],
  [
    "caducado",
    JSON.stringify({ version: 1, person: ana, savedAtMs: 1, drafts: {} }),
  ],
  ["enorme", " ".repeat(300 * 1024)],
])("un archivo %s se borra y el Hub abre", async (_name, content) => {
  writeFileSync(path(), content);
  const hub = await open();
  await signIn(hub, ana);
  await waitFor(() => expect(existsSync(path())).toBe(false));
  expect(hub.result.current.reports.localNotes.body).toBe("");
});

// La lista está en el contrato para no cargar Estrategia al arrancar.
it("los campos que se guardan son los del formulario", () => {
  expect([...strategyFormKeys].sort()).toEqual(Object.keys(initial).sort());
});

it("un borrador con campos raros se ignora y los demás vuelven", async () => {
  writeFileSync(
    path(),
    JSON.stringify({
      version: 1,
      person: ana,
      savedAtMs: Date.now(),
      drafts: {
        "reports.notes": { title: "Nota", body: "Mi nota" },
        "strategy.form.wizard": { track: 7 },
        "launcher.profile": { ...profile, draft: "x" },
        pilot: { base: {}, draft: {} },
        ajeno: true,
        section: "nada",
      },
    }),
  );
  const hub = await open();
  await signIn(hub, ana);
  await waitFor(() =>
    expect(hub.result.current.reports.localNotes.body).toBe("Mi nota"),
  );
  for (const key of ["strategy.form.wizard", "launcher.profile", "pilot"])
    expect(hub.result.current.drafts.get(key)).toBeUndefined();
  expect(hub.result.current.section).toBe("settings");
});

it("sin sitio en disco el Hub se cierra igual y lo registra", async () => {
  main = draftsFile(directory, {
    ...fs,
    writeFileSync: () => {
      throw Object.assign(new Error("full"), { code: "ENOSPC" });
    },
  });
  const log = vi.spyOn(console, "error").mockImplementation(() => {});
  await leaveForTheTrack();
  expect(sent).toContainEqual({ kind: "closeAnswer", allow: true });
  expect(existsSync(path())).toBe(false);
  expect(log).toHaveBeenCalledWith("Hub drafts not kept:", "ENOSPC");
});
