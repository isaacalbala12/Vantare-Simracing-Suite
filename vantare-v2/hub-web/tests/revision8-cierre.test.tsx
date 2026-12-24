// @vitest-environment jsdom
// Revisión 8 de #3049: prueba que HOY FALLA.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, renderHook, waitFor } from "@testing-library/react";
import { afterEach, beforeAll, beforeEach, expect, it, vi } from "vitest";
import { HostProvider } from "../src/renderer/app/Host";
import {
  SettingsProvider,
  useSettings,
} from "../src/renderer/app/SettingsState";
import { Client, HostFailure } from "../src/renderer/bridge/client";
import { ToastProvider, ToastViewport } from "../src/renderer/ui/Layers";

beforeAll(async () => {
  await import("../src/mock/host");
});
let peer: MessagePort | undefined;
beforeEach(() => {
  vi.stubGlobal("matchMedia", () => ({
    matches: false,
    addEventListener() {},
    removeEventListener() {},
  }));
  const Real = globalThis.MessageChannel;
  vi.stubGlobal(
    "MessageChannel",
    class extends Real {
      constructor() {
        super();
        peer = this.port2;
      }
    },
  );
});
afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  window.history.replaceState(null, "", "/");
});

// Disco lleno o carpeta sin permiso: un ajuste no se guarda y sale su aviso, que
// se va solo. Más tarde, en otra sección, la X no hace nada y nadie dice por qué.
it("un ajuste que no se pudo guardar no deja la X muda", async () => {
  window.history.replaceState(null, "", "/?escena=ajustes-base");
  const native = Client.prototype.request;
  vi.spyOn(Client.prototype, "request").mockImplementation(function (
    this: Client,
    request,
  ) {
    return request.method === "settings.update"
      ? Promise.reject(new HostFailure({ kind: "io" }))
      : native.call(this, request);
  });
  const hook = renderHook(useSettings, {
    wrapper: ({ children }) => (
      <QueryClientProvider client={new QueryClient()}>
        <HostProvider>
          <ToastProvider>
            <SettingsProvider>{children}</SettingsProvider>
            <ToastViewport closeLabel="Cerrar" />
          </ToastProvider>
        </HostProvider>
      </QueryClientProvider>
    ),
  });
  await waitFor(() => expect(hook.result.current.view).toBeTruthy());
  act(() => hook.result.current.update({ field: "zoom", value: 110 }));
  await waitFor(() => expect(hook.result.current.error).toBeTruthy());
  const before = document.body.textContent;
  let allow: boolean | undefined;
  peer?.addEventListener("message", ({ data }) => {
    if (data.kind === "closeAnswer") allow = data.allow;
  });
  await act(async () => {
    peer?.postMessage({ kind: "closeRequested", reason: "window" });
    await new Promise((done) => setTimeout(done, 200));
  });
  expect(allow).toBeDefined();
  // O se cierra, o se dice algo.
  expect(allow || document.body.textContent !== before).toBe(true);
});
