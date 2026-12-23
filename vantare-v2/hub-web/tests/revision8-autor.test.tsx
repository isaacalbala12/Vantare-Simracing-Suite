// @vitest-environment jsdom
// Arreglos de la revisión 8 de #3049 que no tenían prueba.
import { CSPProvider } from "@base-ui/react/csp-provider";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  act,
  cleanup,
  fireEvent,
  render,
  renderHook,
  screen,
  waitFor,
} from "@testing-library/react";
import { afterEach, beforeAll, beforeEach, expect, it, vi } from "vitest";
import type { AccountView } from "../src/contract/generated/account";
import type { CoreStatus, Request } from "../src/contract/generated/contract";
import type { StrategyView } from "../src/contract/generated/strategy";
import { createMockHost } from "../src/mock/host";
import { createAccountSession } from "../src/renderer/app/AccountSession";
import { AccountProvider } from "../src/renderer/app/AccountState";
import { DraftCloseGuard } from "../src/renderer/app/DraftCloseGuard";
import { useDraft, useDrafts } from "../src/renderer/app/drafts";
import { coreKey, HostProvider } from "../src/renderer/app/Host";
import {
  SectionChromeProvider,
  SectionRailSlot,
  SectionTabsSlot,
} from "../src/renderer/app/SectionChrome";
import { HostFailure } from "../src/renderer/bridge/client";
import { profileText } from "../src/renderer/i18n/profile-editor";
import { strategyCloseUnsaved } from "../src/renderer/i18n/strategy";
import LauncherEntry from "../src/renderer/screens/launcher/entry";
import { useStrategy } from "../src/renderer/screens/strategy/useStrategy";
import {
  ReportsProvider,
  useReports,
} from "../src/renderer/screens/testing/ReportsState";
import {
  ToastProvider,
  ToastViewport,
  TooltipProvider,
} from "../src/renderer/ui/Layers";

beforeAll(async () => {
  await import("../src/mock/host");
});
let peer: MessagePort | undefined;
const sent: unknown[] = [];
beforeEach(() => {
  vi.stubGlobal("matchMedia", () => ({
    matches: false,
    addEventListener() {},
    removeEventListener() {},
  }));
  const Real = globalThis.MessageChannel;
  vi.stubGlobal(
    "MessageChannel",
    class extends Real {
      constructor() {
        super();
        peer = this.port2;
        this.port2.addEventListener("message", ({ data }) => sent.push(data));
      }
    },
  );
});
afterEach(() => {
  cleanup();
  sent.length = 0;
  vi.unstubAllGlobals();
  window.history.replaceState(null, "", "/");
});
const settle = () =>
  act(async () => {
    await new Promise((done) => setTimeout(done, 100));
  });
const askClose = async (reason: "window" | "live") => {
  sent.length = 0;
  await act(async () => {
    peer?.postMessage({ kind: "closeRequested", reason });
    await new Promise((done) => setTimeout(done, 100));
  });
};

it("salir a pista guarda el perfil del Lanzador a medio escribir", async () => {
  window.history.replaceState(null, "", "/?escena=launcher-editor-ready");
  render(
    <QueryClientProvider client={new QueryClient()}>
      <HostProvider>
        <CSPProvider disableStyleElements>
          <ToastProvider>
            <TooltipProvider>
              <SectionChromeProvider>
                <SectionTabsSlot />
                <SectionRailSlot fallback={null} />
                <LauncherEntry />
              </SectionChromeProvider>
            </TooltipProvider>
          </ToastProvider>
        </CSPProvider>
      </HostProvider>
    </QueryClientProvider>,
  );
  fireEvent.click(await screen.findByRole("button", { name: "Editar perfil" }));
  fireEvent.change(
    await screen.findByRole("textbox", { name: profileText.name }),
    { target: { value: "Domingo a medias" } },
  );
  await askClose("live");
  expect(sent).toContainEqual({ kind: "closeAnswer", allow: true });
  expect(sent).toContainEqual(
    expect.objectContaining({
      request: expect.objectContaining({
        method: "launcher.profile.save",
        draft: expect.objectContaining({ name: "Domingo a medias" }),
      }),
    }),
  );
});

