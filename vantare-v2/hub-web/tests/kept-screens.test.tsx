// @vitest-environment jsdom
// Volver a una pantalla visitada enseña al momento lo último que tenía (#3049).
import { CSPProvider } from "@base-ui/react/csp-provider";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  act,
  cleanup,
  fireEvent,
  render,
  renderHook,
  screen,
  within,
} from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { Request } from "../src/contract/generated/contract";
import { AccountProvider } from "../src/renderer/app/AccountState";
import { type Drafts, useDrafts } from "../src/renderer/app/drafts";
import { HostProvider } from "../src/renderer/app/Host";
import { useKept } from "../src/renderer/app/kept";
import { PilotProvider } from "../src/renderer/app/PilotState";
import {
  SectionChromeProvider,
  SectionTabsSlot,
} from "../src/renderer/app/SectionChrome";
import { SettingsProvider } from "../src/renderer/app/SettingsState";
import { Shell } from "../src/renderer/app/Shell";
import type { Section } from "../src/renderer/app/sections";
import { UiProvider, useUi } from "../src/renderer/app/UiState";
import { Client, HostFailure } from "../src/renderer/bridge/client";
import { calendarHubText } from "../src/renderer/i18n/calendarHub";
import { engineer as engineerText } from "../src/renderer/i18n/engineer.es";
import { keptText } from "../src/renderer/i18n/kept.es";
import { launcherText } from "../src/renderer/i18n/launcher";
import StudioEntry from "../src/renderer/screens/studio/entry";
import { ReportsProvider } from "../src/renderer/screens/testing/ReportsState";
import Engineer from "../src/renderer/ui/engineer/Engineer";
import {
  ToastProvider,
  ToastViewport,
  TooltipProvider,
} from "../src/renderer/ui/Layers";
import { WindowDialogProvider } from "../src/renderer/ui/WindowDialog";

/** Qué peticiones se quedan sin contestar (o fallan) a partir de ahora. */
let hang: (method: Request["method"]) => boolean;
let fail: (method: Request["method"]) => boolean;
let navigate: (section: Section) => void;
let drafts: Drafts;

beforeEach(() => {
  hang = () => false;
  fail = () => false;
  for (const name of ["ResizeObserver", "IntersectionObserver"])
    vi.stubGlobal(
      name,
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
  const request = Client.prototype.request;
  vi.spyOn(Client.prototype, "request").mockImplementation(function (
    this: Client,
    input,
    onSent,
    signal,
  ) {
    if (hang(input.method)) return new Promise<never>(() => {});
    if (fail(input.method))
      return Promise.reject(new HostFailure({ kind: "io" }));
    return request.call(this, input, onSent, signal);
  });
});
afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  window.history.replaceState(null, "", "/");
});

function Probe() {
  navigate = useUi((state) => state.navigate);
  drafts = useDrafts();
  return null;
}
function frame(scene: string, children: ReactNode) {
  window.history.replaceState(null, "", `/?escena=${scene}`);
  const cache = new QueryClient({
    defaultOptions: {
      queries: { retry: false, staleTime: Number.POSITIVE_INFINITY },
      mutations: { retry: false },
    },
  });
  return (child: ReactNode = children) => (
    <QueryClientProvider client={cache}>
      <HostProvider>
        <UiProvider>
          <CSPProvider disableStyleElements>
            <TooltipProvider delay={0}>
              <ToastProvider>
                <WindowDialogProvider>
                  <Probe />
                  {child}
                  <ToastViewport closeLabel="Cerrar" />
                </WindowDialogProvider>
              </ToastProvider>
            </TooltipProvider>
          </CSPProvider>
        </UiProvider>
      </HostProvider>
    </QueryClientProvider>
  );
}
/** El Hub entero. */
async function hub(scene: string) {
  render(
    frame(
      scene,
      <SettingsProvider>
        <AccountProvider>
          <PilotProvider>
            <ReportsProvider>
              <Shell />
            </ReportsProvider>
          </PilotProvider>
        </AccountProvider>
      </SettingsProvider>,
    )(),
  );
  await screen.findByRole("main");
}
/** Una pantalla sola, que se puede quitar y volver a poner. */
function alone(scene: string, node: ReactNode) {
  const tree = frame(
    scene,
    <SectionChromeProvider>
      <SectionTabsSlot />
      {node}
    </SectionChromeProvider>,
  );
  const ui = render(tree());
  return {
    leave: () => ui.rerender(tree(null)),
    back: () => ui.rerender(tree()),
  };
}
const main = () => screen.getByRole("main");
const go = (section: Section) => act(() => navigate(section));
const wait = (check: () => void) => vi.waitFor(check, { timeout: 15000 });
const has = (text: string) => () => expect(main().textContent).toContain(text);
/** Sale a Novedades y espera a que la pantalla haya desaparecido. */
async function leave(gone: string) {
  go("roadmap");
  await wait(() => expect(main().textContent).not.toContain(gone));
}

it("Inicio vuelve con lo que tenía, sin esperar al anfitrión", async () => {
  await hub("visual-dark:inicio-carrera");
  go("home");
  await wait(has("Overlays 4 colocados"));
  await leave("Overlays 4 colocados");
  hang = (method) => method === "home.get";
  go("home");
  expect(main().textContent).toContain("Overlays 4 colocados");
}, 40000);

