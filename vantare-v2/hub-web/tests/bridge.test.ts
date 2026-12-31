// @vitest-environment jsdom
import { describe, expect, it, vi } from "vitest";
import {
  isHostMessage,
  isUiMessage,
  postHostMessageToRenderer,
} from "../src/contract/validation";
import { isRendererMessage, mockAllowed } from "../src/main/security";
import { helloForScene } from "../src/mock/host";
import { Client, HostFailure } from "../src/renderer/bridge/client";

describe("typed client with an isolated simulated host", () => {
  it("discards private review frames even if they arrive on the renderer port", async () => {
    const { port1, port2 } = new MessageChannel();
    vi.stubGlobal("vantare", {
      connect: async () => {
        window.dispatchEvent(
          new MessageEvent("message", {
            source: window,
            data: "vantare:port",
            ports: [port1],
          }),
        );
      },
    });
    let client: Client | undefined;
    try {
      client = await Client.connect();
      const observed = vi.fn();
      client.listen(observed);
      const delivered = new Promise<void>((resolve) => {
        client?.listen((message) => {
          if (message.kind === "hello") resolve();
        });
      });
      const privateMessages = [
        { kind: "reviewContent", pages: ["Detalle reservado para Main"] },
        { kind: "reviewFailure", reason: "changed" },
      ];
      for (const message of privateMessages) {
        expect(isHostMessage(message)).toBe(true);
        port2.postMessage(message);
      }
      const bootstrap = helloForScene();
      port2.postMessage(bootstrap);
      await delivered;
      expect(observed).toHaveBeenCalledExactlyOnceWith(bootstrap);
    } finally {
      client?.close();
      port1.close();
      port2.close();
      vi.unstubAllGlobals();
    }
  });
  it("Live cancels an outstanding request and overrides a failing guard", async () => {
    window.history.replaceState(null, "", "/?escena=cierre-live-pendiente");
    const client = await Client.connect();
    try {
      client.start();
      client.addCloseGuard(() => {
        throw new Error("failed save");
      });
      const acknowledged = new Promise<boolean>((resolve) =>
        client.listen((message) => {
          if (message.kind === "event" && message.event.topic === "simStatus")
            resolve(message.event.live);
        }),
      );
      await expect(
        client.request({ method: "diagnostics.prepare" }),
      ).rejects.toEqual(new HostFailure({ kind: "busy" }));
      expect(await acknowledged).toBe(true);
    } finally {
      client.close();
      window.history.replaceState(null, "", "/");
    }
  });
  it("resolves a correlated request through a real MessageChannel and cleans up", async () => {
    const client = await Client.connect();
    try {
      client.start();
      const result = await client.request({ method: "core.get" });
      expect(result.method).toBe("core.get");
      if (result.method === "core.get")
        expect(result.value.photos).toBe("unavailable");
    } finally {
      client.close();
    }
  });
  it("finishes pending replies before acknowledging close and blocks new commands", async () => {
    const client = await Client.connect();
    try {
      client.start();
      const closing = new Promise<void>((resolve) =>
        client.listen((message) => {
          if (message.kind === "closeRequested") resolve();
        }),
      );
      const current = client.request({ method: "core.get" });
      client.closeWindow();
      await closing;
      await expect(current).resolves.toMatchObject({ method: "core.get" });
      await expect(client.request({ method: "core.get" })).rejects.toEqual(
        new HostFailure({ kind: "busy" }),
      );
    } finally {
      client.close();
    }
  });
  it.each(["decline", "failure"])(
    "keeps commands available when the close guard reports %s",
    async (outcome) => {
      const client = await Client.connect();
      let enter!: () => void;
      let decide!: (allow: boolean) => void;
      let fail!: (error: Error) => void;
      const entered = new Promise<void>((resolve) => {
        enter = resolve;
      });
      const decision = new Promise<boolean>((resolve, reject) => {
        decide = resolve;
        fail = reject;
      });
      const vetoed = new Promise<string>((resolve) =>
        client.onCloseVeto(resolve),
      );
      client.setCloseGuard(() => {
        enter();
        return decision;
      });
      try {
        client.start();
        client.closeWindow();
        await entered;
        await expect(client.request({ method: "core.get" })).rejects.toEqual(
          new HostFailure({ kind: "busy" }),
        );
        if (outcome === "decline") decide(false);
        else fail(new Error("Save failed"));
        expect(await vetoed).toBe("window");
        await expect
          .poll(() =>
            client.request({ method: "core.get" }).then(
              () => true,
              () => false,
            ),
          )
          .toBe(true);
      } finally {
        client.close();
      }
    },
  );
});

