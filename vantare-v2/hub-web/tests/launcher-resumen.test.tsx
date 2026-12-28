// @vitest-environment jsdom
// Lanzador › Resumen: un carril por perfil, todos por igual (#3049).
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
import { afterEach, beforeAll, beforeEach, expect, it, vi } from "vitest";
import { HostProvider } from "../src/renderer/app/Host";
import {
  SectionChromeProvider,
  SectionRailSlot,
  SectionTabsSlot,
} from "../src/renderer/app/SectionChrome";
import { UiProvider } from "../src/renderer/app/UiState";
import { Client } from "../src/renderer/bridge/client";
import LauncherEntry from "../src/renderer/screens/launcher/entry";
import { ToastProvider, TooltipProvider } from "../src/renderer/ui/Layers";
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

function mount(scene: string, cache = new QueryClient()) {
  const requests = vi.spyOn(Client.prototype, "request");
  window.history.replaceState(null, "", `/?escena=${scene}`);
  render(
    <QueryClientProvider client={cache}>
      <HostProvider>
        <CSPProvider disableStyleElements>
          <ToastProvider>
            <TooltipProvider>
              <UiProvider>
                <NotificationsProvider>
                  <SectionChromeProvider>
                    <SectionTabsSlot />
                    <SectionRailSlot fallback={null} />
                    <LauncherEntry />
                  </SectionChromeProvider>
                </NotificationsProvider>
              </UiProvider>
            </TooltipProvider>
          </ToastProvider>
        </CSPProvider>
      </HostProvider>
    </QueryClientProvider>,
  );
  return { requests, cache };
}
const lanes = async () => {
  const list = await screen.findByRole("list", { name: "Tus perfiles" });
  return [...list.children] as HTMLElement[];
};
const launch = (lane: HTMLElement) =>
  within(lane).getByRole("button", { name: /^Lanzar / }) as HTMLButtonElement;
const sent = (requests: ReturnType<typeof mount>["requests"], method: string) =>
  requests.mock.calls
    .map(([request]) => request)
    .filter((request) => request.method === method);

it("un carril por perfil, con sus programas en orden y su espera", async () => {
  mount("inicio-carrera");
  const all = await lanes();
  expect(all).toHaveLength(3);
  const steps = within(all[0]).getByRole("list", { name: /en orden/ });
  const names = within(steps)
    .getAllByRole("listitem")
    .map((item) => item.textContent);
  // La primera no espera y no dice nada; las demás, lo suyo.
  expect(names[0]).toBe("Le Mans Ultimate");
  expect(names[1]).toContain("+2 s");
  expect(names).toHaveLength(4);
  expect(all[0].textContent).toContain("4 programas, listos");
  expect(all[2].textContent).toContain("1 programa, listo");
});

it("solo el favorito lleva el botón burdeos con Ctrl L, sin estrellas", async () => {
  mount("inicio-carrera");
  const [first, second] = await lanes();
  expect(launch(first).className).toContain("v-button--primary");
  expect(launch(first).textContent).toContain("Ctrl L");
  expect(launch(second).className).not.toContain("v-button--primary");
  expect(launch(second).textContent).not.toContain("Ctrl L");
  // El nombre accesible contiene el texto que se ve.
  expect(launch(first).getAttribute("aria-label")).toBe(
    "Lanzar Ctrl L: Carrera LMU",
  );
  expect(screen.queryByRole("button", { name: /^Favorito/ })).toBeNull();
  // Cada botón dice qué perfil lanza y ninguno va dentro de otro.
  expect(launch(second).getAttribute("aria-label")).toMatch(/^Lanzar .+/);
  expect(document.querySelector("button button")).toBeNull();
});

it("cada carril lanza su perfil por la orden comprobada y no sale del resumen", async () => {
  const { requests } = mount("inicio-carrera");
  const [, second] = await lanes();
  await waitFor(() => expect(launch(second).disabled).toBe(false));
  fireEvent.click(launch(second));
  await waitFor(() =>
    expect(sent(requests, "launcher.launchChecked")).toHaveLength(1),
  );
  expect(sent(requests, "launcher.launchChecked")[0]).toMatchObject({
    profile: "streaming-le-mans",
  });
  expect(screen.getByRole("list", { name: "Tus perfiles" })).toBeTruthy();
});

it("si falta un programa lo dice en el texto y en el programa, sin dejar lanzar", async () => {
  mount("inicio-falta-programa");
  const [first] = await lanes();
  expect(within(first).getByText("Falta SimHub")).toBeTruthy();
  const node = within(first)
    .getAllByRole("listitem")
    .find((item) => item.textContent?.startsWith("SimHub"));
  expect(node?.textContent).toBe("SimHubNo aparece");
  expect(node?.getAttribute("data-state")).toBe("missing");
  expect(launch(first).disabled).toBe(true);
});

