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
import { useState } from "react";
import {
  afterEach,
  beforeAll,
  beforeEach,
  describe,
  expect,
  it,
  vi,
} from "vitest";
import type { CatalogView, Request } from "../src/contract/generated/contract";
import { HostProvider } from "../src/renderer/app/Host";
import { Client, HostFailure } from "../src/renderer/bridge/client";
import { appText as text } from "../src/renderer/i18n/launcher-apps";
import { undoText } from "../src/renderer/i18n/undo.es";
import { Applications } from "../src/renderer/screens/launcher/Applications";
import { ProfileEditorProvider } from "../src/renderer/screens/launcher/editor-state";
import {
  ToastProvider,
  ToastViewport,
  TooltipProvider,
} from "../src/renderer/ui/Layers";
import { undoMs } from "../src/renderer/ui/undo";

import { WindowDialogProvider } from "../src/renderer/ui/WindowDialog";

const caches: QueryClient[] = [];
vi.mock("../src/mock/host", async (original) => {
  const actual = await original<typeof import("../src/mock/host")>();
  return {
    ...actual,
    createMockHost: (...args: Parameters<typeof actual.createMockHost>) => {
      const host = actual.createMockHost(...args);
      return (value: unknown) => {
        const reply = host(value);
        if (
          reply?.kind === "response" &&
          reply.result.method === "launcher.app.pick" &&
          reply.result.value === null
        )
          return host({
            kind: "pickedExecutable",
            id: reply.id,
            path: "D:/inert-qa/Aplicación QA.exe",
          });
        return reply;
      };
    },
  };
});
// Load the asynchronous local fixture before timing component interactions.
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
  caches.forEach((cache) => {
    cache.clear();
  });
  caches.length = 0;
  vi.unstubAllGlobals();
  window.history.replaceState(null, "", "/");
});
describe("el plazo de «Deshacer»", () => {
  async function removed() {
    mount();
    const requests = vi.spyOn(Client.prototype, "request");
    const remove = await screen.findByRole("button", {
      name: "Eliminar Vantare Overlay",
    });
    vi.useFakeTimers({ shouldAdvanceTime: true });
    fireEvent.click(remove);
    return () =>
      requests.mock.calls.filter(([r]) => r.method === "launcher.app.remove");
  }
  const wait = (ms: number) => act(() => vi.advanceTimersByTimeAsync(ms));
  afterEach(() => vi.useRealTimers());

  it("corre aunque la ventana pierda el foco", async () => {
    const sent = await removed();
    await wait(100);
    // En jsdom el destino del evento no es `window` y Base UI no lo reconoce:
    // se le da el que daría Chromium.
    const blur = new FocusEvent("blur");
    Object.defineProperty(blur, "composedPath", { value: () => [window] });
    act(() => void window.dispatchEvent(blur));
    await wait(undoMs + 500);
    expect(sent()).toHaveLength(1);
  });
  it("se para con el puntero encima del aviso y sigue al quitarlo", async () => {
    const sent = await removed();
    const notice = screen.getByText(undoText.undo).closest(".v-toast");
    if (!notice) throw new Error("falta el aviso");
    await wait(1000);
    fireEvent.pointerEnter(notice);
    await wait(undoMs * 2);
    expect(sent()).toHaveLength(0);
    fireEvent.pointerLeave(notice);
    await wait(undoMs - 1500);
    expect(sent()).toHaveLength(0);
    await wait(1000);
    expect(sent()).toHaveLength(1);
  });
  it("se para con el teclado en el aviso y sigue al salir", async () => {
    const sent = await removed();
    const action = screen.getByRole("button", { name: undoText.undo });
    await wait(1000);
    // jsdom no sabe qué foco viene del teclado: se le dice.
    const matches = action.matches.bind(action);
    vi.spyOn(action, "matches").mockImplementation(
      (selector) => selector === ":focus-visible" || matches(selector),
    );
    act(() => action.focus());
    await wait(undoMs * 2);
    expect(sent()).toHaveLength(0);
    act(() => action.blur());
    await wait(undoMs);
    expect(sent()).toHaveLength(1);
  });
  it("se aplica antes de contestar al cierre de Vantare", async () => {
    const sends = vi.spyOn(
      Client.prototype as unknown as { send(message: unknown): void },
      "send",
    );
    const clients = vi.spyOn(Client.prototype, "subscribe");
    const sent = await removed();
    const client = clients.mock.contexts[0] as Client;
    act(() => client.closeWindow());
    const answer = () =>
      sends.mock.calls.findIndex(
        ([message]) => (message as { kind: string }).kind === "closeAnswer",
      );
    await waitFor(() => expect(answer()).toBeGreaterThan(-1));
    expect(sends.mock.calls[answer()]?.[0]).toMatchObject({ allow: true });
    expect(sent()).toHaveLength(1);
  });
});

