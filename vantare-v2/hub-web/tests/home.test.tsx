// @vitest-environment jsdom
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
import editor from "../fixtures/launcher-editor.json";
import type { Request } from "../src/contract/generated/contract";
import corpus from "../src/contract/generated/corpus/home.json";
import {
  isEvent,
  isHome,
  isReply,
  isRequest,
} from "../src/contract/modules/home";
import { isHostMessage } from "../src/contract/validation";
import { homeScenes } from "../src/mock/home-scenes";
import { createMockHost } from "../src/mock/host";
import { AccountProvider } from "../src/renderer/app/AccountState";
import { type Drafts, useDrafts } from "../src/renderer/app/drafts";
import { HostProvider } from "../src/renderer/app/Host";
import { PilotProvider } from "../src/renderer/app/PilotState";
import { SettingsProvider } from "../src/renderer/app/SettingsState";
import { Shell } from "../src/renderer/app/Shell";
import { UiProvider } from "../src/renderer/app/UiState";
import { Client } from "../src/renderer/bridge/client";
import { ReportsProvider } from "../src/renderer/screens/testing/ReportsState";
import { ToastProvider, TooltipProvider } from "../src/renderer/ui/Layers";
import { WindowDialogProvider } from "../src/renderer/ui/WindowDialog";

const now = Date.parse("2026-10-08T17:35:00Z");
let cache: QueryClient;
let drafts: Drafts;
let sent: Request[];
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
  sent = [];
  const request = Client.prototype.request;
  vi.spyOn(Client.prototype, "request").mockImplementation(function (
    this: Client,
    input,
    onSent,
  ) {
    sent.push(input);
    return request.call(this, input, onSent);
  });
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
  // Solo lanzamientos comprobados, como en el resto del Hub.
  expect(sent.map((item) => item.method)).not.toContain("launcher.launch");
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  vi.useRealTimers();
  window.history.replaceState(null, "", "/");
});
function Probe() {
  drafts = useDrafts();
  return null;
}
async function open(scene: string, title: RegExp | string) {
  // La escena de prueba entra por Ajustes; se vuelve a Inicio como la persona.
  window.history.replaceState(null, "", `/?escena=visual-dark:${scene}`);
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
                          <Probe />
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
  fireEvent.click(await screen.findByRole("button", { name: "Inicio" }));
  await screen.findByRole(
    "heading",
    { level: 1, name: title },
    { timeout: 8000 },
  );
  return screen.getByRole("main");
}
const button = (scope: HTMLElement, name: RegExp | string) =>
  within(scope).getByRole<HTMLButtonElement>("button", { name });
const clock = (time: string) =>
  new Intl.DateTimeFormat("es", {
    hour: "2-digit",
    minute: "2-digit",
    hour12: false,
  }).format(Date.parse(`2026-10-08T${time}:00Z`));

it("valida el mensaje real del núcleo y rechaza lo que no conoce", () => {
  const [reply, event] = corpus.host;
  expect(isRequest({ method: "home.get" })).toBe(true);
  expect(isRequest({ method: "home.get", path: "elsewhere" })).toBe(false);
  expect(isReply(reply?.result as never)).toBe(true);
  expect(isEvent(event?.event as never)).toBe(true);
  const value = reply?.result?.value;
  if (!value) throw new Error("Falta la muestra");
  for (const extra of [
    { ...value, settings: {} },
    { ...value, favorite: "unknown" },
    { ...value, sim: { connected: false, track: null, raw: {} } },
    { ...value, launch: { kind: "running", text: "x".repeat(481) } },
  ])
    expect(isHome(extra)).toBe(false);
});
it.each([
  ...homeScenes,
  "inicio-referencia",
  "inicio-base",
  "inicio-vacio",
  "inicio-error",
  "inicio-lanzando",
  "inicio-sin-diseno",
])("la escena %s cumple el protocolo", (scene) => {
  const host = createMockHost(`visual-dark:${scene}`);
  for (const method of [
    "home.get",
    "launcher.get",
    "launcher.resident.get",
  ] as const)
    expect(
      isHostMessage(host({ kind: "request", id: 1, request: { method } })),
      method,
    ).toBe(true);
});