describe("lo pendiente al cerrar", () => {
  it.each([
    { escena: "base", live: false, ok: true },
    { escena: "base", live: false, ok: false },
    { escena: "cierre-live-pendiente", live: true, ok: true },
  ])("puede pedir antes de contestar ($escena, $ok)", async (scene) => {
    window.history.replaceState(null, "", `/?escena=${scene.escena}`);
    const client = await Client.connect();
    const answer = new Promise<boolean>((resolve) => {
      client.onCloseSettled((_, allow) => resolve(allow));
    });
    try {
      client.start();
      let applied = false;
      client.addCloseTask(() =>
        client
          .request({ method: "core.get" }, undefined, undefined, true)
          .then(() => {
            applied = true;
            return scene.ok;
          }),
      );
      if (scene.live)
        void client.request({ method: "diagnostics.prepare" }).catch(() => {});
      else client.closeWindow();
      // Salir a pista no se veta nunca.
      expect(await answer).toBe(scene.ok);
      expect(applied).toBe(true);
    } finally {
      client.close();
      window.history.replaceState(null, "", "/");
    }
  });
});

describe("main process trust boundary", () => {
  it("rejects renderer handshakes and premature readiness while forwarding UI operations", () => {
    for (const message of [
      { kind: "hello", version: 1 },
      { kind: "hello", version: 999 },
      { kind: "ready" },
    ])
      expect(isRendererMessage(message)).toBe(false);
    for (const message of [
      { kind: "request", id: 1, request: { method: "core.get" } },
      { kind: "request", id: 0, request: { method: "window.close" } },
      { kind: "subscribe", topic: "core" },
      { kind: "unsubscribe", topic: "simStatus" },
      { kind: "closeAnswer", allow: false },
    ])
      expect(isRendererMessage(message)).toBe(true);
    expect(
      isRendererMessage({
        kind: "request",
        id: 1,
        request: { method: "arbitrary" },
      }),
    ).toBe(false);
  });
  it("does not enable a packaged mock through a runtime environment value", () => {
    expect(mockAllowed(true, false)).toBe(false);
    expect(mockAllowed(true, true)).toBe(true);
    expect(mockAllowed(false, false)).toBe(true);
  });
});

it("shares topics until the final consumer leaves and observes start plus correlated completion", async () => {
  const client = await Client.connect();
  try {
    const send = vi.spyOn(client, "send");
    const events = vi.fn();
    const stop = client.observeRequests(events);
    const first = client.subscribe("updates");
    const second = client.subscribe("updates");
    first();
    first();
    expect(
      send.mock.calls.filter(([message]) => message.kind === "subscribe"),
    ).toHaveLength(1);
    expect(
      send.mock.calls.filter(([message]) => message.kind === "unsubscribe"),
    ).toHaveLength(0);
    second();
    expect(
      send.mock.calls.filter(([message]) => message.kind === "unsubscribe"),
    ).toHaveLength(1);
    await client.request({ method: "core.get" });
    expect(events.mock.calls.map(([event]) => event.phase)).toEqual([
      "start",
      "done",
    ]);
    expect(events.mock.calls[0][0]).toEqual({
      id: 1,
      method: "core.get",
      phase: "start",
    });
    stop();
    await client.request({ method: "core.get" });
    expect(events).toHaveBeenCalledTimes(2);
  } finally {
    client.close();
  }
});

it("isolates throwing request observers at start and completion without delaying settlement", async () => {
  const client = await Client.connect();
  try {
    client.start();
    const good = vi.fn();
    client.observeRequests(() => {
      throw new Error("observer failure");
    });
    client.observeRequests(good);
    await expect(client.request({ method: "core.get" })).resolves.toMatchObject(
      { method: "core.get" },
    );
    expect(good.mock.calls.map(([event]) => event.phase)).toEqual([
      "start",
      "done",
    ]);
  } finally {
    client.close();
  }
});

describe("trusted launcher review messages", () => {
  it("admits trusted requests only on the main-to-host wire", () => {
    const ticket = "a".repeat(32);
    for (const message of [
      { kind: "reviewContentRequest", ticket },
      { kind: "reviewDecision", ticket, decision: "trust", issuedMs: 1000 },
    ]) {
      expect(isUiMessage(message)).toBe(true);
      expect(isRendererMessage(message)).toBe(false);
      expect(isHostMessage(message)).toBe(false);
      expect(isUiMessage({ ...message, text: "extra" })).toBe(false);
    }
    expect(
      isUiMessage({ kind: "reviewDecision", ticket, decision: "trust" }),
    ).toBe(false);
    expect(
      isUiMessage({ kind: "reviewDecision", ticket, decision: "cancel" }),
    ).toBe(true);
    expect(
      isUiMessage({
        kind: "reviewDecision",
        ticket,
        decision: "cancel",
        issuedMs: 1000,
      }),
    ).toBe(false);
  });

  it("drops private host review content before writing the renderer port", () => {
    const privateContent = {
      kind: "reviewContent",
      pages: ["QA/private.exe --private"],
    };
    expect(
      isHostMessage({ kind: "reviewContent", text: "private review" }),
    ).toBe(false);
    const normal = { kind: "closeRequested", reason: "window" };
    expect(isHostMessage(privateContent)).toBe(true);
    expect(isUiMessage(privateContent)).toBe(false);
    const postMessage = vi.fn();
    for (const message of [
      privateContent,
      { kind: "reviewFailure", reason: "expired" },
      normal,
    ]) {
      if (isHostMessage(message))
        postHostMessageToRenderer(message, postMessage);
    }
    expect(postMessage.mock.calls).toEqual([[normal]]);
  });
});