describe("cerrar con un borrado pendiente", () => {
  type Message = {
    kind: string;
    id?: number;
    allow?: boolean;
    request?: Request;
  };
  type Wire = {
    send(message: Message): void;
    beginClose(why: string): void;
    port: MessagePort;
  };
  /** Lo que va al anfitrión, con la opción de dejar peticiones sin salir. */
  async function removed() {
    const wire = Client.prototype as unknown as Wire;
    const send = wire.send;
    const held: (() => void)[] = [];
    const messages: Message[] = [];
    let muted: string | undefined;
    let failing: string | undefined;
    vi.spyOn(wire, "send").mockImplementation(function (
      this: Wire,
      message: Message,
    ) {
      messages.push(message);
      if (message.request && message.request.method === muted)
        held.push(() => send.call(this, message));
      else if (message.request && message.request.method === failing)
        queueMicrotask(() =>
          this.port.onmessage?.({
            data: { kind: "failure", id: message.id, error: { kind: "io" } },
          } as MessageEvent),
        );
      else send.call(this, message);
    });
    const clients = vi.spyOn(Client.prototype, "subscribe");
    mount();
    const remove = await screen.findByRole("button", {
      name: "Eliminar Vantare Overlay",
    });
    const client = clients.mock.contexts[0] as Client;
    vi.useFakeTimers({ shouldAdvanceTime: true });
    fireEvent.click(remove);
    return {
      client,
      mute: (method: string) => {
        muted = method;
      },
      fail: (method: string) => {
        failing = method;
      },
      async release() {
        muted = undefined;
        await act(async () => {
          for (const go of held.splice(0)) go();
        });
      },
      sent: () =>
        messages.filter((m) => m.request?.method === "launcher.app.remove")
          .length,
      answer: () => messages.find((m) => m.kind === "closeAnswer")?.allow,
      /** Pide el cierre y espera a que el anfitrión lo devuelva. */
      async close() {
        let asked = false;
        const off = client.listen((message) => {
          asked ||= message.kind === "closeRequested";
        });
        act(() => client.closeWindow());
        await waitFor(() => expect(asked).toBe(true));
        off();
      },
    };
  }
  const wait = (ms: number) => act(() => vi.advanceTimersByTimeAsync(ms));
  afterEach(() => vi.useRealTimers());

  it("borra aunque el plazo venza mientras el cierre espera otra petición", async () => {
    const hub = await removed();
    hub.mute("core.get");
    void hub.client.request({ method: "core.get" }).catch(() => {});
    await hub.close();
    await wait(undoMs + 500);
    await hub.release();
    await waitFor(() => expect(hub.answer()).toBe(true));
    expect(hub.sent()).toBe(1);
  });
  it("borra aunque la X caiga entre las dos peticiones del borrado", async () => {
    const hub = await removed();
    hub.mute("launcher.catalog");
    await wait(undoMs + 100);
    await hub.close();
    await wait(100);
    await hub.release();
    await waitFor(() => expect(hub.answer()).toBe(true));
    expect(hub.sent()).toBe(1);
  });
  it("aplica lo pendiente al salir desde la bandeja", async () => {
    const hub = await removed();
    act(() => (hub.client as unknown as Wire).beginClose("controlEof"));
    await waitFor(() => expect(hub.answer()).toBe(true));
    expect(hub.sent()).toBe(1);
  });
  it.each(["antes de la X", "con la X"])(
    "con el núcleo mudo cierra a los pocos segundos (borrado empezado %s)",
    async (when) => {
      const hub = await removed();
      hub.mute("launcher.catalog");
      if (when === "antes de la X") await wait(undoMs + 100);
      await hub.close();
      await wait(1500);
      expect(hub.answer()).toBeUndefined();
      await wait(1000);
      expect(hub.answer()).toBe(true);
    },
  );
  it("una segunda X durante la espera cierra ya", async () => {
    const hub = await removed();
    hub.mute("launcher.catalog");
    await hub.close();
    await wait(300);
    expect(hub.answer()).toBeUndefined();
    act(() => hub.client.closeWindow());
    await wait(100);
    expect(hub.answer()).toBe(true);
  });
  it.each(["al cerrar", "mientras el cierre espera otra cosa"])(
    "no cierra si el borrado falla con respuesta %s",
    async (when) => {
      const hub = await removed();
      hub.fail("launcher.app.remove");
      if (when !== "al cerrar") {
        hub.mute("core.get");
        void hub.client.request({ method: "core.get" }).catch(() => {});
        await hub.close();
        await wait(undoMs + 500);
        await hub.release();
      } else await hub.close();
      await waitFor(() => expect(hub.answer()).toBe(false));
    },
  );
});

