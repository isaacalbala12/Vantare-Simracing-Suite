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
  const [reply, event, marks] = corpus.host;
  expect(isEvent(marks?.event as never)).toBe(true);
  expect(
    isEvent({ topic: "homeMarks", value: { marks: [{ track: "Spa" }] } }),
  ).toBe(false);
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

/** Pasa el tiempo con el Hub abierto: los relojes leen la hora al despertar. */
function travel(time: string) {
  vi.setSystemTime(Date.parse(`2026-10-08T${time}Z`));
  act(() => {
    document.dispatchEvent(new Event("visibilitychange"));
  });
}
const region = (main: HTMLElement, name: string) =>
  within(main).getByRole("region", { name });
const rows = (scope: HTMLElement) =>
  within(scope)
    .getAllByRole("listitem")
    .map((node) => node.textContent?.replace(/\s+/gu, " ").trim());
const timer = () => screen.getByRole("timer");

it("con próxima carrera: cuánto falta, qué está listo y un botón que lanza", async () => {
  const main = await open("inicio-carrera", "LMGT3 Fixed");
  expect(timer().textContent).toBe("25:00");
  expect(within(main).getByText("para entrar")).toBeTruthy();
  const before = region(main, "Antes de salir");
  await within(before).findByText("En carreras cortas no hace falta");
  expect(rows(before)).toEqual([
    "Programas Los 4 están en el PC",
    "Overlays 4 colocados",
    "Estrategia En carreras cortas no hace falta",
    "Aviso 10 min antes",
  ]);
  // El circuito, con tus marcas en él.
  const track = within(main).getByRole("complementary", { name: "Circuito" });
  await waitFor(() =>
    expect(track.textContent).toBe(
      "SebringTu mejor, LMGT32:02.418Última vezhace 12 días",
    ),
  );
  const launch = button(main, /^Lanzar Carrera LMU/u);
  await waitFor(() => expect(launch.disabled).toBe(false));
  fireEvent.click(launch);
  await waitFor(() =>
    expect(
      sent.filter((item) => item.method === "launcher.launchChecked"),
    ).toEqual([expect.objectContaining({ profile: "carrera-lmu" })]),
  );
  // Sigue en Inicio, que ya no ofrece lanzar otra vez.
  await waitFor(() =>
    expect(
      within(main).queryByRole("button", { name: /^Lanzar Carrera/u }),
    ).toBeNull(),
  );
});
it("al lanzar, el foco no se pierde aunque el botón desaparezca", async () => {
  const main = await open("inicio-carrera", "LMGT3 Fixed");
  const launch = button(main, /^Lanzar Carrera LMU/u);
  await waitFor(() => expect(launch.disabled).toBe(false));
  act(() => launch.focus());
  fireEvent.click(launch);
  await waitFor(() => expect(launch.isConnected).toBe(false));
  expect(main.contains(document.activeElement)).toBe(true);
});
it("con otro perfil elegido lanza ese y no promete Ctrl L", async () => {
  const main = await open("inicio-carrera", "LMGT3 Fixed");
  fireEvent.click(button(main, "Cambiar de perfil"));
  fireEvent.click(
    await screen.findByRole("menuitem", { name: /^Entreno rápido/u }),
  );
  const launch = await within(main).findByRole<HTMLButtonElement>("button", {
    name: "Lanzar Entreno rápido",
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
const row = (main: HTMLElement, name: string) => {
  const rows = within(main)
    .getAllByRole("button", { name })
    .map((node) => node.closest("li") as HTMLElement);
  // Una sola fila por serie y día.
  expect(rows.filter((item) => !item.querySelector("time small"))).toHaveLength(
    1,
  );
  return rows[0] as HTMLElement;
};
/** Abre las horas de una fila y devuelve las del menú. */
async function hours(main: HTMLElement, name: string) {
  fireEvent.click(button(row(main, name), `Elegir a qué hora de ${name}`));
  return screen.findAllByRole("menuitem");
}
const entry = (main: HTMLElement) =>
  within(main).getByText("Entras").closest("li")?.textContent;

it("elegir otra salida cambia la carrera de arriba", async () => {
  const main = await open("inicio-carrera", "LMGT3 Fixed");
  const [first] = await hours(main, "WEC Weekly");
  fireEvent.click(first as HTMLElement);
  await within(main).findByRole("heading", { level: 1, name: "WEC Weekly" });
});
it("una fila por serie con todas sus horas, sin repetir la elegida", async () => {
  const main = await open("inicio-carrera", "LMGT3 Fixed");
  const line = () =>
    row(main, "LMGT3 Fixed").textContent?.replace(/\s+/gu, " ");
  expect(line()).toContain(
    `La misma, luego ${clock("18:15")}, ${clock("18:30")} y más`,
  );
  const items = await hours(main, "LMGT3 Fixed");
  const times = items.map((item) => item.textContent?.trim());
  expect(times.length).toBeGreaterThan(3);
  // La de arriba no vuelve a salir abajo.
  expect(times).not.toContain(clock("18:00"));
  fireEvent.click(
    items.find((item) => item.textContent?.trim() === clock("18:15")) as Node,
  );
  await waitFor(() => expect(entry(main)).toContain(clock("18:15")));
  expect(line()).not.toContain(clock("18:15"));
  expect(line()).toContain(clock("18:00"));
});
it("lo resuelto en «Pendiente» se desvanece antes de irse", async () => {
  const main = await open("inicio-pendientes", "LMGT3 Fixed");
  const pending = region(main, "Pendiente en el Hub");
  const missing = () =>
    within(pending).queryByText("OBS Studio no aparece")?.closest("li");
  await within(pending).findByText("OBS Studio no aparece");
  fireEvent.click(button(pending, "Buscar: OBS Studio no aparece"));
  await waitFor(() => expect(missing()?.dataset.leaving).toBe("true"));
  await waitFor(() => expect(missing()).toBeUndefined());
});
it("con tu foto, el circuito la enseña con su nombre", async () => {
  // Con el equipo cargado, la sección tarda en llegar más de lo que se espera.
  await import("../src/renderer/screens/launcher/entry");
  await open("inicio-carrera", "LMGT3 Fixed");
  // El anfitrión ya está conectado: esto solo pone las fotos.
  window.vantare = {
    photos: async () => ({ id: "a".repeat(32), choice: "chosen" }),
  } as unknown as Window["vantare"];
  try {
    fireEvent.click(screen.getByRole("button", { name: "Lanzador" }));
    await screen.findByRole("tab", { name: "Últimos arranques" });
    fireEvent.click(screen.getByRole("button", { name: "Inicio" }));
    await screen.findByRole("heading", { level: 1, name: "LMGT3 Fixed" });
    const photo = await screen.findByRole("img", {
      name: "Tu captura de LMU",
    });
    const panel = photo.closest("aside") as HTMLElement;
    expect(panel.dataset.kind).toBe("photo");
    expect(panel.textContent).toContain("SebringTu mejor, LMGT32:02.418");
    expect(panel.querySelector("svg")).toBeNull();
  } finally {
    delete (window as { vantare?: unknown }).vantare;
  }
});
it("se puede dejar programado y quitarlo", async () => {
  const main = await open("inicio-carrera", "LMGT3 Fixed");
  const program = await within(main).findByRole<HTMLButtonElement>("button", {
    name: `Abrir solo a las ${clock("17:57")}`,
  });
  await waitFor(() => expect(program.disabled).toBe(false));
  fireEvent.click(program);
  fireEvent.click(
    await within(main).findByRole("button", { name: "No abrir solo" }),
  );
  await within(main).findByRole("button", { name: /^Abrir solo a las/u });
  expect(sent.map((item) => item.method)).toEqual(
    expect.arrayContaining(["calendar.launchArm", "calendar.launchCancel"]),
  );
});
it("el nombre de una salida abre su ficha en el Calendario", async () => {
  // La sección se carga al entrar; aquí, antes, para no medir cuánto tarda.
  await import("../src/renderer/screens/calendar/entry");
  const main = await open("inicio-carrera", "LMGT3 Fixed");
  fireEvent.click(
    within(main).getAllByRole("button", {
      name: "WEC Weekly",
    })[0] as HTMLElement,
  );
  const sheet = await screen.findByRole("region", {
    name: "Ficha de la serie",
  });
  expect(
    within(sheet).getByRole("heading", { name: "WEC Weekly" }),
  ).toBeTruthy();
});
it("el último minuto va en rojo", async () => {
  await open("inicio-carrera", "LMGT3 Fixed");
  expect(timer().dataset.hot).toBeUndefined();
  travel("17:59:28");
  expect(timer().textContent).toBe("0:32");
  expect(timer().dataset.hot).toBe("true");
});
it("la carrera se queda hasta que arranca y dice hasta cuándo se entra", async () => {
  const main = await open("inicio-carrera", "LMGT3 Fixed");
  travel("18:02:30");
  expect(
    within(main).getByRole("heading", { level: 1, name: "LMGT3 Fixed" }),
  ).toBeTruthy();
  expect(timer().textContent).toBe("8:30");
  const until = `para que arranque. Puedes entrar hasta las ${clock("18:09")}`;
  within(main).getByText(until);
  // Ya no hay aviso que poner ni nada que programar.
  expect(within(main).queryByText("Aviso")).toBeNull();
  expect(
    within(main).queryByRole("button", { name: /^Abrir solo/u }),
  ).toBeNull();
  // Las listas no repiten salidas que ya han pasado.
  expect(
    [...main.querySelectorAll("time")].map((node) => node.textContent),
  ).not.toContain(clock("18:00"));
  travel("18:08:59");
  within(main).getByText(until);
  // LMU cierra la entrada dos minutos antes de la carrera.
  travel("18:09:00");
  within(main).getByText("para que arranque. Ya no se puede entrar");
  travel("18:11:00");
  await waitFor(() => expect(timer().textContent).not.toBe("0:00"));
  expect(main.textContent).not.toMatch(/se puede entrar/u);
});
it("a más de un día dice el día y cuánto falta", async () => {
  const main = await open("inicio-dias", "10 Hours of Road Atlanta");
  expect(timer().textContent).toBe("Sábado");
  within(main).getByText("Faltan 1 día y 22 h");
  // Sin trazado ni foto, el hueco del circuito desaparece.
  expect(
    within(main).queryByRole("complementary", { name: "Circuito" }),
  ).toBeNull();
  // Sin más salidas de tus series, salen las de todas.
  expect(
    within(main).getByRole("heading", { name: "Otras salidas" }),
  ).toBeTruthy();
});
it("lo que falta se dice en su fila, con su botón", async () => {
  const main = await open("inicio-preparar", "WEC Weekly");
  const before = region(main, "Antes de salir");
  await within(before).findByText("Sin plan para 1 h 40 min");
  within(before).getByText("Ninguno colocado");
  within(before).getByText("No te avisamos de esta");
  button(before, "Colocar: Overlays");
  button(before, "Avisarme: Aviso");
  fireEvent.click(button(before, "Preparar: Estrategia"));
  await waitFor(() =>
    expect(
      screen
        .getByRole("button", { name: "Estrategia" })
        .getAttribute("aria-current"),
    ).toBe("page"),
  );
});
it("un plan hecho con otros datos se dice y se revisa", async () => {
  const main = await open("inicio-plan-anticuado", "LMGT3 Fixed");
  const before = region(main, "Antes de salir");
  await within(before).findByText("El plan es de otros datos");
  button(before, "Revisar: Estrategia");
});
it("lo del Hub va en «Pendiente en el Hub», no arriba", async () => {
  const main = await open("inicio-pendientes", "LMGT3 Fixed");
  const pending = region(main, "Pendiente en el Hub");
  await within(pending).findByText("Versión 0.0.989 lista");
  expect(
    [...pending.querySelectorAll("li b")].map((node) => node.textContent),
  ).toEqual([
    "Versión 0.0.989 lista",
    "OBS Studio no aparece",
    "«Liga nocturna», sin revisar",
  ]);
  expect(region(main, "Antes de salir").textContent).not.toMatch(/OBS|Liga/u);
  fireEvent.click(button(pending, /^Instalar/u));
  await waitFor(() =>
    expect(sent.map((item) => item.method)).toContain("updates.restart"),
  );
});
it("si falta un programa lo busca, y si no aparece lleva al perfil", async () => {
  const main = await open("inicio-falta-programa", "LMGT3 Fixed");
  within(region(main, "Antes de salir")).getByText("SimHub no aparece");
  // Una sola vez: ni en «Pendiente en el Hub» ni en otro sitio.
  expect(within(main).getAllByText("SimHub no aparece")).toHaveLength(1);
  expect(within(main).queryByRole("button", { name: /^Lanzar/u })).toBeNull();
  fireEvent.click(button(main, "Buscar SimHub"));
  fireEvent.click(
    await within(main).findByRole("button", { name: "Arreglar" }),
  );
  expect(sent.map((item) => item.method)).toContain("launcher.scan");
  await waitFor(() =>
    expect(
      screen
        .getByRole("button", { name: "Lanzador" })
        .getAttribute("aria-current"),
    ).toBe("page"),
  );
  expect(document.querySelector(".v-nav-count")?.textContent).toBe("1");
});
it("si falla el lanzamiento la lista dice cuál y deja reintentar o seguir", async () => {
  const main = await open("inicio-fallo", "LMGT3 Fixed");
  within(region(main, "Carrera LMU")).getByText("No se ha abierto");
  fireEvent.click(button(main, "Reintentar Le Mans Ultimate"));
  await waitFor(() =>
    expect(sent.map((item) => item.method)).toContain(
      "launcher.resident.retry",
    ),
  );
  fireEvent.click(button(main, "Seguir sin él"));
  await within(main).findByRole("region", { name: "Antes de salir" });
});
it("una pregunta se responde desde Inicio", async () => {
  const main = await open("inicio-pregunta", "LMGT3 Fixed");
  within(region(main, "Abriendo Carrera LMU")).getByText("Ya estaba abierto");
  for (const name of ["Cerrarlo y reabrir", "Cancelar"]) button(main, name);
  fireEvent.click(button(main, "Usar el que está abierto"));
  await waitFor(() =>
    expect(sent).toContainEqual(
      expect.objectContaining({
        method: "launcher.resident.answer",
        target: expect.objectContaining({ action: "reuse", decision: "2" }),
      }),
    ),
  );
});
it("con el juego abierto se mueven los overlays en vez de lanzar", async () => {
  const main = await open("inicio-abierto", "LMGT3 Fixed");
  within(region(main, "Antes de salir")).getByText("Abiertos los 4");
  button(main, "Mover overlays");
  expect(within(main).queryByRole("button", { name: /^Lanzar/u })).toBeNull();
});
it("bajo el circuito, tu mejor vuelta y la última vez", async () => {
  const main = await open("inicio-pista", "Sebring International Raceway");
  const track = within(main).getByRole("complementary", { name: "Circuito" });
  await within(track).findByText("2:02.418");
  expect(track.textContent).toBe(
    "Tu mejor, LMGT32:02.418Última vezhace 12 días",
  );
});
it("en pista no ofrece lanzar ni preparar", async () => {
  const main = await open("inicio-pista", "Sebring International Raceway");
  expect(within(main).queryByRole("button", { name: /^Lanzar/u })).toBeNull();
  const during = region(main, "Mientras ruedas");
  within(during).getByText("Se están grabando");
  await within(main).findByRole("heading", { name: "Cuando acabes" });
});
it("sin serie elegida sigue valiendo: se lanza y se elige salida", async () => {
  const main = await open("inicio-sin-serie", "¿Cuándo corres?");
  await waitFor(() =>
    expect(button(main, /^Lanzar Carrera LMU/u).disabled).toBe(false),
  );
  expect(
    within(main).getByRole("heading", { name: "Salen ahora" }),
  ).toBeTruthy();
  fireEvent.click(
    within(main).getAllByRole("button", {
      name: /^Elegir /u,
    })[0] as HTMLElement,
  );
  // Si la fila tiene varias horas, se elige una.
  const [first] = screen.queryAllByRole("menuitem");
  if (first) fireEvent.click(first);
  await waitFor(() => expect(screen.queryByRole("timer")).toBeTruthy());
});
it("sin acceso al calendario enseña tus perfiles y deja lanzar", async () => {
  const main = await open("inicio-sin-calendario", "Todo listo para correr");
  within(main).getByText(
    "No se ha podido comprobar tu acceso. Míralo en Cuenta.",
  );
  fireEvent.click(button(main, "Elegir Entreno rápido"));
  await within(main).findByRole("button", { name: "Lanzar Entreno rápido" });
});
it("sin horario vigente lo dice en vez de «no hay más salidas»", async () => {
  const main = await open("inicio-sin-horario", "Todo listo para correr");
  within(main).getByText(
    "El horario de esta semana aún no está. Se busca solo.",
  );
  within(main).getByRole("heading", { name: "Tus perfiles" });
});
it("sin conexión lo dice y sigue con el horario guardado", async () => {
  const main = await open("inicio-sin-conexion", "LMGT3 Fixed");
  expect(screen.getByText("Sin conexión")).toBeTruthy();
  within(main).getByText("Horario guardado");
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
  const main = await open("inicio-carrera", "LMGT3 Fixed");
  within(region(main, "Antes de salir")).getByText(
    "No se han podido leer tus perfiles",
  );
  button(main, "Arreglar");
});
it("la primera vez lleva sus dos pasos en la lista y empieza un perfil nuevo", async () => {
  const main = await open("inicio-primera", "Dos pasos y a correr");
  const before = region(main, "Antes de salir");
  button(before, "Elegir: Overlays");
  fireEvent.click(button(before, "Crear perfil: Perfil"));
  await waitFor(() => expect(drafts.get("launcher.profile")).toBeTruthy());
  expect(sent).toContainEqual({ method: "launcher.profile.get", id: null });
});
it("no pisa un perfil que ya estaba a medias", async () => {
  const main = await open("inicio-primera", "Dos pasos y a correr");
  const { draft } = editor;
  const existing = { draft, original: draft, revision: "0", stepKeys: [] };
  drafts.set("launcher.profile", existing);
  fireEvent.click(button(main, "Crear perfil: Perfil"));
  expect(sent.map((item) => item.method)).not.toContain("launcher.profile.get");
  expect(drafts.get<typeof existing>("launcher.profile")?.draft).toBe(draft);
  drafts.clear();
});

it("«Lo último» está ahora en el Lanzador, en «Últimos arranques»", async () => {
  await open("inicio-carrera", "LMGT3 Fixed");
  fireEvent.click(screen.getByRole("button", { name: "Lanzador" }));
  fireEvent.click(
    await screen.findByRole("tab", { name: "Últimos arranques" }),
  );
  await screen.findByRole("heading", { name: "Últimos arranques" });
  expect(
    (await screen.findAllByRole("button", { name: /» abierto/u })).length,
  ).toBeGreaterThan(0);
});
