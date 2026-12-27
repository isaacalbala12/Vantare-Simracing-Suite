// @vitest-environment jsdom
// Revisión 8 de #3049: pruebas que HOY FALLAN. El puente publica «account»
// cada vez que cambia algo de la vista (la fecha de la licencia al renovarse,
// «trabajando», el acceso mientras el núcleo se relanza). La interfaz da la
// sesión por cambiada con cualquiera de ellos y borra lo que se está escribiendo,
// aunque la persona sea la misma.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, renderHook, waitFor } from "@testing-library/react";
import { afterEach, beforeAll, beforeEach, expect, it, vi } from "vitest";
import type { AccountView } from "../src/contract/generated/account";
import { isAccount } from "../src/contract/modules/account";
import { AccountProvider, useAccount } from "../src/renderer/app/AccountState";
import { DraftKeeper } from "../src/renderer/app/DraftKeeper";
import { HostProvider } from "../src/renderer/app/Host";
import { PilotProvider, usePilot } from "../src/renderer/app/PilotState";
import { UiProvider } from "../src/renderer/app/UiState";
import {
  ReportsProvider,
  useReports,
} from "../src/renderer/screens/testing/ReportsState";
import { ToastProvider } from "../src/renderer/ui/Layers";

beforeAll(async () => {
  await import("../src/mock/host");
});
let peer: MessagePort | undefined;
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
      }
    },
  );
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  window.history.replaceState(null, "", "/");
});
type Hook = Awaited<ReturnType<typeof mount>>;
async function mount(before?: Partial<AccountView>) {
  window.history.replaceState(null, "", "/?escena=testing-tester-reports");
  const hook = renderHook(
    () => ({ account: useAccount(), reports: useReports(), pilot: usePilot() }),
    {
      wrapper: ({ children }) => (
        <QueryClientProvider client={new QueryClient()}>
          <HostProvider>
            <ToastProvider>
              <AccountProvider>
                <PilotProvider>
                  <ReportsProvider>
                    <UiProvider>
                      <DraftKeeper />
                      {children}
                    </UiProvider>
                  </ReportsProvider>
                </PilotProvider>
              </AccountProvider>
            </ToastProvider>
          </HostProvider>
        </QueryClientProvider>
      ),
    },
  );
  await waitFor(() => expect(hook.result.current.reports.available).toBe(true));
  if (before) await publish(hook, before);
  await act(async () => {
    await hook.result.current.reports.load();
    await hook.result.current.pilot.load();
  });
  act(() => {
    hook.result.current.reports.edit({
      actionText: "Lo que hice en la vuelta 12",
    });
    hook.result.current.reports.editLocal({ title: "Nota", body: "Mi nota" });
    hook.result.current.pilot.edit((fields) => ({
      ...fields,
      description: "Presentación a medio escribir",
    }));
  });
  return hook;
}
async function publish(
  hook: { result: Hook["result"] },
  change: Partial<AccountView>,
) {
  const current = hook.result.current.account.value;
  if (!current || !peer) throw new Error("sin cuenta");
  const value = { ...current, ...change };
  expect(isAccount(value)).toBe(true);
  await act(async () => {
    peer?.postMessage({ kind: "event", event: { topic: "account", value } });
    await new Promise((done) => setTimeout(done, 50));
  });
  return current;
}
const written = (hook: Hook) => ({
  informe: hook.result.current.reports.fields.actionText,
  nota: hook.result.current.reports.localNotes.body,
  perfil: hook.result.current.pilot.draft?.description,
});
const everything = {
  informe: "Lo que hice en la vuelta 12",
  nota: "Mi nota",
  perfil: "Presentación a medio escribir",
};

it("sin avisos de cuenta, lo escrito sigue ahí (control)", async () => {
  const hook = await mount();
  expect(written(hook)).toEqual(everything);
});

it("renovarse la licencia de la misma persona no borra lo que está escribiendo", async () => {
  const license = { tester: false, status: "active" as const };
  const hook = await mount({
    license: { ...license, untilMs: 1_798_000_000_000 },
  });
  expect(written(hook)).toEqual(everything);
  await publish(hook, { license: { ...license, untilMs: 1_798_600_000_000 } });
  expect(written(hook)).toEqual(everything);
});

it("relanzarse el núcleo con la misma persona no borra lo que está escribiendo", async () => {
  const hook = await mount();
  // Lo que manda account/state.go mientras no hay derechos frescos y después.
  const before = await publish(hook, {
    verified: false,
    license: null,
    plan: { kind: "unverified" },
  });
  await publish(hook, before);
  expect(written(hook)).toEqual(everything);
});

it("salir a pista no pierde lo que está escribiendo: queda en algún sitio", async () => {
  // Con la huella de la persona: sin ella no se guarda nada en disco.
  const hook = await mount({ person: "a".repeat(64) } as Partial<AccountView>);
  const sent: string[] = [];
  peer?.addEventListener("message", ({ data }) =>
    sent.push(JSON.stringify(data)),
  );
  // El informe se guarda solo a los 2 s; lo demás no se guarda nunca.
  await act(async () => {
    await new Promise((done) => setTimeout(done, 2_300));
    peer?.postMessage({ kind: "closeRequested", reason: "live" });
    await new Promise((done) => setTimeout(done, 100));
  });
  expect(sent).toContain('{"kind":"closeAnswer","allow":true}');
  const kept = sent.join() + JSON.stringify({ ...localStorage });
  expect({
    informe: kept.includes(everything.informe),
    perfil: kept.includes(everything.perfil),
  }).toEqual({ informe: true, perfil: true });
  hook.unmount();
});