function CatalogScreen() {
  const [catalog, setCatalog] = useState<CatalogView>();
  return <Applications catalog={catalog} setCatalog={setCatalog} />;
}
function mount(scene = "launcher-aplicaciones") {
  window.history.replaceState(null, "", `/?escena=${scene}`);
  const cache = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  caches.push(cache);
  render(
    <QueryClientProvider client={cache}>
      <HostProvider>
        <CSPProvider disableStyleElements>
          <ToastProvider>
            <TooltipProvider>
              <WindowDialogProvider>
                <ProfileEditorProvider>
                  <CatalogScreen />
                </ProfileEditorProvider>
              </WindowDialogProvider>
              <ToastViewport closeLabel={text.cancel} />
            </TooltipProvider>
          </ToastProvider>
        </CSPProvider>
      </HostProvider>
    </QueryClientProvider>,
  );
}

describe("application catalog", () => {
  it("allows restart when the application editor has no unsaved changes", async () => {
    const registrations = vi.spyOn(Client.prototype, "addCloseGuard");
    mount();
    fireEvent.click(
      await screen.findByRole("button", { name: /^Editar OBS Studio/ }),
    );
    await screen.findByRole("dialog", { name: text.editor });
    const guard = registrations.mock.calls.at(-1)?.[0];
    if (!guard) throw new Error("missing application close guard");
    await act(async () => {
      expect(await guard("restart")).toBe(true);
    });
    expect(screen.queryByText(text.unsaved)).toBeNull();
  });
  it.each(["window", "restart"] as const)(
    "vetoes %s with a visible warning and preserves application edits",
    async (reason) => {
      const registrations = vi.spyOn(Client.prototype, "addCloseGuard");
      const requests = vi.spyOn(Client.prototype, "request");
      mount();
      fireEvent.click(
        await screen.findByRole("button", { name: /^Editar OBS Studio/ }),
      );
      const dialog = await screen.findByRole("dialog", { name: text.editor });
      fireEvent.change(
        within(dialog).getByRole("textbox", { name: text.name }),
        {
          target: { value: "Cambios que deben conservarse" },
        },
      );
      const guard = registrations.mock.calls.at(-1)?.[0];
      if (!guard) throw new Error("missing application close guard");
      await act(async () => {
        expect(await guard(reason)).toBe(false);
      });
      expect(await screen.findByText(text.unsaved)).toBeTruthy();
      expect(
        (
          within(dialog).getByRole("textbox", {
            name: text.name,
          }) as HTMLInputElement
        ).value,
      ).toBe("Cambios que deben conservarse");
      expect(dialog.isConnected).toBe(true);
      expect(
        requests.mock.calls.some(
          ([request]) => request.method === "launcher.app.save",
        ),
      ).toBe(false);
    },
  );
  it("restores the catalog search when the editor origin disappears", async () => {
    mount();
    const trigger = await screen.findByRole("button", {
      name: /^Editar OBS Studio/,
    });
    trigger.focus();
    fireEvent.click(trigger);
    const dialog = await screen.findByRole("dialog", { name: text.editor });
    trigger.remove();
    fireEvent.keyDown(dialog, { key: "Escape" });
    await waitFor(() =>
      expect(document.activeElement).toBe(
        screen.getByRole("searchbox", { name: text.search }),
      ),
    );
  });
  it("cannot replay a closed conflicted editor save through the catalog retry", async () => {
    const requests = vi.spyOn(Client.prototype, "request");
    mount("launcher-aplicaciones-conflicto");
    fireEvent.click(
      await screen.findByRole("button", { name: /^Editar OBS Studio/ }),
    );
    const editor = await screen.findByRole("dialog", { name: text.editor });
    fireEvent.change(within(editor).getByRole("textbox", { name: text.name }), {
      target: { value: "Borrador que se descarta" },
    });
    fireEvent.click(within(editor).getByRole("button", { name: text.save }));
    await screen.findByText(text.conflict);
    fireEvent.keyDown(editor, { key: "Escape" });
    await waitFor(() =>
      expect(screen.queryByRole("dialog", { name: text.editor })).toBeNull(),
    );
    requests.mockRejectedValueOnce(new HostFailure({ kind: "io" }));
    fireEvent.click(screen.getByRole("button", { name: text.reload }));
    await screen.findByText(text.failed);
    fireEvent.click(screen.getByRole("button", { name: text.retry }));
    await screen.findByRole("button", { name: /^Editar OBS Studio/ });
    expect(
      requests.mock.calls.filter(
        ([request]) => request.method === "launcher.app.save",
      ),
    ).toHaveLength(1);
    expect(requests.mock.calls.at(-1)?.[0].method).toBe("launcher.catalog");
  });
  it("closes the application drawer with Escape without saving and restores its origin", async () => {
    const requests = vi.spyOn(Client.prototype, "request");
    mount();
    const trigger = await screen.findByRole("button", {
      name: /^Editar OBS Studio/,
    });
    trigger.focus();
    fireEvent.click(trigger);
    const dialog = await screen.findByRole("dialog", { name: text.editor });
    fireEvent.change(within(dialog).getByRole("textbox", { name: text.name }), {
      target: { value: "Borrador sin guardar" },
    });
    fireEvent.keyDown(dialog, { key: "Escape", code: "Escape" });
    await waitFor(() =>
      expect(screen.queryByRole("dialog", { name: text.editor })).toBeNull(),
    );
    expect(
      requests.mock.calls.some(
        ([request]) => request.method === "launcher.app.save",
      ),
    ).toBe(false);
    await waitFor(() => expect(document.activeElement).toBe(trigger));
  });
  it("rereads after conflict before warning about newly added private profile options", async () => {
    const requests = vi.spyOn(Client.prototype, "request");
    mount("launcher-aplicaciones-args-conflicto");
    fireEvent.click(
      await screen.findByRole("button", { name: /^Editar OBS Studio/ }),
    );
    await screen.findByText(text.defaultArguments);
    fireEvent.click(screen.getByRole("button", { name: text.pick }));
    await screen.findByText("Aplicación QA.exe");
    fireEvent.click(screen.getByRole("button", { name: text.save }));
    await screen.findByText(text.conflict);
    fireEvent.click(screen.getByRole("button", { name: text.retry }));
    await screen.findByRole("alertdialog", { name: text.argumentResetTitle });
    expect(screen.getByText(text.argumentResetMessage(2))).toBeTruthy();
    expect(
      requests.mock.calls.filter(
        ([request]) => request.method === "launcher.app.save",
      ),
    ).toHaveLength(1);
    fireEvent.click(
      screen.getByRole("button", { name: text.confirmArgumentReset }),
    );
    await screen.findByRole("button", { name: /^Editar OBS Studio/ });
    expect(
      requests.mock.calls.filter(
        ([request]) => request.method === "launcher.app.save",
      ),
    ).toHaveLength(2);
  });

  it("warns before replacing an app executable discards its saved arguments", async () => {
    const requests = vi.spyOn(Client.prototype, "request");
    mount("launcher-aplicaciones-args");
    fireEvent.click(
      await screen.findByRole("button", { name: /^Editar OBS Studio/ }),
    );
    await screen.findByText(text.customArguments);
    fireEvent.click(screen.getByRole("button", { name: text.pick }));
    await screen.findByText("Aplicación QA.exe");
    fireEvent.click(screen.getByRole("button", { name: text.save }));
    await screen.findByRole("alertdialog", { name: text.argumentResetTitle });
    expect(screen.getByText(text.argumentResetMessage(1))).toBeTruthy();
    expect(
      requests.mock.calls.filter(
        ([request]) => request.method === "launcher.app.pick",
      ),
    ).toEqual([[{ method: "launcher.app.pick", id: "obs" }]]);
    expect(
      requests.mock.calls.filter(
        ([request]) => request.method === "launcher.app.save",
      ),
    ).toHaveLength(0);
    fireEvent.click(screen.getByRole("button", { name: text.cancel }));
    await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
    expect(screen.getByText(text.customArguments)).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: text.save }));
    await screen.findByRole("alertdialog", { name: text.argumentResetTitle });
    fireEvent.click(
      screen.getByRole("button", { name: text.confirmArgumentReset }),
    );
    await screen.findByRole("button", { name: /^Editar OBS Studio/ });
    expect(
      requests.mock.calls.filter(
        ([request]) => request.method === "launcher.app.save",
      ),
    ).toHaveLength(1);
    const editAgain = screen.getByRole("button", {
      name: /^Editar OBS Studio/,
    });
    await waitFor(() => expect(editAgain.hasAttribute("disabled")).toBe(false));
    fireEvent.click(editAgain);
    await screen.findByText(text.defaultArguments);
    expect(screen.queryByText(text.customArguments)).toBeNull();
  });

  it("filters names and categories without exposing executable paths", async () => {
    mount();
    await screen.findByRole("button", { name: /^Editar Vantare Overlay/ });
    expect(screen.getAllByText(text.installed)).toHaveLength(8);
    fireEvent.change(screen.getByRole("searchbox", { name: text.search }), {
      target: { value: " TELEMETRÍA " },
    });
    expect(screen.getByRole("button", { name: /^Editar SimHub/ })).toBeTruthy();
    expect(screen.getByRole("button", { name: /^Editar MoTeC/ })).toBeTruthy();
    expect(
      screen.queryByRole("button", { name: /^Editar Spotify/ }),
    ).toBeNull();
    fireEvent.change(screen.getByRole("searchbox", { name: text.search }), {
      target: { value: " TELE METRÍA " },
    });
    expect(screen.queryByRole("button", { name: /^Editar SimHub/ })).toBeNull();
    expect(screen.queryByRole("button", { name: /^Editar MoTeC/ })).toBeNull();
    expect(screen.getByText(text.empty)).toBeTruthy();
    expect(document.body.textContent).not.toContain(".exe");
  });
  it("requires a selection, preserves a draft on conflict and retries its latest fields explicitly", async () => {
    mount("launcher-aplicaciones-conflicto");
    const add = await screen.findByRole("button", {
      name: /Añadir programa/,
    });
    fireEvent.click(add);
    const form = await screen.findByRole("dialog", { name: text.editor });
    fireEvent.change(within(form).getByRole("textbox", { name: text.name }), {
      target: { value: "Nueva app QA" },
    });
    fireEvent.click(within(form).getByRole("button", { name: text.save }));
    await screen.findByText(text.missing);
    fireEvent.click(within(form).getByRole("button", { name: text.pick }));
    await screen.findByText("Aplicación QA.exe");
    expect(screen.getByText(text.defaultArguments)).toBeTruthy();
    expect(
      within(form).queryByRole("textbox", { name: /Argumentos/ }),
    ).toBeNull();
    fireEvent.click(within(form).getByRole("button", { name: text.save }));
    await screen.findByText(text.conflict);
    fireEvent.change(within(form).getByRole("textbox", { name: text.name }), {
      target: { value: "Último cambio QA" },
    });
    fireEvent.click(within(form).getByRole("button", { name: text.retry }));
    await screen.findByRole("button", { name: /^Editar Último cambio QA/ });
    expect(screen.queryByRole("dialog", { name: text.editor })).toBeNull();
  });
  it("removes a custom app at once, offers Undo and leaves official apps without a delete action", async () => {
    mount();
    const requests = vi.spyOn(Client.prototype, "request");
    await screen.findByRole("button", { name: /^Editar Vantare Overlay/ });
    expect(
      screen.queryByRole("button", { name: "Eliminar Le Mans Ultimate" }),
    ).toBeNull();
    const row = () =>
      screen.queryByRole("button", { name: /^Editar Vantare Overlay/ });
    const sent = () =>
      requests.mock.calls.filter(([r]) => r.method === "launcher.app.remove");
    fireEvent.click(
      screen.getByRole("button", { name: "Eliminar Vantare Overlay" }),
    );
    expect(row()).toBeNull();
    fireEvent.click(await screen.findByText(undoText.undo));
    expect(row()).toBeTruthy();
    expect(sent()).toHaveLength(0);
  });
  it("removes the app for real only when the Undo time is over", async () => {
    mount();
    const requests = vi.spyOn(Client.prototype, "request");
    const remove = await screen.findByRole("button", {
      name: "Eliminar Vantare Overlay",
    });
    const sent = () =>
      requests.mock.calls.filter(([r]) => r.method === "launcher.app.remove");
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      fireEvent.click(remove);
      await act(() => vi.advanceTimersByTimeAsync(undoMs - 500));
      expect(sent()).toHaveLength(0);
      await act(() => vi.advanceTimersByTimeAsync(1000));
    } finally {
      vi.useRealTimers();
    }
    await waitFor(() => expect(sent()).toHaveLength(1));
    await waitFor(() =>
      expect(
        screen.queryByRole("button", { name: /^Editar Vantare Overlay/ }),
      ).toBeNull(),
    );
  });
});

