// @vitest-environment jsdom
// "Colocar en pantalla": la ventana de colocar y lo que cambia en el Hub.
import { CSPProvider } from "@base-ui/react/csp-provider";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeAll, beforeEach, expect, it, vi } from "vitest";
import type { PlaceState } from "../src/contract/place-bridge";
import { HostProvider } from "../src/renderer/app/Host";
import { UiProvider } from "../src/renderer/app/UiState";
import { Client, HostFailure } from "../src/renderer/bridge/client";
import { canvasText } from "../src/renderer/i18n/studio-canvas";
import { studioCatalogText } from "../src/renderer/i18n/studio-catalog";
import { placeText as t } from "../src/renderer/i18n/studio-place";
import { StudioProvider } from "../src/renderer/screens/studio/state";
import { TooltipProvider } from "../src/renderer/ui/Layers";
import { PlaceScreen } from "../src/renderer/ui/studio/PlaceScreen";
import { StudioFocus } from "../src/renderer/ui/studio/StudioFocus";

let cache: QueryClient;
beforeAll(async () => {
  await import("../src/mock/host");
});
beforeEach(() => {
  vi.stubGlobal("matchMedia", () => ({
    matches: false,
    addEventListener() {},
    removeEventListener() {},
  }));
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      unobserve() {}
      disconnect() {}
    },
  );
  vi.stubGlobal(
    "PointerEvent",
    class extends MouseEvent {
      pointerId: number;
      isPrimary = true;
      constructor(type: string, init: PointerEventInit = {}) {
        super(type, init);
        this.pointerId = init.pointerId ?? 1;
      }
    },
  );
  vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockReturnValue(640);
  vi.spyOn(HTMLElement.prototype, "clientHeight", "get").mockReturnValue(360);
  vi.spyOn(HTMLElement.prototype, "offsetWidth", "get").mockReturnValue(640);
  const rect = HTMLElement.prototype.getBoundingClientRect;
  vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(
    function (this: HTMLElement) {
      return this.classList.contains("v-studio-canvas-viewport")
        ? new DOMRect(0, 0, 640, 360)
        : this.classList.contains("v-studio-canvas-plane")
          ? new DOMRect(
              Number.parseFloat(this.style.left),
              Number.parseFloat(this.style.top),
              Number.parseFloat(this.style.width),
              Number.parseFloat(this.style.height),
            )
          : rect.call(this);
    },
  );
  Object.defineProperty(document, "elementFromPoint", {
    configurable: true,
    value: vi.fn(() => document.querySelector(".v-studio-canvas-plane")),
  });
  for (const name of [
    "setPointerCapture",
    "hasPointerCapture",
    "releasePointerCapture",
  ] as const) {
    Object.defineProperty(HTMLElement.prototype, name, {
      configurable: true,
      writable: true,
      value() {},
    });
  }
  const captures = new WeakMap<HTMLElement, number>();
  vi.spyOn(HTMLElement.prototype, "setPointerCapture").mockImplementation(
    function (this: HTMLElement, id: number) {
      captures.set(this, id);
    },
  );
  vi.spyOn(HTMLElement.prototype, "hasPointerCapture").mockImplementation(
    function (this: HTMLElement, id: number) {
      return captures.get(this) === id;
    },
  );
  vi.spyOn(HTMLElement.prototype, "releasePointerCapture").mockImplementation(
    function (this: HTMLElement) {
      captures.delete(this);
    },
  );
});
afterEach(() => {
  cleanup();
  cache?.clear();
  delete window.vantare;
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  window.history.replaceState(null, "", "/");
});

/** Monta con el anfitrión de mentira y luego pone el puente de la aplicación. */
function mount(ui: React.ReactNode, answer: unknown = "opened") {
  window.history.replaceState(null, "", "/?escena=studio-canvas");
  cache = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  render(
    <QueryClientProvider client={cache}>
      <HostProvider>
        <CSPProvider disableStyleElements>
          <TooltipProvider>
            <UiProvider>
              <StudioProvider>{ui}</StudioProvider>
            </UiProvider>
          </TooltipProvider>
        </CSPProvider>
      </HostProvider>
    </QueryClientProvider>,
  );
  const place = vi.fn(async (_command: string) => answer);
  let tell: (state: PlaceState) => void = () => {};
  window.vantare = {
    place,
    onPlace: (receive: (state: PlaceState) => void) => {
      tell = receive;
      return () => {};
    },
  } as unknown as Window["vantare"];
  const sent = (command: string) =>
    place.mock.calls.filter(([name]) => name === command).length;
  return { sent, tell: (state: PlaceState) => act(() => tell(state)) };
}
const move = () =>
  screen.findByRole("button", { name: canvasText.move("Standings") });
const methods = (spy: { mock: { calls: unknown[][] } }, method: string) =>
  spy.mock.calls
    .map(([request]) => request as { method: string })
    .filter((request) => request.method === method);
const pointer = (node: Element, type: string, x: number) =>
  fireEvent(
    node,
    new PointerEvent(type, {
      bubbles: true,
      cancelable: true,
      pointerId: 1,
      button: 0,
      clientX: x,
      clientY: 100,
    }),
  );

