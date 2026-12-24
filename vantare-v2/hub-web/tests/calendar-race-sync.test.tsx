// @vitest-environment jsdom
// El armazón y el Calendario guardan cada uno su copia de las preferencias:
// lo que se cambia en uno tiene que verse en el otro sin cambiar de sección.
import { CSPProvider } from "@base-ui/react/csp-provider";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { AccountProvider } from "../src/renderer/app/AccountState";
import { HostProvider } from "../src/renderer/app/Host";
import { PilotProvider } from "../src/renderer/app/PilotState";
import { SettingsProvider } from "../src/renderer/app/SettingsState";
import { Shell } from "../src/renderer/app/Shell";
import { UiProvider } from "../src/renderer/app/UiState";
import { ReportsProvider } from "../src/renderer/screens/testing/ReportsState";
import { ToastProvider, TooltipProvider } from "../src/renderer/ui/Layers";
import { WindowDialogProvider } from "../src/renderer/ui/WindowDialog";

const now = Date.parse("2026-10-08T17:35:00Z");
let cache: QueryClient;
beforeEach(() => {
  vi.useFakeTimers({ now, toFake: ["Date"] });
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      unobserve() {}
      disconnect() {}
    },
  );
  vi.stubGlobal("matchMedia", () => ({
    matches: false,
    addEventListener() {},
    removeEventListener() {},
  }));
  cache = new QueryClient({
    defaultOptions: {
      queries: { retry: false, staleTime: Infinity },
      mutations: { retry: false },
    },
  });
});
afterEach(() => {
  cleanup();
  cache.clear();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  vi.useRealTimers();
  window.history.replaceState(null, "", "/");
});
async function openCalendar() {
  window.history.replaceState(null, "", "/?escena=visual-dark:inicio-carrera");
  render(
    <QueryClientProvider client={cache}>
      <HostProvider>
        <UiProvider>
          <CSPProvider disableStyleElements>
            <TooltipProvider delay={0}>
              <ToastProvider>
                <WindowDialogProvider>
                  <SettingsProvider>
                    <AccountProvider>
                      <PilotProvider>
                        <ReportsProvider>
                          <Shell />
                        </ReportsProvider>
                      </PilotProvider>
                    </AccountProvider>
                  </SettingsProvider>
                </WindowDialogProvider>
              </ToastProvider>
            </TooltipProvider>
          </CSPProvider>
        </UiProvider>
      </HostProvider>
    </QueryClientProvider>,
  );
  fireEvent.click(await screen.findByRole("button", { name: "Calendario" }));
  return screen.findByRole(
    "region",
    { name: "Ficha de la serie" },
    { timeout: 8000 },
  );
}
const menu = () => ({
  when: document.querySelector(".v-mini b")?.textContent ?? "",
  series: document.querySelector(".v-mini small")?.textContent ?? "",
});
const sheet = () =>
  within(screen.getByRole("region", { name: "Ficha de la serie" })).getByRole(
    "heading",
    { level: 2 },
  ).textContent;

it("al quitar una favorita, menú y ficha cambian sin salir del Calendario", async () => {
  await openCalendar();
  await waitFor(() => expect(menu().series).toBe("LMGT3 Fixed"));
  const star = screen.getByRole<HTMLButtonElement>("button", {
    name: "Alternar favorita: LMGT3 Fixed",
  });
  await waitFor(() => expect(star.disabled).toBe(false));
  fireEvent.click(star);
  await waitFor(() => expect(menu().series).not.toBe("LMGT3 Fixed"));
  await waitFor(() => expect(sheet()).toBe(menu().series));
});
it("al quitar el aviso de la próxima, el menú cambia de carrera al momento", async () => {
  await openCalendar();
  await waitFor(() => expect(menu().series).toBe("LMGT3 Fixed"));
  const before = menu();
  const notice = screen.getByRole("switch", { name: "Avisarme de esta serie" });
  await waitFor(() =>
    expect(notice.getAttribute("aria-disabled")).not.toBe("true"),
  );
  fireEvent.click(notice);
  await waitFor(() => expect(menu()).not.toEqual(before));
});