it.each([false, true])(
  "reloads metadata on an unchanged Launcher event, failure=%s",
  async (failure) => {
    const { launcherKey } = await import(
      "../src/renderer/screens/launcher/state"
    );
    const fixture = (await import("../fixtures/launcher-apps.json")).default;
    const listeners = vi.spyOn(Client.prototype, "listen");
    const requests = vi.spyOn(Client.prototype, "request");
    mount();
    await screen.findByRole("button", { name: /^Editar OBS Studio/ });
    // Finish bootstrap RPCs before injecting a later event through the listener.
    await act(async () => {
      await Promise.all(requests.mock.results.map((result) => result.value));
    });
    const current =
      caches[0].getQueryData<
        import("../src/contract/generated/contract").LauncherView
      >(launcherKey);
    if (!current) throw Error("Launcher initial snapshot");
    const readsBefore = requests.mock.calls.filter(
      ([request]) => request.method === "launcher.catalog",
    ).length;
    if (failure)
      requests.mockRejectedValueOnce(new HostFailure({ kind: "io" }));
    else
      requests.mockResolvedValueOnce({
        method: "launcher.catalog",
        value: {
          ...fixture,
          apps: fixture.apps.map((app) =>
            app.id === "obs" ? { ...app, name: "OBS actualizado" } : app,
          ),
          lastScan: { completedAtMs: 1700000000222, warningCount: 2 },
        },
      });
    await act(async () => {
      for (const [receive] of listeners.mock.calls)
        receive({
          kind: "event",
          event: { topic: "launcher", value: current },
        });
    });
    if (failure) {
      expect(await screen.findByText(text.failed)).toBeTruthy();
      expect(
        screen.getByRole("button", { name: /^Editar OBS Studio/ }),
      ).toBeTruthy();
    } else
      expect(
        await screen.findByRole("button", {
          name: /^Editar OBS actualizado/,
        }),
      ).toBeTruthy();
    expect(
      requests.mock.calls.filter(
        ([request]) => request.method === "launcher.catalog",
      ),
    ).toHaveLength(readsBefore + 1);
  },
);