it("con próxima carrera: cuándo, dónde, y un botón que lanza el perfil", async () => {
  const main = await open("inicio-carrera", /^Tu serie sale|^Corres/u);
  expect(
    within(main).getByRole("heading", { name: /^LMGT3 Fixed, a las/u }),
  ).toBeTruthy();
  // Lo que está bien no se dice.
  expect(within(main).queryByText("Programas listos")).toBeNull();
  expect(within(main).queryByText(/overlays? colocados?/u)).toBeNull();
  const launch = button(main, /^Lanzar Ctrl L/u);
  await waitFor(() => expect(launch.disabled).toBe(false));
  fireEvent.click(launch);
  await waitFor(() =>
    expect(
      sent.filter((item) => item.method === "launcher.launchChecked"),
    ).toEqual([expect.objectContaining({ profile: "carrera-lmu" })]),
  );
  // Sigue en Inicio, que cuenta lo que se abre.
  await screen.findByRole("heading", { level: 1, name: /^Abriendo/u });
});
it("con otro perfil elegido lanza ese y no promete Ctrl L", async () => {
  const main = await open("inicio-carrera", /^Tu serie sale|^Corres/u);
  fireEvent.click(button(main, "Lanzar con otro perfil"));
  fireEvent.click(
    await screen.findByRole("menuitem", { name: /^Entreno rápido/u }),
  );
  const launch = await within(main).findByRole<HTMLButtonElement>("button", {
    name: "Lanzar",
  });
  await waitFor(() => expect(launch.disabled).toBe(false));
  fireEvent.click(launch);
  await waitFor(() =>
    expect(sent).toContainEqual(
      expect.objectContaining({
        method: "launcher.launchChecked",
        profile: "entreno-rapido",
      }),
    ),
  );
});
it("elegir otra salida cambia la próxima y su hora", async () => {
  const main = await open("inicio-carrera", /^Tu serie sale|^Corres/u);
  // La hora se lee de la fila: los datos de ejemplo salen en la hora del equipo.
  const rows = (
    await within(main).findAllByRole("button", { name: "Corro esta" })
  ).map((node) => node.closest<HTMLElement>("li"));
  const hour = (node?: HTMLElement | null) =>
    /\d{2}:\d{2}/u.exec(node?.textContent ?? "")?.[0];
  // La primera a otra hora: dos series distintas pueden salir a la vez.
  const now = hour(within(main).getByRole("heading", { level: 1 }));
  const row = rows.find((item) => hour(item) !== now) as HTMLElement;
  const time = hour(row);
  expect(time).toBeTruthy();
  expect(
    within(main).queryByRole("heading", {
      level: 1,
      name: new RegExp(time as string, "u"),
    }),
  ).toBeNull();
  fireEvent.click(button(row, "Corro esta"));
  await within(main).findByRole("heading", {
    name: new RegExp(`, a las ${time}$`, "u"),
  });
  expect(
    screen.getByRole("heading", { level: 1, name: /^Corres/u }),
  ).toBeTruthy();
});
it("se puede dejar programado y quitarlo", async () => {
  const main = await open("inicio-carrera", /^Tu serie sale|^Corres/u);
  const program = await within(main).findByRole<HTMLButtonElement>("button", {
    name: /^Abrir solo a las/u,
  });
  await waitFor(() => expect(program.disabled).toBe(false));
  fireEvent.click(program);
  fireEvent.click(
    await within(main).findByRole("button", { name: /^Se abre solo a las/u }),
  );
  await within(main).findByRole("button", { name: /^Abrir solo a las/u });
  expect(sent.map((item) => item.method)).toEqual(
    expect.arrayContaining(["calendar.launchArm", "calendar.launchCancel"]),
  );
});
it("«Ver la ficha» abre esa salida en el Calendario", async () => {
  const main = await open("inicio-carrera", /^Tu serie sale|^Corres/u);
  fireEvent.click(button(main, "Más sobre esta carrera"));
  fireEvent.click(
    await screen.findByRole("menuitem", { name: "Ver la ficha" }),
  );
  // La ficha ya no es una ventana flotante: va fija a la derecha del Calendario.
  const sheet = await screen.findByRole("region", {
    name: "Ficha de la serie",
  });
  expect(
    within(sheet).getByRole("heading", { name: "LMGT3 Fixed" }),
  ).toBeTruthy();
});
it("sin serie elegida sigue valiendo: se lanza y se elige salida", async () => {
  const main = await open("inicio-sin-serie", "¿Cuándo corres?");
  await waitFor(() =>
    expect(button(main, /^Lanzar Ctrl L/u).disabled).toBe(false),
  );
  expect(
    within(main).getByRole("heading", { name: "Salen ahora" }),
  ).toBeTruthy();
  const [first] = within(main).getAllByRole("button", { name: "Corro esta" });
  fireEvent.click(first);
  await screen.findByRole("heading", { level: 1, name: /^Corres/u });
});
it("sin acceso al calendario lo dice y deja lanzar", async () => {
  const main = await open("inicio-sin-calendario", "Todo listo para correr.");
  expect(
    within(main).getByText("El calendario de carreras está en pruebas"),
  ).toBeTruthy();
  await waitFor(() =>
    expect(button(main, /^Lanzar Ctrl L/u).disabled).toBe(false),
  );
});
it("sin horario vigente lo dice en vez de «no hay más salidas»", async () => {
  vi.setSystemTime(Date.parse("2026-12-24T17:35:00Z"));
  const main = await open("inicio-carrera", "Todo listo para correr.");
  await within(main).findByText("Aún no está el horario de esta semana");
});
it("sin conexión lo dice arriba y sigue con el horario guardado", async () => {
  const main = await open("inicio-sin-conexion", /^Tu serie sale|^Corres/u);
  expect(screen.getByText("Sin conexión")).toBeTruthy();
  expect(
    within(main).getByText(/el horario guardado sigue valiendo/u),
  ).toBeTruthy();
});
it("si falta un programa, el botón grande lleva a arreglarlo", async () => {
  const main = await open("inicio-falta-programa", /^Tu serie sale|^Corres/u);
  expect(
    within(main).queryByRole("button", { name: /^Lanzar Ctrl/u }),
  ).toBeNull();
  expect(within(main).getByText(/^Falta SimHub/u)).toBeTruthy();
  fireEvent.click(within(main).getAllByRole("button", { name: "Arreglar" })[0]);
  await waitFor(() =>
    expect(
      screen
        .getByRole("button", { name: "Lanzador" })
        .getAttribute("aria-current"),
    ).toBe("page"),
  );
  // En las demás secciones, el menú dice cuántas cosas te necesitan.
  expect(document.querySelector(".v-nav-count")?.textContent).toBe("1");
});
it("«Te espera» junta lo pendiente: lo que frena algo, primero", async () => {
  const main = await open("inicio-pendientes", /^Tu serie sale|^Corres/u);
  const section = within(main)
    .getByRole("heading", { name: "Te espera" })
    .closest("section") as HTMLElement;
  await within(section).findByText("¿Instalo la versión 0.0.989?");
  expect(
    [...section.querySelectorAll(".h-row-title")].map((n) => n.textContent),
  ).toEqual([
    "¿Instalo la versión 0.0.989?",
    "OBS Studio no aparece. ¿Lo busco?",
    "¿Te fías del perfil «Liga nocturna»?",
  ]);
  fireEvent.click(button(section, "Instalar"));
  await waitFor(() =>
    expect(sent.map((item) => item.method)).toContain("updates.restart"),
  );
});
it("si falla el lanzamiento dice qué programa y deja reintentar o dejarlo", async () => {
  const main = await open("inicio-fallo", "Le Mans Ultimate no se ha abierto.");
  fireEvent.click(button(main, "Reintentar"));
  await waitFor(() =>
    expect(sent.map((item) => item.method)).toContain(
      "launcher.resident.retry",
    ),
  );
  fireEvent.click(button(main, "Dejarlo así"));
  await screen.findByRole("heading", {
    level: 1,
    name: /^Tu serie sale|^Corres/u,
  });
});
it("una pregunta se responde desde Inicio", async () => {
  const main = await open(
    "inicio-pregunta",
    "CrewChief ya está abierto. ¿Qué hacemos con él?",
  );
  for (const name of ["Reiniciarlo", "Cancelar"]) button(main, name);
  fireEvent.click(button(main, "Usarlo"));
  await waitFor(() =>
    expect(sent).toContainEqual(
      expect.objectContaining({
        method: "launcher.resident.answer",
        target: expect.objectContaining({ action: "reuse", decision: "2" }),
      }),
    ),
  );
});
it("si no se pueden leer los perfiles no se queda cargando", async () => {
  const request = vi.mocked(Client.prototype.request).getMockImplementation();
  vi.mocked(Client.prototype.request).mockImplementation(function (
    this: Client,
    input,
    onSent,
  ) {
    return input.method === "launcher.get"
      ? Promise.reject(new Error("lectura"))
      : (request as typeof this.request).call(this, input, onSent);
  });
  const subscribe = Client.prototype.subscribe;
  vi.spyOn(Client.prototype, "subscribe").mockImplementation(function (
    this: Client,
    topic,
  ) {
    return topic === "launcher" ? () => {} : subscribe.call(this, topic);
  });
  const main = await open("inicio-carrera", /^Tu serie sale|^Corres/u);
  expect(
    within(main).getByText("No se han podido leer tus perfiles"),
  ).toBeTruthy();
  expect(
    within(main).getAllByRole("button", { name: "Arreglar" }),
  ).toBeTruthy();
});
it("en pista no ofrece lanzar", async () => {
  const main = await open("inicio-pista", "Estás en pista.");
  expect(within(main).queryByRole("button", { name: /^Lanzar/u })).toBeNull();
  expect(
    within(main).queryByRole("region", { name: "Antes de salir" }),
  ).toBeNull();
});
it("la primera vez abre el Lanzador con un perfil nuevo ya empezado", async () => {
  const main = await open("inicio-primera", "Dos pasos y a correr.");
  fireEvent.click(button(main, "Crear mi primer perfil"));
  await waitFor(() => expect(drafts.get("launcher.profile")).toBeTruthy());
  expect(sent).toContainEqual({ method: "launcher.profile.get", id: null });
});
it("no pisa un perfil que ya estaba a medias", async () => {
  const main = await open("inicio-primera", "Dos pasos y a correr.");
  const { draft } = editor;
  const existing = { draft, original: draft, revision: "0", stepKeys: [] };
  drafts.set("launcher.profile", existing);
  fireEvent.click(button(main, "Crear mi primer perfil"));
  expect(sent.map((item) => item.method)).not.toContain("launcher.profile.get");
  expect(drafts.get<typeof existing>("launcher.profile")?.draft).toBe(draft);
  drafts.clear();
});

it("«Lo último» está ahora en el Lanzador, en «Últimos arranques»", async () => {
  await open("inicio-carrera", /^Tu serie sale|^Corres/u);
  fireEvent.click(screen.getByRole("button", { name: "Lanzador" }));
  fireEvent.click(
    await screen.findByRole("tab", { name: "Últimos arranques" }),
  );
  await screen.findByRole("heading", { name: "Últimos arranques" });
  expect(
    (await screen.findAllByRole("button", { name: /» abierto/u })).length,
  ).toBeGreaterThan(0);
});
