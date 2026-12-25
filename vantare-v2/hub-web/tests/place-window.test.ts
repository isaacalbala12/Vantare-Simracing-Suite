import { EventEmitter } from "node:events";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  isPlaceId,
  matchDisplay,
  type OverlayMonitor,
  PLACE_TIMEOUT_MS,
  type PlaceDisplay,
  placement,
  placeRelay,
  sharedTopics,
} from "../src/main/place";

/** Un monitor de 1920 × 1080 lógicos con la escala de Windows dada. */
const display = (id: number, x: number, scale: number): PlaceDisplay => ({
  id,
  scaleFactor: scale,
  // Electron y el núcleo pueden discrepar en DIP; lo que casa es físico/escala.
  bounds: { x: id * 1000, y: 0, width: 1920, height: 1080 },
  physical: {
    x: x * scale,
    y: 0,
    width: 1920 * scale,
    height: 1080 * scale,
  },
});
const at = (x: number): OverlayMonitor => ({
  x,
  y: 0,
  width: 1920,
  height: 1080,
});

class FakeWindow extends EventEmitter {
  webContents = new EventEmitter();
  dead = false;
  shown = false;
  focused = 0;
  show = () => {
    this.shown = true;
  };
  focus = () => {
    this.focused += 1;
  };
  destroy = () => {
    this.dead = true;
    this.emit("closed");
  };
  isDestroyed = () => this.dead;
}

function setup(
  options: {
    monitor?: OverlayMonitor | null;
    displays?: PlaceDisplay[];
    answer?: boolean;
  } = {},
) {
  const screen = new EventEmitter();
  const windows: FakeWindow[] = [];
  const state = { live: false };
  const create = vi.fn((_bounds: unknown) => {
    const window = new FakeWindow();
    windows.push(window);
    return window;
  });
  const changed = vi.fn();
  const refocus = vi.fn();
  const place = placement<FakeWindow>({
    displays: () => options.displays ?? [display(1, 0, 1)],
    screen: screen as never,
    askMonitor: (receive) => {
      if (options.answer !== false)
        queueMicrotask(() =>
          receive(options.monitor === undefined ? at(0) : options.monitor),
        );
      return () => {};
    },
    create,
    live: () => state.live,
    changed,
    refocus,
  });
  const open = async () => {
    const result = await place.open();
    return { result, window: windows[0] };
  };
  return { place, screen, windows, state, create, changed, refocus, open };
}

beforeEach(() => {
  vi.useFakeTimers();
});
afterEach(() => {
  vi.useRealTimers();
});

describe("el monitor", () => {
  it.each([1, 1.25, 1.5])("casa el secundario con escala %s", async (scale) => {
    const displays = [display(1, 0, 1), display(2, 1920, scale)];
    expect(matchDisplay(at(1920), displays)?.id).toBe(2);
    const test = setup({ monitor: at(1920), displays });
    expect((await test.open()).result).toBe("opened");
    // En DIP, lo que Electron entiende; no se supone el principal.
    expect(test.create).toHaveBeenCalledWith(displays[1].bounds);
    test.place.close("done");
  });

  it("sin monitor, o sin uno que case, no abre nada", async () => {
    for (const monitor of [null, at(5000)]) {
      const test = setup({ monitor });
      expect((await test.open()).result).toBe("noMonitor");
      expect(test.create).not.toHaveBeenCalled();
    }
  });

  it("si el núcleo no contesta, no se queda esperando", async () => {
    const test = setup({ answer: false });
    const opening = test.place.open();
    await vi.advanceTimersByTimeAsync(2000);
    expect(await opening).toBe("noMonitor");
  });

  it.each([
    ["display-removed", []],
    ["display-metrics-changed", [["bounds"]]],
    ["display-metrics-changed", [["scaleFactor"]]],
  ])("%s cierra y lo dice", async (event, extra) => {
    const test = setup();
    const { window } = await test.open();
    test.screen.emit(event, {}, { id: 9 }, ...extra);
    test.screen.emit("display-metrics-changed", {}, { id: 1 }, ["workArea"]);
    expect(window.dead).toBe(false);
    test.screen.emit(event, {}, { id: 1 }, ...extra);
    expect(window.dead).toBe(true);
    expect(test.changed).toHaveBeenLastCalledWith({
      open: false,
      reason: "monitor",
    });
    expect(test.screen.listenerCount(event)).toBe(0);
  });
});