it.each([
  { action: "favorito", method: "launcher.app.favorite" },
  { action: "explorar", method: "launcher.scan" },
] as const)(
  "reads the catalog once after the $action response and its Launcher event",
  async ({ action, method }) => {
    const requests = vi.spyOn(Client.prototype, "request");
    mount();
    await screen.findByRole("button", { name: /^Editar OBS Studio/ });
    await act(async () => {
      await Promise.all(requests.mock.results.map((result) => result.value));
    });
    const reads = () =>
      requests.mock.calls.filter(
        ([request]) => request.method === "launcher.catalog",
      ).length;
    const before = reads();
    expect(
      screen
        .getByRole("button", { name: text.detect })
        .getAttribute("aria-describedby"),
    ).toBeNull();
    fireEvent.click(
      screen.getByRole("button", {
        name: action === "favorito" ? text.favorite("OBS Studio") : text.detect,
      }),
    );
    const index = await waitFor(() => {
      const found = requests.mock.calls.findIndex(
        ([request]) => request.method === method,
      );
      expect(found).toBeGreaterThanOrEqual(0);
      return found;
    });
    await requests.mock.results[index].value;
    await act(async () => {
      await Promise.all(requests.mock.results.map((result) => result.value));
    });
    expect(reads()).toBe(before + 1);
  },
);