it("perder un momento el núcleo no borra el informe ni las notas", async () => {
  window.history.replaceState(null, "", "/?escena=testing-tester-reports");
  const cache = new QueryClient();
  const hook = renderHook(useReports, {
    wrapper: ({ children }) => (
      <QueryClientProvider client={cache}>
        <HostProvider>
          <ToastProvider>
            <AccountProvider>
              <ReportsProvider>{children}</ReportsProvider>
            </AccountProvider>
          </ToastProvider>
        </HostProvider>
      </QueryClientProvider>
    ),
  });
  await waitFor(() => expect(hook.result.current.available).toBe(true));
  await act(async () => {
    await hook.result.current.load();
  });
  act(() => {
    hook.result.current.edit({ actionText: "Vuelta 12" });
    hook.result.current.editLocal({ title: "Nota", body: "Mi nota" });
  });
  const core = cache.getQueryData<CoreStatus>(coreKey) as CoreStatus;
  act(() =>
    cache.setQueryData(coreKey, {
      ...core,
      access: { ...core.access, verified: false },
    }),
  );
  await settle();
  act(() => cache.setQueryData(coreKey, core));
  await settle();
  expect(hook.result.current.fields.actionText).toBe("Vuelta 12");
  expect(hook.result.current.localNotes.body).toBe("Mi nota");
});

it("descartar tras un conflicto no vuelve a chocar", async () => {
  const host = createMockHost("strategy-ready");
  const revisions: string[] = [];
  let real = "";
  const request = vi.fn(async (value: Request) => {
    if (value.method === "strategy.discard") {
      revisions.push(value.revision);
      // El host sigue en su revisión y la vista mostrada trae la del archivo.
      if (value.revision !== real)
        throw new HostFailure({
          kind: "strategyConflict",
          current: { ...view, revision: real },
        });
      return { method: "strategy.discard" as const, value: view };
    }
    const reply = host({ kind: "request", id: 1, request: value });
    if (reply?.kind !== "response")
      throw new HostFailure(
        reply?.kind === "failure" ? reply.error : { kind: "io" },
      );
    return reply.result;
  });
  let view!: StrategyView;
  const client = { request };
  const hook = renderHook(() => useStrategy(client));
  await waitFor(() => expect(hook.result.current.view).toBeTruthy());
  view = hook.result.current.view as StrategyView;
  real = "f".repeat(64);
  await act(async () => {
    await hook.result.current.act({ method: "strategy.discard" });
  });
  expect(revisions).toEqual([view.revision, real]);
  expect(hook.result.current.error).toBeUndefined();
});

it("lo escrito es de una persona: con otra, desaparece", () => {
  const cache = new QueryClient();
  const hook = renderHook(
    () => ({ drafts: useDrafts(), draft: useDraft("strategy.form.x", "") }),
    {
      wrapper: ({ children }) => (
        <QueryClientProvider client={cache}>{children}</QueryClientProvider>
      ),
    },
  );
  const session = createAccountSession(hook.result.current.drafts);
  const as = (name: string, change?: Partial<AccountView>) =>
    act(() =>
      session.confirm({
        session: "signedIn",
        gate: "none",
        blocked: false,
        name,
        ...change,
      } as AccountView),
    );
  as("Ana");
  const write = hook.result.current.draft[1];
  act(() => write("de Ana"));
  as("Ana", { verified: false });
  as("Ana", { session: "pending" });
  expect(hook.result.current.draft[0]).toBe("de Ana");
  as("Luis");
  expect(hook.result.current.draft[0]).toBe("");
  // lo que Ana dejó en marcha ya no puede escribir
  act(() => write("tarde"));
  expect(hook.result.current.draft[0]).toBe("");
});

function Wizard() {
  const [, set] = useDraft("strategy.form.wizard", "");
  return (
    <button type="button" onClick={() => set("Fuji")}>
      escribir
    </button>
  );
}

it("la X avisa una vez de lo escrito en Estrategia y luego deja salir", async () => {
  render(
    <QueryClientProvider client={new QueryClient()}>
      <HostProvider>
        <ToastProvider>
          <DraftCloseGuard />
          <Wizard />
          <ToastViewport closeLabel="Cerrar" />
        </ToastProvider>
      </HostProvider>
    </QueryClientProvider>,
  );
  await settle();
  fireEvent.click(screen.getByRole("button", { name: "escribir" }));
  await askClose("window");
  expect(sent).toContainEqual({ kind: "closeAnswer", allow: false });
  expect(screen.getByText(strategyCloseUnsaved)).toBeTruthy();
  await askClose("window");
  expect(sent).toContainEqual({ kind: "closeAnswer", allow: true });
});