it("Calendario vuelve con el horario y la pestaña", async () => {
  await hub("visual-dark:calendar-reference");
  go("calendar");
  const events = () =>
    screen.getByRole("tab", { name: calendarHubText.tabs.events });
  await wait(() => expect(events()).toBeTruthy());
  fireEvent.click(events());
  const page = () => main().querySelector<HTMLElement>(".h-page");
  await wait(() => expect(main().textContent?.length).toBeGreaterThan(200));
  const before = main().textContent;
  const scroller = page() as HTMLElement;
  scroller.scrollTop = 120;
  fireEvent.scroll(scroller);
  go("roadmap");
  await wait(() => expect(main().textContent).not.toBe(before));
  hang = (method) => method.startsWith("calendar.");
  go("calendar");
  expect(events().getAttribute("aria-selected")).toBe("true");
  expect(main().textContent).toBe(before);
  await wait(() => expect(page()?.scrollTop).toBe(120));
}, 40000);

it("Lanzador vuelve a Aplicaciones con su lista y su búsqueda", async () => {
  await hub("visual-dark:launcher-aplicaciones");
  go("launcher");
  const tab = () =>
    screen.getByRole("tab", { name: launcherText.applications });
  await wait(() => expect(tab()).toBeTruthy());
  fireEvent.click(tab());
  await wait(() =>
    expect(within(main()).getAllByRole("row").length).toBeGreaterThan(1),
  );
  fireEvent.change(within(main()).getByRole("searchbox"), {
    target: { value: "crew" },
  });
  const rows = within(main()).getAllByRole("row").length;
  await leave("CrewChief");
  hang = (method) => method === "launcher.catalog";
  go("launcher");
  expect(tab().getAttribute("aria-selected")).toBe("true");
  expect(within(main()).getByRole<HTMLInputElement>("searchbox").value).toBe(
    "crew",
  );
  expect(within(main()).getAllByRole("row")).toHaveLength(rows);
}, 40000);

const widgets = () => document.querySelectorAll("[data-widget]").length;

it("Studio vuelve con sus widgets; si el refresco falla, los conserva y lo dice", async () => {
  const studio = alone("visual-dark:studio-base", <StudioEntry />);
  await wait(() => expect(widgets()).toBeGreaterThan(0));
  const count = widgets();
  studio.leave();
  expect(widgets()).toBe(0);
  fail = (method) => method === "studio.get";
  studio.back();
  expect(widgets()).toBe(count);
  // Cuando ha contestado mal siguen ahí.
  await act(() => new Promise((resolve) => setTimeout(resolve, 50)));
  expect(widgets()).toBe(count);
}, 40000);

it("al cambiar de persona no queda nada de la anterior", async () => {
  const studio = alone("visual-dark:studio-base", <StudioEntry />);
  await wait(() => expect(widgets()).toBeGreaterThan(0));
  studio.leave();
  // Lo que hace la sesión de cuenta al cambiar de persona (AccountSession).
  act(() => drafts.clear());
  hang = (method) => method === "studio.get";
  studio.back();
  expect(widgets()).toBe(0);
}, 40000);

it("Ingeniero enseña la carrera anterior hasta que llega la elegida", async () => {
  alone("ingeniero-encendido", <Engineer />);
  fireEvent.click(
    await screen.findByRole("tab", { name: engineerText.saidTab }),
  );
  const title = () =>
    screen.getByRole("heading", { name: /Spa-Francorchamps/ }).textContent;
  await wait(() => expect(title()).toBeTruthy());
  const before = title();
  hang = (method) => method === "engineer.history.get";
  fireEvent.click(screen.getByRole("button", { name: engineerText.otherRace }));
  const items = await screen.findAllByRole("menuitem");
  fireEvent.click(items[1] as HTMLElement);
  await act(() => new Promise((resolve) => setTimeout(resolve, 50)));
  expect(screen.queryByText(engineerText.loading)).toBeNull();
  expect(title()).toBe(before);
}, 40000);

it("si el refresco falla se dice y se conserva lo anterior", async () => {
  await hub("visual-dark:inicio-carrera");
  go("home");
  await wait(has("Overlays 4 colocados"));
  await leave("Overlays 4 colocados");
  fail = (method) => method === "home.get";
  go("home");
  // El aviso se pinta y además se anuncia: sale dos veces.
  await screen.findAllByText(keptText.refreshFailed);
  expect(main().textContent).toContain("Overlays 4 colocados");
}, 40000);

it("una respuesta de la persona anterior ya no escribe", () => {
  const cache = new QueryClient();
  const hook = renderHook(
    () => ({ drafts: useDrafts(), kept: useKept("prueba", "vacio") }),
    {
      wrapper: ({ children }) => (
        <QueryClientProvider client={cache}>{children}</QueryClientProvider>
      ),
    },
  );
  act(() => hook.result.current.kept[1]("de la primera"));
  const late = hook.result.current.kept[1];
  act(() => hook.result.current.drafts.clear());
  act(() => late("llega tarde"));
  expect(hook.result.current.kept[0]).toBe("vacio");
  expect(hook.result.current.drafts.memory.get("prueba")).toBeUndefined();
});
