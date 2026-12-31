// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { Client } from "../src/renderer/bridge/client";

type FromUi = {
  kind: string;
  id?: number;
  allow?: boolean;
  request?: { method: string };
};

let dispose = () => {};
afterEach(() => {
  dispose();
  vi.unstubAllGlobals();
});

/**
 * El `Client` de verdad contra un anfitrión con las reglas de
 * core-go/internal/hubhost/session.go: con un cierre sin contestar, otra X no
 * hace nada; un «no» lo olvida y un «sí» sin cierre pedido se ignora.
 */
async function connect() {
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
  const host = {
    closing: false,
    closed: false,
    asked: 0,
    answers: [] as boolean[],
    release: () => {},
  };
  port2.onmessage = ({ data }: MessageEvent<FromUi>) => {
    if (data.request?.method === "window.close") {
      host.asked++;
      if (!host.closing)
        port2.postMessage({ kind: "closeRequested", reason: "window" });
      host.closing = true;
    } else if (data.kind === "request")
      host.release = () =>
        port2.postMessage({
          kind: "failure",
          id: data.id,
          error: { kind: "busy" },
        });
    else if (data.kind === "closeAnswer") {
      host.answers.push(data.allow === true);
      if (data.allow && host.closing) host.closed = true;
      else if (!data.allow) host.closing = false;
    }
  };
  const client = await Client.connect();
  dispose = () => {
    client.close();
    port1.close();
    port2.close();
  };
  return { client, host };
}
/** Deja pasar lo que haya en camino entre los dos lados. */
const settle = () => new Promise((done) => setTimeout(done, 50));

const refusals = {
  "un borrado fallido": (client: Client) => {
    let pending = true;
    client.addCloseTask(() => {
      if (!pending) return;
      pending = false;
      return Promise.resolve(false);
    });
  },
  "una guarda que avisa una vez": (client: Client) => {
    let warned = false;
    client.addCloseGuard(() => {
      if (warned) return true;
      warned = true;
      return false;
    });
  },
};

describe.each(Object.entries(refusals))("la segunda X y %s", (_, refuse) => {
  it("dos X seguidas, un «no» y otra X cierran", async () => {
    const { client, host } = await connect();
    refuse(client);
    client.closeWindow();
    client.closeWindow();
    await settle();
    expect(host.answers).toEqual([false]);
    client.closeWindow();
    await settle();
    expect(host.answers).toEqual([false, true]);
    expect(host.closed).toBe(true);
  });
  it("con el cierre ya en marcha no se manda otra al anfitrión", async () => {
    const { client, host } = await connect();
    refuse(client);
    void client.request({ method: "core.get" }).catch(() => {});
    client.closeWindow();
    await settle();
    client.closeWindow();
    await settle();
    expect(host.asked).toBe(1);
    host.release();
    await settle();
    client.closeWindow();
    await settle();
    expect(host.answers).toEqual([false, true]);
    expect(host.closed).toBe(true);
  });
});