it("avisa de que se ha pintado y mueve a escala 1:1", async () => {
  const spy = vi.spyOn(Client.prototype, "request");
  const test = mount(<PlaceScreen />);
  const widget = await move();
  await waitFor(() => expect(test.sent("ready")).toBe(1));
  expect(screen.queryByRole("toolbar", { name: canvasText.tools })).toBeNull();
  pointer(widget, "pointerdown", 100);
  pointer(widget, "pointermove", 130);
  pointer(widget, "pointerup", 130);
  await waitFor(() => expect(methods(spy, "studio.geometry")).toHaveLength(1));
  // 30 píxeles de pantalla son 30 unidades del diseño (48,5 + 30, a entero).
  expect(methods(spy, "studio.geometry")[0]).toMatchObject({
    change: { kind: "move", x: 78 },
  });
});

it("Esc a medias cancela el arrastre; Esc después cierra", async () => {
  const spy = vi.spyOn(Client.prototype, "request");
  const test = mount(<PlaceScreen />);
  const widget = await move();
  await waitFor(() =>
    expect(widget.getAttribute("aria-disabled")).toBe("false"),
  );
  pointer(widget, "pointerdown", 100);
  pointer(widget, "pointermove", 140);
  fireEvent.keyDown(widget, { key: "Escape" });
  expect(test.sent("close")).toBe(0);
  pointer(widget, "pointerup", 140);
  expect(methods(spy, "studio.geometry")).toHaveLength(0);
  fireEvent.keyDown(widget, { key: "Escape" });
  expect(test.sent("close")).toBe(1);
});

it("deshace, rehace y «Listo» cierra", async () => {
  const spy = vi.spyOn(Client.prototype, "request");
  const test = mount(<PlaceScreen />);
  const widget = await move();
  await waitFor(() =>
    expect(widget.getAttribute("aria-disabled")).toBe("false"),
  );
  const undo = screen.getByRole("button", { name: t.undo });
  expect(undo.hasAttribute("disabled")).toBe(true);
  fireEvent.keyDown(widget, { key: "ArrowRight" });
  fireEvent.keyUp(widget, { key: "ArrowRight" });
  await waitFor(() => expect(undo.hasAttribute("disabled")).toBe(false));
  await userEvent.click(undo);
  await waitFor(() => expect(methods(spy, "studio.undo")).toHaveLength(1));
  await waitFor(() =>
    expect(
      screen.getByRole("button", { name: t.redo }).hasAttribute("disabled"),
    ).toBe(false),
  );
  fireEvent.keyDown(window, { key: "y", ctrlKey: true });
  await waitFor(() => expect(methods(spy, "studio.redo")).toHaveLength(1));
  await userEvent.click(screen.getByRole("button", { name: t.done }));
  expect(test.sent("close")).toBe(1);
});

it("si otra ventana ha cambiado el diseño, lo dice y no reenvía", async () => {
  const original = Client.prototype.request;
  let writes = 0;
  vi.spyOn(Client.prototype, "request").mockImplementation(async function (
    this: Client,
    request,
  ) {
    if (request.method !== "studio.geometry")
      return original.call(this, request);
    writes += 1;
    const read = await original.call(this, { method: "studio.get" });
    if (read.method !== "studio.get") throw new Error("lectura");
    throw new HostFailure({ kind: "studioConflict", current: read.value });
  });
  mount(<PlaceScreen />);
  const widget = await move();
  await waitFor(() =>
    expect(widget.getAttribute("aria-disabled")).toBe("false"),
  );
  fireEvent.keyDown(widget, { key: "ArrowRight" });
  fireEvent.keyUp(widget, { key: "ArrowRight" });
  await waitFor(() =>
    expect(screen.getByRole("alert").textContent).toContain(canvasText.changed),
  );
  expect(writes).toBe(1);
});

it("«Colocar en pantalla» pide abrir y, si no puede, dice por qué", async () => {
  const test = mount(<StudioFocus />, "live");
  await screen.findByRole("button", { name: "Standings Visible" });
  await userEvent.click(
    screen.getByRole("button", { name: studioCatalogText.moreLabel }),
  );
  await userEvent.click(
    await screen.findByRole("menuitem", { name: /^Colocar en pantalla/ }),
  );
  await waitFor(() => expect(test.sent("open")).toBe(1));
  await screen.findByText(t.problems.live);
  await userEvent.click(screen.getByRole("button", { name: t.dismiss }));
  expect(screen.queryByText(t.problems.live)).toBeNull();
});

it("mientras se coloca, el lienzo del Hub solo mira y deja terminar", async () => {
  const test = mount(<StudioFocus />);
  await screen.findByRole("button", { name: "Standings Visible" });
  await userEvent.click(screen.getByRole("button", { name: canvasText.open }));
  const widget = await move();
  await waitFor(() =>
    expect(widget.getAttribute("aria-disabled")).toBe("false"),
  );
  test.tell({ open: true });
  expect(widget.getAttribute("aria-disabled")).toBe("true");
  await userEvent.click(screen.getByRole("button", { name: t.finish }));
  expect(test.sent("close")).toBe(1);
  test.tell({ open: false, reason: "monitor" });
  expect(widget.getAttribute("aria-disabled")).toBe("false");
  expect(screen.getByText(t.problems.monitor)).toBeTruthy();
});