describe("nunca se queda robando el ratón", () => {
  it("en pista no abre", async () => {
    const test = setup();
    test.state.live = true;
    expect((await test.open()).result).toBe("live");
    expect(test.create).not.toHaveBeenCalled();
  });

  it("si la pista llega mientras pregunta el monitor, no abre", async () => {
    const test = setup();
    const opening = test.place.open();
    test.state.live = true;
    expect(await opening).toBe("live");
    expect(test.create).not.toHaveBeenCalled();
  });

  it("al salir a pista se cierra sin llevarse el foco del juego", async () => {
    const test = setup();
    const { window } = await test.open();
    test.place.ready();
    test.place.close("live");
    expect(window.dead).toBe(true);
    expect(test.refocus).not.toHaveBeenCalled();
    expect(test.changed).toHaveBeenLastCalledWith({
      open: false,
      reason: "live",
    });
  });

  it("no se enseña hasta pintarse, y a los 5 s sin pintar se cierra", async () => {
    const test = setup();
    const { window } = await test.open();
    expect(window.shown).toBe(false);
    // Un latido antes de pintarse no alarga el plazo.
    await vi.advanceTimersByTimeAsync(PLACE_TIMEOUT_MS - 1000);
    test.place.beat();
    await vi.advanceTimersByTimeAsync(1000);
    expect(window.dead).toBe(true);
    expect(test.changed).toHaveBeenLastCalledWith({
      open: false,
      reason: "failed",
    });
    expect(test.refocus).toHaveBeenCalledOnce();
  });

  it("pintada, vive con el latido y muere 5 s después del último", async () => {
    const test = setup();
    const { window } = await test.open();
    test.place.ready();
    expect(window.shown).toBe(true);
    for (let beats = 0; beats < 10; beats++) {
      await vi.advanceTimersByTimeAsync(PLACE_TIMEOUT_MS - 100);
      test.place.beat();
    }
    expect(window.dead).toBe(false);
    await vi.advanceTimersByTimeAsync(PLACE_TIMEOUT_MS);
    expect(window.dead).toBe(true);
  });

  it.each([
    ["render-process-gone", []],
    ["unresponsive", []],
    ["did-fail-load", [{}, -105, "x", "app://hub/", true]],
  ])("%s la cierra en el acto", async (event, args) => {
    const test = setup();
    const { window } = await test.open();
    window.webContents.emit(event, ...args);
    expect(window.dead).toBe(true);
    expect(test.changed).toHaveBeenLastCalledWith({
      open: false,
      reason: "failed",
    });
  });

  it("Listo y Alt+F4 la cierran y el foco vuelve al Hub", async () => {
    for (const how of ["done", "system"]) {
      const test = setup();
      const { window } = await test.open();
      const release = vi.fn();
      test.place.holds(release);
      if (how === "done") test.place.close("done");
      else window.destroy();
      expect(release).toHaveBeenCalledOnce();
      expect(test.refocus).toHaveBeenCalledOnce();
      expect(test.changed).toHaveBeenCalledTimes(2);
      expect(test.place.window()).toBeUndefined();
    }
  });

  it("solo hay una ventana", async () => {
    const test = setup();
    await Promise.all([test.place.open(), test.place.open()]);
    await test.place.open();
    expect(test.create).toHaveBeenCalledOnce();
  });
});

describe("lo que puede pedir", () => {
  function relay() {
    const port = Object.assign(new EventEmitter(), {
      postMessage: vi.fn(),
      start: vi.fn(),
      close: vi.fn(),
    });
    const send = vi.fn();
    let receive: (message: never) => void = () => {};
    const unlisten = vi.fn();
    const shared = sharedTopics();
    const release = placeRelay({
      port,
      send,
      listen: (listener) => {
        receive = listener as never;
        return unlisten;
      },
      shared,
    });
    const post = (data: unknown) => port.emit("message", { data });
    const emit = (message: unknown) => receive(message as never);
    return { port, send, post, emit, shared, release, unlisten };
  }

  it("lee, mueve y deshace con sus propios números", () => {
    const test = relay();
    test.post({
      kind: "request",
      id: 1,
      request: { method: "studio.undo", baseRevision: "a".repeat(64) },
    });
    const sent = test.send.mock.calls[0][0];
    expect(isPlaceId(sent.id)).toBe(true);
    test.emit({ kind: "failure", id: sent.id, error: { kind: "busy" } });
    expect(test.port.postMessage).toHaveBeenLastCalledWith({
      kind: "failure",
      id: 1,
      error: { kind: "busy" },
    });
    // La respuesta a una petición del Hub no es suya.
    test.emit({ kind: "failure", id: 1, error: { kind: "busy" } });
    expect(test.port.postMessage).toHaveBeenCalledTimes(1);
  });

  it("nada más llega al núcleo", () => {
    const test = relay();
    test.post({
      kind: "request",
      id: 2,
      request: {
        method: "studio.remove",
        id: "widget-1",
        baseRevision: "a".repeat(64),
      },
    });
    test.post({ kind: "request", id: 3, request: { method: "window.close" } });
    test.post({ kind: "closeAnswer", allow: true });
    test.post({ kind: "subscribe", topic: "windowState" });
    expect(test.send).not.toHaveBeenCalled();
  });

  it("no deja sin avisos a la otra ventana al irse", () => {
    const test = relay();
    test.shared.pass("hub", { kind: "subscribe", topic: "core" });
    test.post({ kind: "subscribe", topic: "core" });
    test.post({ kind: "subscribe", topic: "studio" });
    test.send.mockClear();
    test.release();
    expect(test.send.mock.calls).toEqual([
      [{ kind: "unsubscribe", topic: "studio" }],
    ]);
    expect(test.unlisten).toHaveBeenCalledOnce();
    // Y el Hub no se la quita a la de colocar.
    const shared = sharedTopics();
    shared.pass("place", { kind: "subscribe", topic: "studio" });
    expect(shared.pass("hub", { kind: "unsubscribe", topic: "studio" })).toBe(
      false,
    );
  });
});
