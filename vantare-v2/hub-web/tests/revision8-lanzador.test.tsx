// @vitest-environment jsdom
// Revisión 8 de #3049: prueba que HOY FALLA. Un perfil normal sigue pudiéndose
// guardar tras mirar otra sección (profile-editor.test.tsx, «preserves a dirty
// draft while its screen is unmounted»); una copia, no.
import { CSPProvider } from "@base-ui/react/csp-provider";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { afterEach, beforeAll, beforeEach, expect, it, vi } from "vitest";
import { HostProvider } from "../src/renderer/app/Host";
import {
  SectionChromeProvider,
  SectionRailSlot,
  SectionTabsSlot,
} from "../src/renderer/app/SectionChrome";
import { Client } from "../src/renderer/bridge/client";
import { actionText } from "../src/renderer/i18n/launcher-actions";
import { profileText as text } from "../src/renderer/i18n/profile-editor";
import LauncherEntry from "../src/renderer/screens/launcher/entry";
import { launcherSelectionKey } from "../src/renderer/screens/launcher/state";
import {
  ToastProvider,
  ToastViewport,
  TooltipProvider,
} from "../src/renderer/ui/Layers";
import { openMore } from "./helpers/launcher-profiles";

beforeAll(async () => {
  await import("../src/mock/host");
});
beforeEach(() =>
  vi.stubGlobal("matchMedia", () => ({
    matches: false,
    addEventListener() {},
    removeEventListener() {},
  })),
);
afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  window.history.replaceState(null, "", "/");
});
// Se llega a la ficha de un perfil, no al resumen (cualquier selección vale: si
// no existe, la ficha enseña el favorito).
function chosen(cache: QueryClient) {
  cache.setQueryData(launcherSelectionKey, "abierto");
  return cache;
}
function Screens() {
  const [visible, setVisible] = useState(true);
  return (
    <>
      <button type="button" onClick={() => setVisible(!visible)}>
        Otra sección
      </button>
      <SectionChromeProvider>
        <SectionTabsSlot />
        <SectionRailSlot fallback={null} />
        {visible && <LauncherEntry />}
      </SectionChromeProvider>
    </>
  );
}
it.each([false, true])(
  "una copia de perfil editada se puede guardar (mirando antes otra sección: %s)",
  async (elsewhere) => {
    const requests = vi.spyOn(Client.prototype, "request");
    window.history.replaceState(null, "", "/?escena=launcher-editor-ready");
    render(
      <QueryClientProvider client={chosen(new QueryClient())}>
        <HostProvider>
          <CSPProvider disableStyleElements>
            <ToastProvider>
              <TooltipProvider>
                <Screens />
                <ToastViewport closeLabel={text.cancel} />
              </TooltipProvider>
            </ToastProvider>
          </CSPProvider>
        </HostProvider>
      </QueryClientProvider>,
    );
    const user = userEvent.setup();
    await openMore("Creador de Contenido");
    await user.click(
      await screen.findByRole("menuitem", { name: actionText.duplicate }),
    );
    fireEvent.change(await screen.findByRole("textbox", { name: text.name }), {
      target: { value: "Copia para el domingo" },
    });
    if (elsewhere) {
      const other = screen.getByRole("button", { name: "Otra sección" });
      fireEvent.click(other);
      fireEvent.click(other);
      expect(
        await screen.findByRole("textbox", { name: text.name }),
      ).toHaveProperty("value", "Copia para el domingo");
    }
    await user.click(await screen.findByRole("button", { name: text.save }));
    await waitFor(() =>
      expect(
        requests.mock.calls.filter(
          ([r]) => r.method === "launcher.profile.save",
        ),
      ).toHaveLength(1),
    );
    // De vuelta en la ficha: su título es el nombre del perfil.
    await screen.findByRole("button", { name: "Editar perfil" });
    screen.getByRole("heading", { level: 1, name: /Copia para el domingo/ });
  },
);
