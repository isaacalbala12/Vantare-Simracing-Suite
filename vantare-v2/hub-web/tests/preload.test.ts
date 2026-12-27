// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import {
  assertRendererIsolation,
  assertWindowFitsScreen,
} from "../scripts/preload-surface";

const mocks = vi.hoisted(() => ({
  expose: vi.fn(),
  invoke: vi.fn(),
  once: vi.fn(),
  remove: vi.fn(),
  send: vi.fn(),
  zoom: vi.fn(() => 1.25),
}));
vi.mock("electron", () => ({
  contextBridge: { exposeInMainWorld: mocks.expose },
  webFrame: { getZoomFactor: mocks.zoom },
  ipcRenderer: {
    invoke: mocks.invoke,
    once: mocks.once,
    removeListener: mocks.remove,
    send: mocks.send,
  },
}));
afterEach(() => {
  vi.useRealTimers();
  vi.resetModules();
  vi.clearAllMocks();
});
describe("preload connection", () => {
  it("reports the mounted content with a fixed channel and no data (ISA-2785)", async () => {
    await import("../src/preload/index");
    const api = mocks.expose.mock.calls[0][1] as { mounted: () => void };
    api.mounted();
    expect(mocks.send.mock.calls).toEqual([["vantare:mounted"]]);
  });
  it("satisfies the same closed surface checked by the Windows smoke, regardless of insertion order", async () => {
    await import("../src/preload/index");
    const bridge = Object.keys(mocks.expose.mock.calls[0][1]);
    expect(bridge.sort()).toEqual([
      "connect",
      "mounted",
      "obs",
      "onPlace",
      "photos",
      "place",
      "platform",
      "reviewTrust",
      "version",
      "viewport",
    ]);
    expect(() =>
      assertRendererIsolation({ node: "undefined", bridge }),
    ).not.toThrow();
    expect(() =>
      assertRendererIsolation({
        node: "undefined",
        bridge: [...bridge].reverse(),
      }),
    ).not.toThrow();
    expect(() =>
      assertRendererIsolation({
        node: "undefined",
        bridge: bridge.filter((key) => key !== "viewport"),
      }),
    ).toThrow();
    expect(() =>
      assertRendererIsolation({
        node: "undefined",
        bridge: [...bridge, "execute"],
      }),
    ).toThrow();
    expect(() =>
      assertRendererIsolation({ node: "function", bridge }),
    ).toThrow();
  });
  it("offers only the closed review operation and never returns private host data", async () => {
    await import("../src/preload/index");
    const api = mocks.expose.mock.calls[0][1] as {
      reviewTrust: (...args: unknown[]) => Promise<string>;
    };
    const ticket = "a".repeat(32);
    for (const args of [
      [],
      [null],
      ["A".repeat(32)],
      ["a".repeat(33)],
      [ticket, 999],
    ]) {
      expect(await api.reviewTrust(...args)).toBe("unavailable");
    }
    expect(mocks.invoke).not.toHaveBeenCalled();
    mocks.invoke.mockResolvedValueOnce({ pages: ["private text"] });
    expect(await api.reviewTrust(ticket)).toBe("unavailable");
    expect(mocks.invoke).toHaveBeenCalledExactlyOnceWith(
      "vantare:review-trust",
      ticket,
    );
    mocks.invoke.mockResolvedValueOnce("submitted");
    expect(await api.reviewTrust(ticket)).toBe("submitted");
    mocks.invoke.mockResolvedValueOnce("unconfirmed");
    expect(await api.reviewTrust(ticket)).toBe("unconfirmed");
    mocks.invoke.mockRejectedValueOnce(new Error("IPC disconnected"));
    expect(await api.reviewTrust(ticket)).toBe("interrupted");
  });
  it("reports the precise DIP client area without the invisible Windows frame or an IPC request", async () => {
    vi.stubGlobal("outerWidth", 1936);
    vi.stubGlobal("outerHeight", 1088);
    vi.stubGlobal("visualViewport", { width: 1536, height: 864 });
    try {
      await import("../src/preload/index");
      const api = mocks.expose.mock.calls[0][1] as {
        viewport: () => { width: number; height: number };
      };
      expect(api.viewport()).toEqual({ width: 1920, height: 1080 });
      expect(mocks.send).not.toHaveBeenCalled();
    } finally {
      vi.unstubAllGlobals();
    }
  });
  it("rejects an ignored request within a deadline and permits a clean retry", async () => {
    vi.useFakeTimers();
    await import("../src/preload/index");
    const api = mocks.expose.mock.calls[0][1] as {
      connect: () => Promise<void>;
    };
    const failure = expect(api.connect()).rejects.toBeInstanceOf(Error);
    await vi.advanceTimersByTimeAsync(10000);
    await failure;
    expect(mocks.remove).toHaveBeenCalledTimes(1);
    const retryFailure = expect(api.connect()).rejects.toBeInstanceOf(Error);
    await vi.advanceTimersByTimeAsync(10000);
    await retryFailure;
    expect(mocks.send).toHaveBeenCalledTimes(2);
    expect(mocks.remove).toHaveBeenCalledTimes(2);
  });
});
describe("window geometry", () => {
  it("accepts a window fitted to the work area whose page zoom widens the CSS viewport", () => {
    // Measured in windows-smoke: 1024x720 work area, zoom clamped to 90 %,
    // CSS viewport 1137x800 while the client area is still 1024x720.
    expect(() =>
      assertWindowFitsScreen(
        { width: (1024 / 0.9) * 0.9, height: (720 / 0.9) * 0.9 },
        { width: 1024, height: 720 },
      ),
    ).not.toThrow();
  });
  it("rounds subpixel client measurements after page zoom", () => {
    expect(() =>
      assertWindowFitsScreen(
        { width: 1024.000048828125, height: 719.9999694824219 },
        { width: 1024, height: 720 },
      ),
    ).not.toThrow();
  });
  it("rejects a client area wider or taller than the screen", () => {
    expect(() =>
      assertWindowFitsScreen(
        { width: 1025, height: 720 },
        { width: 1024, height: 720 },
      ),
    ).toThrow(/wider/);
    expect(() =>
      assertWindowFitsScreen(
        { width: 1024, height: 721 },
        { width: 1024, height: 720 },
      ),
    ).toThrow(/taller/);
  });
});