it("abriendo: cuenta los abiertos y «Parar» sale una sola vez, en su carril", async () => {
  const { requests } = mount("inicio-abriendo");
  const [first, second] = await lanes();
  await waitFor(() =>
    expect(within(first).getByText("Abriendo, 2 de 4")).toBeTruthy(),
  );
  expect(within(first).queryByRole("button", { name: /^Lanzar/ })).toBeNull();
  expect(launch(second).disabled).toBe(true);
  expect(
    screen.queryByRole("button", { name: "Cancelar lanzamiento" }),
  ).toBeNull();
  const stop = within(first).getByRole("button", { name: /^Parar / });
  await waitFor(() =>
    expect(stop.getAttribute("aria-disabled")).not.toBe("true"),
  );
  fireEvent.click(stop);
  await waitFor(() =>
    expect(sent(requests, "launcher.resident.cancel")).toHaveLength(1),
  );
});

it("si la última vez falló, su carril dice qué programa no se abrió", async () => {
  mount("inicio-fallo");
  const [first, second] = await lanes();
  await waitFor(() =>
    expect(
      within(first).getByText("Le Mans Ultimate no se ha abierto"),
    ).toBeTruthy(),
  );
  expect(second.textContent).not.toContain("no se ha abierto");
});

it("con más de cinco programas enseña cuatro y «+N» con el resto", async () => {
  mount("launcher-results-many");
  const [first] = await lanes();
  const items = within(first).getAllByRole("listitem");
  expect(items).toHaveLength(5);
  expect(items[4].textContent).toMatch(/^\+124/);
});

it("debajo, los tres últimos arranques como mucho", async () => {
  mount("inicio-carrera");
  const recent = await screen.findByRole("region", {
    name: "Últimos arranques",
  });
  await waitFor(() =>
    expect(within(recent).getAllByRole("button").length).toBeGreaterThan(0),
  );
  expect(within(recent).getAllByRole("button").length).toBeLessThanOrEqual(3);
});

it("sin perfiles solo invita a crear uno", async () => {
  mount("inicio-primera");
  await screen.findByRole("heading", { name: "Crea tu primer perfil." });
  expect(screen.queryByRole("button", { name: /^Lanzar/ })).toBeNull();
  expect(screen.getByRole("button", { name: "Nuevo perfil" })).toBeTruthy();
});

it("el resumen no abre ningún perfil en el editor, y un borrador se guarda", async () => {
  const { requests } = mount("launcher-editor-ready");
  await lanes();
  await new Promise((done) => setTimeout(done, 200));
  expect(sent(requests, "launcher.profile.get")).toHaveLength(0);
  fireEvent.click(screen.getByRole("button", { name: "Pro" }));
  const wait = (await screen.findAllByRole("spinbutton"))[1];
  fireEvent.change(wait, { target: { value: "9" } });
  fireEvent.blur(wait);
  await screen.findByRole("button", { name: "Guardar perfil" });
  const reads = sent(requests, "launcher.profile.get").length;
  fireEvent.click(screen.getByRole("tab", { name: "Resumen" }));
  await lanes();
  await new Promise((done) => setTimeout(done, 200));
  expect(sent(requests, "launcher.profile.get")).toHaveLength(reads);
  fireEvent.click(screen.getByRole("tab", { name: "Perfiles" }));
  fireEvent.click(
    await screen.findByRole("button", { name: "Guardar perfil" }),
  );
  await waitFor(() =>
    expect(screen.queryByRole("button", { name: "Guardar perfil" })).toBeNull(),
  );
});

it("el menú del carril conserva favorito, duplicar, borrar y LMU, sin foto", async () => {
  const { requests } = mount("inicio-carrera");
  const [, second] = await lanes();
  const name = within(second).getByRole("button", {
    name: "Streaming Le Mans",
  });
  fireEvent.keyDown(name, { key: "F10", shiftKey: true });
  const items = await screen.findAllByRole("menuitem");
  expect(items).toHaveLength(4);
  expect(screen.queryByText("Cambiar foto")).toBeNull();
  fireEvent.click(items[0]);
  await waitFor(() =>
    expect(sent(requests, "launcher.profile.favorite")).toHaveLength(1),
  );
});

it("«⋯» abre el mismo menú sin clic derecho y dice de qué perfil es", async () => {
  const { requests } = mount("inicio-carrera");
  const [, second] = await lanes();
  const more = within(second).getByRole("button", {
    name: "Más acciones de Streaming Le Mans",
  });
  expect(more.getAttribute("aria-haspopup")).toBe("menu");
  fireEvent.click(more);
  const items = await screen.findAllByRole("menuitem");
  expect(items).toHaveLength(4);
  expect(more.getAttribute("aria-expanded")).toBe("true");
  fireEvent.click(items[0]);
  await waitFor(() =>
    expect(sent(requests, "launcher.profile.favorite")).toHaveLength(1),
  );
});