it.each([text.retry, text.reload])(
  "clears a resolved catalog read error after %s",
  async (action) => {
    const requests = vi.spyOn(Client.prototype, "request");
    mount();
    await screen.findByRole("button", { name: /^Editar OBS Studio/ });
    await act(async () => {
      await Promise.all(requests.mock.results.map((result) => result.value));
    });
    requests.mockRejectedValueOnce(new HostFailure({ kind: "io" }));
    fireEvent.click(screen.getByRole("button", { name: text.reload }));
    await screen.findByText(text.failed);
    const fixture = (await import("../fixtures/launcher-apps.json")).default;
    requests.mockResolvedValueOnce({
      method: "launcher.catalog",
      value: {
        ...fixture,
        apps: fixture.apps.map((app) =>
          app.id === "obs" ? { ...app, name: "OBS recuperado" } : app,
        ),
      },
    });
    fireEvent.click(screen.getByRole("button", { name: action }));
    await screen.findByRole("button", { name: /^Editar OBS recuperado/ });
    expect(screen.queryByText(text.failed)).toBeNull();
    expect(screen.queryByRole("button", { name: text.retry })).toBeNull();
  },
);

it("keeps an editor save error when an automatic catalog read succeeds", async () => {
  const listeners = vi.spyOn(Client.prototype, "listen");
  const requests = vi.spyOn(Client.prototype, "request");
  mount();
  await screen.findByRole("button", { name: /^Editar OBS Studio/ });
  await act(async () => {
    await Promise.all(requests.mock.results.map((result) => result.value));
  });
  const { launcherKey } = await import(
    "../src/renderer/screens/launcher/state"
  );
  const current =
    caches[0].getQueryData<
      import("../src/contract/generated/contract").LauncherView
    >(launcherKey);
  if (!current) throw Error("Launcher initial snapshot");
  fireEvent.click(screen.getByRole("button", { name: /^Editar OBS Studio/ }));
  const dialog = await screen.findByRole("dialog", { name: text.editor });
  fireEvent.change(within(dialog).getByRole("textbox", { name: text.name }), {
    target: { value: "Borrador que falla" },
  });
  requests.mockRejectedValueOnce(new HostFailure({ kind: "io" }));
  fireEvent.click(within(dialog).getByRole("button", { name: text.save }));
  await within(dialog).findByText(text.failed);
  await act(async () => {
    for (const [receive] of listeners.mock.calls)
      receive({ kind: "event", event: { topic: "launcher", value: current } });
  });
  await act(async () => {
    await Promise.allSettled(
      requests.mock.results.map((result) => result.value),
    );
  });
  expect(within(dialog).getByText(text.failed)).toBeTruthy();
});
