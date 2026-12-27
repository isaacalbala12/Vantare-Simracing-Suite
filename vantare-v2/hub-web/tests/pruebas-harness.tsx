// Monta la pantalla de Pruebas con sus proveedores reales y el anfitrión de muestra.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, screen, waitFor } from "@testing-library/react";
import { expect, vi } from "vitest";
import { AccountProvider } from "../src/renderer/app/AccountState";
import { HostProvider } from "../src/renderer/app/Host";
import { SectionChromeProvider } from "../src/renderer/app/SectionChrome";
import { UiProvider } from "../src/renderer/app/UiState";
import Pruebas from "../src/renderer/screens/testing/entry";
import {
  ReportsProvider,
  useReports,
} from "../src/renderer/screens/testing/ReportsState";
import { ToastProvider } from "../src/renderer/ui/Layers";

export let cache: QueryClient;
export let reports: ReturnType<typeof useReports>;
function Probe() {
  reports = useReports();
  return null;
}
export async function setup(scene: string) {
  await import("../src/mock/host");
  vi.stubGlobal("matchMedia", () => ({
    matches: false,
    addEventListener() {},
    removeEventListener() {},
  }));
  window.history.replaceState(null, "", `/?escena=${scene}`);
  cache = new QueryClient({ defaultOptions: { queries: { retry: false } } });
}
export function teardown() {
  cleanup();
  cache?.clear();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  window.history.replaceState(null, "", "/");
}
export function tree(extra?: React.ReactNode, show = true) {
  return (
    <QueryClientProvider client={cache}>
      <HostProvider>
        <ToastProvider>
          <AccountProvider>
            <ReportsProvider>
              <UiProvider>
                <SectionChromeProvider>
                  <Probe />
                  {show && <Pruebas />}
                  {extra}
                </SectionChromeProvider>
              </UiProvider>
            </ReportsProvider>
          </AccountProvider>
        </ToastProvider>
      </HostProvider>
    </QueryClientProvider>
  );
}
/** Monta y espera al borrador del núcleo. */
export async function mount(extra?: React.ReactNode) {
  const view = render(tree(extra));
  await waitFor(() => expect(reports.loaded).toBe(true));
  // Tras el borrador, a quien es tester se le pide además el estado de lo enviado.
  await act(() => new Promise((done) => setTimeout(done, 50)));
  await waitFor(() => {
    expect(reports.loaded).toBe(true);
    expect(reports.busy).toBe(false);
  });
  return view;
}
export const box = (name: string) =>
  screen.getByRole("textbox", { name }) as HTMLTextAreaElement;
export const button = (name: string | RegExp) =>
  screen.getByRole("button", { name }) as HTMLButtonElement;
