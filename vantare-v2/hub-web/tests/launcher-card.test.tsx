// @vitest-environment jsdom
// La ficha del perfil se edita ahí mismo: orden, espera, quitar y añadir.
import { CSPProvider } from "@base-ui/react/csp-provider";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  cleanup,
  createEvent,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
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
import { UiProvider } from "../src/renderer/app/UiState";
import { Client } from "../src/renderer/bridge/client";
import { launcherText as text } from "../src/renderer/i18n/launcher";
import { resultsText } from "../src/renderer/i18n/launcher-results";
import LauncherEntry from "../src/renderer/screens/launcher/entry";
import { launcherSelectionKey } from "../src/renderer/screens/launcher/state";
import {
  ToastProvider,
  ToastViewport,
  TooltipProvider,
} from "../src/renderer/ui/Layers";
import { NotificationsProvider } from "./notifications-provider";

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
function mount(client = chosen(new QueryClient())) {
  const requests = vi.spyOn(Client.prototype, "request");
  window.history.replaceState(null, "", "/?escena=launcher-editor-ready");
  render(
    <QueryClientProvider client={client}>
      <HostProvider>
        <CSPProvider disableStyleElements>
          <ToastProvider>
            <TooltipProvider>
              <UiProvider>
                <NotificationsProvider>
                  <Screens />
                </NotificationsProvider>
              </UiProvider>
              <ToastViewport closeLabel="Cerrar" />
            </TooltipProvider>
          </ToastProvider>
        </CSPProvider>
      </HostProvider>
    </QueryClientProvider>,
  );
  return requests;
}
const list = () => screen.getByRole("list", { name: resultsText.steps });
const names = () =>
  [...list().querySelectorAll("li strong")].map((node) => node.textContent);
const ready = () =>
  screen.findByRole("button", { name: text.moveDown("Le Mans Ultimate") });
const saved = (requests: ReturnType<typeof mount>) =>
  requests.mock.calls
    .map(([r]) => r)
    .filter((r) => r.method === "launcher.profile.save");

it("reordena arrastrando y guarda el orden nuevo", async () => {
  const requests = mount();
  await ready();
  const before = names();
  expect(screen.queryByRole("button", { name: text.save })).toBeNull();
  const rows = within(list()).getAllByRole("listitem");
  const grip = rows[0].querySelector(".v-launcher-grip");
  if (!grip) throw new Error("missing grip");
  // Las filas se apartan: al soltar, bajo el puntero está el hueco de la lista.
  vi.spyOn(list(), "getBoundingClientRect").mockReturnValue(
    DOMRect.fromRect({ width: 300, height: rows.length * 30 }),
  );
  const at = (type: "dragOver" | "drop", clientY: number) => {
    const event = createEvent[type](list());
    Object.defineProperty(event, "clientY", { value: clientY });
    fireEvent(list(), event);
  };
  fireEvent.dragStart(grip);
  at("dragOver", 75);
  expect(rows.map((row) => row.dataset.drag)).toEqual(["moving", "up", "up"]);
  at("drop", 75);
  expect(rows[1].dataset.drag).toBeUndefined();
  expect(names()).toEqual([before[1], before[2], before[0]]);
  expect(saved(requests)).toHaveLength(0);
  fireEvent.click(screen.getByRole("button", { name: text.save }));
  await waitFor(() => expect(saved(requests)).toHaveLength(1));
  const [request] = saved(requests);
  if (request.method !== "launcher.profile.save") throw new Error();
  expect(request.draft.steps.map((step) => step.appId)).toEqual([
    "obs",
    "spotify",
    "lmu",
  ]);
});
it("reordena con el teclado y volver al orden guardado quita «Guardar»", async () => {
  mount();
  const down = await ready();
  const before = names();
  const user = userEvent.setup();
  down.focus();
  await user.keyboard("{Enter}");
  expect(names()).toEqual([before[1], before[0], before[2]]);
  expect(screen.getByRole("button", { name: text.save })).toBeTruthy();
  screen.getByRole("button", { name: text.moveUp("Le Mans Ultimate") }).focus();
  await user.keyboard("{Enter}");
  expect(names()).toEqual(before);
  expect(screen.queryByRole("button", { name: text.save })).toBeNull();
});
it("el cambio de espera sigue al salir y volver, y «Descartar» lo deshace", async () => {
  const requests = mount();
  await ready();
  const delay = () =>
    screen.getByRole("spinbutton", {
      name: text.delayOf("OBS Studio"),
    }) as HTMLInputElement;
  const original = delay().value;
  fireEvent.change(delay(), { target: { value: "7" } });
  fireEvent.click(screen.getByRole("button", { name: "Otra sección" }));
  fireEvent.click(screen.getByRole("button", { name: "Otra sección" }));
  await waitFor(() => expect(delay().value).toBe("7"));
  fireEvent.click(screen.getByRole("tab", { name: "Programas" }));
  expect(screen.queryByRole("alertdialog")).toBeNull();
  fireEvent.click(screen.getByRole("tab", { name: "Perfiles" }));
  await waitFor(() => expect(delay().value).toBe("7"));
  fireEvent.click(screen.getByRole("button", { name: text.discard }));
  await waitFor(() => expect(delay().value).toBe(original));
  expect(saved(requests)).toHaveLength(0);
});
it("quita una aplicación desde la ficha", async () => {
  mount();
  await ready();
  fireEvent.click(
    screen.getByRole("button", { name: text.removeStep("Spotify") }),
  );
  expect(names()).toHaveLength(2);
  expect(screen.getByRole("button", { name: text.save })).toBeTruthy();
});

it("entra por el resumen, abre un perfil y vuelve", async () => {
  mount(new QueryClient());
  const cards = await screen.findByRole("list", { name: text.yourProfiles });
  expect(screen.queryByRole("list", { name: resultsText.steps })).toBeNull();
  fireEvent.click(
    within(cards).getByRole("button", { name: "Creador de Contenido" }),
  );
  await ready();
  fireEvent.click(screen.getByRole("button", { name: text.back }));
  await screen.findByRole("list", { name: text.yourProfiles });
});
