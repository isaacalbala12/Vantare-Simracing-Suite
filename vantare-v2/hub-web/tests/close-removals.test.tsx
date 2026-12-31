// @vitest-environment jsdom
import { CSPProvider } from "@base-ui/react/csp-provider";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { HostProvider, useHost } from "../src/renderer/app/Host";
import { Client, HostFailure } from "../src/renderer/bridge/client";
import { ToastProvider, ToastViewport } from "../src/renderer/ui/Layers";
import { undoMs, useDelayedRemoval } from "../src/renderer/ui/undo";
import { drafts, GrabDrafts } from "./drafts-grab";

type Message = {
  kind: string;
  allow?: boolean;
  request?: { method: string };
};
type Wire = {
  send(message: Message): void;
  beginClose(why: string): void;
};

let answers: (boolean | undefined)[];
/** Las peticiones de este método no llegan a salir. */
let held: string | undefined;
let client: Client;
let removals: ReturnType<typeof useDelayedRemoval>;
beforeEach(() => {
  answers = [];
  held = undefined;
  const wire = Client.prototype as unknown as Wire;
  const send = wire.send;
  vi.spyOn(wire, "send").mockImplementation(function (this: Wire, message) {
    if (message.kind === "closeAnswer") answers.push(message.allow);
    if (message.request && message.request.method === held) return;
    send.call(this, message);
  });
});
afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

function Grab({ scope }: { scope: object }) {
  const host = useHost();
  removals = useDelayedRemoval(scope);
  if (host.client) client = host.client;
  return host.client ? <p>listo</p> : null;
}
let scope: object;
async function mount() {
  scope = {};
  const ui = render(
    <QueryClientProvider client={new QueryClient()}>
      <HostProvider>
        <CSPProvider disableStyleElements>
          <ToastProvider>
            <GrabDrafts />
            <Grab scope={scope} />
            <ToastViewport closeLabel="Cerrar" />
          </ToastProvider>
        </CSPProvider>
      </HostProvider>
    </QueryClientProvider>,
  );
  await ui.findByText("listo");
}
/** Un borrado que acaba cuando la prueba quiera. */
function removal(id: string) {
  let end!: { ok: () => void; no: () => void };
  const commit = vi.fn(
    () =>
      new Promise<void>((ok, no) => {
        end = { ok, no: () => no(new HostFailure({ kind: "io" })) };
      }),
  );
  act(() => removals.remove(id, id, commit));
  return { commit, end: () => end };
}
const settle = () => act(() => new Promise((done) => setTimeout(done, 50)));
const close = (why: string) =>
  act(async () => (client as unknown as Wire).beginClose(why));

it.each(["controlEof", "live"])(
  "%s espera a todos los borrados aunque uno conteste que no",
  async (why) => {
    await mount();
    const first = removal("a");
    const second = removal("b");
    await close(why);
    await settle();
    await act(async () => first.end().no());
    await settle();
    expect(second.commit).toHaveBeenCalled();
    expect(answers).toEqual([]);
    await act(async () => second.end().ok());
    await waitFor(() => expect(answers).toEqual([true]));
  },
);

it("un fallo anterior no impide intentar lo que queda al irse por la bandeja", async () => {
  await mount();
  vi.useFakeTimers({ shouldAdvanceTime: true });
  try {
    const first = removal("a");
    // Otra petición sin contestar: la X todavía no ha llegado a lo pendiente.
    held = "core.get";
    void client.request({ method: "core.get" }).catch(() => {});
    await close("window");
    await act(() => vi.advanceTimersByTimeAsync(undoMs + 100));
    await act(async () => first.end().no());
    const second = removal("b");
    await close("controlEof");
    await waitFor(() => expect(second.commit).toHaveBeenCalled());
  } finally {
    vi.useRealTimers();
  }
});

it("cambiar de cuenta durante el cierre no lo veta", async () => {
  await mount();
  const first = removal("a");
  await close("window");
  await waitFor(() => expect(first.commit).toHaveBeenCalled());
  act(() => drafts.clear());
  await act(async () => first.end().no());
  await waitFor(() => expect(answers).toEqual([true]));
});
