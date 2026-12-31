// @vitest-environment jsdom
import { CSPProvider } from "@base-ui/react/csp-provider";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  act,
  cleanup,
  fireEvent,
  renderHook,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { type ReactNode, useEffect, useState } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type {
  CoreStatus,
  LauncherView,
} from "../src/contract/generated/contract";
import { AccountProvider } from "../src/renderer/app/AccountState";
import {
  coreKey,
  HostProvider,
  settingsKey,
  useHost,
} from "../src/renderer/app/Host";
import { PilotProvider } from "../src/renderer/app/PilotState";
import {
  SectionChromeProvider,
  SectionRailSlot,
  SectionTabsSlot,
} from "../src/renderer/app/SectionChrome";
import {
  SettingsProvider,
  useSettings,
} from "../src/renderer/app/SettingsState";
import { Shell } from "../src/renderer/app/Shell";
import { UiProvider, useUi } from "../src/renderer/app/UiState";
import { WindowControls } from "../src/renderer/app/WindowControls";
import { Client, HostFailure } from "../src/renderer/bridge/client";
import { cuentaText } from "../src/renderer/i18n/account.es";
import {
  ajustes,
  comun,
  help,
  privacy as privacyPage,
  track as trackText,
} from "../src/renderer/i18n/ajustes.es";
import { t } from "../src/renderer/i18n/es";
import { AccountScreen } from "../src/renderer/screens/account/AccountScreen";
import { Appearance } from "../src/renderer/screens/settings/Appearance";
import { General } from "../src/renderer/screens/settings/General";
import { Help } from "../src/renderer/screens/settings/Help";
import { Performance } from "../src/renderer/screens/settings/Performance";
import { Privacy } from "../src/renderer/screens/settings/Privacy";
import { Settings } from "../src/renderer/screens/settings/Settings";
import { Shortcuts } from "../src/renderer/screens/settings/Shortcuts";
import { ReportsProvider } from "../src/renderer/screens/testing/ReportsState";
import {
  ToastProvider,
  ToastViewport,
  TooltipProvider,
} from "../src/renderer/ui/Layers";
import { ShellLayout } from "../src/renderer/ui/ShellLayout";

type Guard = Parameters<Client["setCloseGuard"]>[0];
const caches: QueryClient[] = [];
const connections = new Set<Client>();
let postedMethods: string[];
beforeEach(() => {
  postedMethods = [];
  const connect = Client.connect;
  vi.spyOn(Client, "connect").mockImplementation(async () => {
    const client = await connect.call(Client);
    client.observeRequests((event) => {
      if (event.phase === "start") postedMethods.push(event.method);
    });
    return client;
  });
});
beforeEach(() => {
  // Native-size window: jsdom's 1024px default cannot reach 100/110/125%.
  vi.stubGlobal("innerWidth", 1920);
  vi.stubGlobal("innerHeight", 1080);
  vi.stubGlobal("matchMedia", () => ({
    matches: false,
    addEventListener() {},
    removeEventListener() {},
  }));
});
afterEach(async () => {
  // Settle close-triggered mutation errors while their toast provider still
  // exists, so no notification timer can be created after provider disposal.
  await act(async () => {
    for (const client of connections) client.close();
  });
  await waitFor(() => {
    for (const cache of caches) expect(cache.isMutating()).toBe(0);
  });
  connections.clear();
  cleanup();
  for (const cache of caches) cache.clear();
  caches.length = 0;
  expect(postedMethods).not.toContain("launcher.launch");
  expect(postedMethods).not.toContain("launcher.favorite");
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  window.history.replaceState(null, "", "/");
  document.documentElement.removeAttribute("style");
});
function mount(scene = "ajustes-base", content?: ReactNode) {
  window.history.replaceState(null, "", `/?escena=${scene}`);
  const cache = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  caches.push(cache);
  let guard: Guard | undefined;
  const setGuard = Client.prototype.setCloseGuard;
  vi.spyOn(Client.prototype, "setCloseGuard").mockImplementation(function (
    this: Client,
    value,
  ) {
    guard = value;
    connections.add(this);
    setGuard.call(this, value);
  });
  const hook = renderHook(useSettings, {
    wrapper: ({ children }) => (
      <QueryClientProvider client={cache}>
        <HostProvider>
          <UiProvider>
            <CSPProvider disableStyleElements>
              <TooltipProvider delay={0}>
                <ToastProvider>
                  <AccountProvider>
                    <PilotProvider>
                      <SettingsProvider>
                        {content}
                        {children}
                      </SettingsProvider>
                    </PilotProvider>
                  </AccountProvider>
                  <ToastViewport closeLabel="Cerrar aviso" />
                </ToastProvider>
              </TooltipProvider>
            </CSPProvider>
          </UiProvider>
        </HostProvider>
      </QueryClientProvider>
    ),
  });
  return {
    ...hook,
    guard: (reason: Parameters<Guard>[0]) => {
      if (!guard) throw new Error("Guard not installed");
      return guard(reason);
    },
  };
}
function deferred() {
  let release!: () => void;
  const promise = new Promise<void>((resolve) => {
    release = resolve;
  });
  return { promise, release };
}
function hold(method: "settings.update" | "launcher.launchChecked") {
  const gate = deferred();
  const request = Client.prototype.request;
  const spy = vi
    .spyOn(Client.prototype, "request")
    .mockImplementation(async function (this: Client, value) {
      if (value.method === method) await gate.promise;
      return request.call(this, value);
    });
  return {
    ...gate,
    calls: () =>
      spy.mock.calls.filter(([value]) => value.method === method).length,
  };
}
async function loaded(hook: ReturnType<typeof mount>) {
  await waitFor(() => expect(hook.result.current.view).toBeDefined());
}
async function conflict(hook: ReturnType<typeof mount>) {
  await loaded(hook);
  act(() => hook.result.current.update({ field: "minimized", value: true }));
  await waitFor(() =>
    expect(hook.result.current.error?.detail.kind).toBe("conflict"),
  );
}
const Cuenta = () => (
  <SectionChromeProvider>
    <AccountScreen />
  </SectionChromeProvider>
);
/** Cuenta y Ajustes como las reparte el armazón. */
function CuentaOrSettings({ start = "account" }: { start?: string }) {
  const section = useUi((state) => state.section);
  const navigate = useUi((state) => state.navigate);
  useEffect(() => navigate(start as "account"), [navigate, start]);
  return (
    <>
      <button type="button" onClick={() => navigate("settings")}>
        Ir a Ajustes
      </button>
      {section === "account" ? (
        <Cuenta />
      ) : section === "settings" ? (
        <Settings />
      ) : null}
    </>
  );
}
function Outside() {
  const navigate = useUi((state) => state.navigate);
  return (
    <button type="button" onClick={() => navigate("home")}>
      Fuera de Ajustes
    </button>
  );
}

/** El armazón con lo que Inicio necesita alrededor, como en main.tsx. */
function Hub() {
  return (
    <ReportsProvider>
      <Shell />
    </ReportsProvider>
  );
}
/** El botón de lanzar del menú, a la vista en todas las secciones menos Inicio. */
async function miniLaunch() {
  return waitFor(() => {
    const button = document.querySelector<HTMLButtonElement>(".v-mini-go");
    if (!button) throw new Error("Falta el botón de lanzar del menú");
    return button;
  });
}

function SettingsAt({ page }: { page: string }) {
  const open = useUi((state) => state.openSettings);
  useEffect(() => open(page), [open, page]);
  return (
    <SectionChromeProvider>
      <Settings />
    </SectionChromeProvider>
  );
}

describe("un ajuste que falla se ve en cualquier página de Ajustes", () => {
  it.each([
    "general",
    "appearance",
    "performance",
    "shortcuts",
    "privacy",
    "help",
  ] as const)("%s lo dice una sola vez", async (page) => {
    const hook = mount("ajustes-error", <SettingsAt page={page} />);
    await loaded(hook);
    await screen.findByRole("heading", { name: ajustes[page] });
    // Lo que hace Ctrl +.
    act(() => hook.result.current.update({ field: "zoom", value: 110 }));
    await waitFor(() => expect(hook.result.current.error).toBeDefined());
    await waitFor(() =>
      expect(screen.getAllByText(comun.unsaved)).toHaveLength(1),
    );
    await userEvent
      .setup()
      .click(screen.getByRole("button", { name: comun.discard }));
    await waitFor(() => expect(screen.queryByText(comun.unsaved)).toBeNull());
  });
});

describe("Menú de la cuenta", () => {
  it("conserva los apartados de Ajustes y lleva al elegido", async () => {
    const hook = mount("ajustes-con-diseno", <Hub />);
    await loaded(hook);
    const link = await waitFor(() => {
      const found = document.querySelector<HTMLElement>('[data-nav="account"]');
      if (!found) throw new Error("Falta el acceso a la cuenta");
      return found;
    });
    fireEvent.click(link);
    const entry = (id: string) =>
      document.querySelector<HTMLElement>(`[data-menu="${id}"]`);
    await waitFor(() =>
      expect(entry("account")?.getAttribute("aria-current")).toBe("page"),
    );
    fireEvent.click(entry("privacy") as HTMLElement);
    await screen.findByRole("heading", { level: 1, name: "Privacidad" });
  });
});

describe("SettingsState through createMockHost and a real MessageChannel", () => {
  it("continues zooming on held-key repeats after each write completes", async () => {
    const request = vi.spyOn(Client.prototype, "request");
    const hook = mount("ajustes-con-diseno", <Hub />);
    await loaded(hook);
    fireEvent.keyDown(window, { key: "+", ctrlKey: true });
    await waitFor(() => {
      expect(hook.result.current.view?.zoom).toBe(110);
      expect(hook.result.current.pending).toBe(false);
    });
    fireEvent.keyDown(window, { key: "+", ctrlKey: true, repeat: true });
    await waitFor(() => {
      expect(hook.result.current.view?.zoom).toBe(125);
      expect(hook.result.current.pending).toBe(false);
    });
    fireEvent.keyDown(window, { key: "+", ctrlKey: true, repeat: true });
    expect(
      request.mock.calls.filter(
        ([value]) => value.method === "settings.update",
      ),
    ).toHaveLength(2);
    fireEvent.keyDown(window, { key: "0", ctrlKey: true, repeat: true });
    await waitFor(() => expect(hook.result.current.view?.zoom).toBe(100));
  });
  it("zooms from an editable dialog without moving focus or bypassing the pending write guard", async () => {
    const pending = hold("settings.update");
    const hook = mount("ajustes-con-diseno", <Hub />);
    await loaded(hook);
    fireEvent.keyDown(window, { key: "k", ctrlKey: true });
    const dialog = await screen.findByRole("dialog");
    const input = within(dialog).getByRole("combobox");
    input.focus();
    try {
      fireEvent.keyDown(input, { key: "+", code: "NumpadAdd", ctrlKey: true });
      fireEvent.keyDown(input, { key: "+", code: "NumpadAdd", ctrlKey: true });
      await waitFor(() => expect(pending.calls()).toBe(1));
      expect(document.activeElement).toBe(input);
      fireEvent.keyDown(input, { key: "l", ctrlKey: true });
      expect(
        vi
          .mocked(Client.prototype.request)
          .mock.calls.some(
            ([request]) =>
              request.method === "launcher.favorite" ||
              request.method === "launcher.launchChecked",
          ),
      ).toBe(false);
    } finally {
      await act(async () => pending.release());
    }
    await waitFor(() => expect(hook.result.current.view?.zoom).toBe(110));
    expect(document.activeElement).toBe(input);
  });
  it("keeps a failed zoom write guarded while its editable dialog stays open", async () => {
    const request = vi.spyOn(Client.prototype, "request");
    const hook = mount("ajustes-error", <Hub />);
    await loaded(hook);
    fireEvent.keyDown(window, { key: "k", ctrlKey: true });
    const dialog = await screen.findByRole("dialog");
    const input = within(dialog).getByRole("combobox");
    input.focus();
    fireEvent.keyDown(input, { key: "+", ctrlKey: true });
    await waitFor(() =>
      expect(hook.result.current.error?.detail.kind).toBe("io"),
    );
    fireEvent.keyDown(input, { key: "-", ctrlKey: true });
    expect(
      request.mock.calls.filter(
        ([request]) => request.method === "settings.update",
      ),
    ).toHaveLength(1);
    expect(dialog.isConnected).toBe(true);
    expect(document.activeElement).toBe(input);
  });
  it("changes only effective zoom on resize and restores the saved request without a write", async () => {
    const request = vi.spyOn(Client.prototype, "request");
    const hook = mount("ajustes-base", <General />);
    await loaded(hook);
    const saved = hook.result.current.view?.zoom;
    act(() => {
      vi.stubGlobal("innerWidth", 1000);
      vi.stubGlobal("innerHeight", 600);
      fireEvent(window, new Event("resize"));
    });
    expect(document.documentElement.style.zoom).toBe("0.9");
    expect(hook.result.current.view?.zoom).toBe(saved);
    act(() => {
      vi.stubGlobal("innerWidth", 1920);
      vi.stubGlobal("innerHeight", 1080);
      fireEvent(window, new Event("resize"));
    });
    expect(document.documentElement.style.zoom).toBe(
      String((saved ?? 100) / 100),
    );
    expect(
      request.mock.calls.filter(
        ([value]) => value.method === "settings.update",
      ),
    ).toHaveLength(0);
  });
  it("rechecks the revision of a painted sidebar button before sending", async () => {
    const request = vi.spyOn(Client.prototype, "request");
    const hook = mount("launcher-ready", <Hub />);
    await loaded(hook);
    const button = await miniLaunch();
    await waitFor(() =>
      expect(caches.at(-1)?.getQueryState(["launcher"])?.fetchStatus).toBe(
        "idle",
      ),
    );
    const cache = caches.at(-1),
      view = structuredClone(cache?.getQueryData<LauncherView>(["launcher"]));
    if (!cache || !view) throw new Error("Missing snapshot");
    view.revision = "f".repeat(64);
    act(() => {
      cache.setQueryData(["launcher"], view);
      fireEvent.click(button);
    });
    expect(
      request.mock.calls.filter(
        ([value]) => value.method === "launcher.launchChecked",
      ),
    ).toHaveLength(0);
    await waitFor(() =>
      expect(document.querySelector(".v-toast")).toBeTruthy(),
    );
  });
  it("accepts the host's conflicting snapshot without retrying a sidebar launch", async () => {
    const hook = mount("launcher-ready", <Hub />);
    await loaded(hook);
    const button = await miniLaunch();
    await waitFor(() =>
      expect(caches.at(-1)?.getQueryState(["launcher"])?.fetchStatus).toBe(
        "idle",
      ),
    );
    const cache = caches.at(-1),
      current = structuredClone(
        cache?.getQueryData<LauncherView>(["launcher"]),
      );
    if (!cache || !current) throw new Error("Missing snapshot");
    current.revision = "e".repeat(64);
    const original = Client.prototype.request;
    const request = vi
      .spyOn(Client.prototype, "request")
      .mockImplementation(async function (this: Client, value) {
        if (value.method === "launcher.launchChecked")
          throw new HostFailure({ kind: "launcherConflict", current });
        if (value.method === "launcher.get")
          return { method: "launcher.get", value: current };
        return original.call(this, value);
      });
    fireEvent.click(button);
    await waitFor(() =>
      expect(cache.getQueryData<LauncherView>(["launcher"])?.revision).toBe(
        current.revision,
      ),
    );
    expect(
      request.mock.calls.filter(
        ([value]) => value.method === "launcher.launchChecked",
      ),
    ).toHaveLength(1);
    expect(document.querySelector(".v-toast")).toBeTruthy();
  });
  it("launches a sidebar profile with its read revision, with one pending guard shared by Ctrl L", async () => {
    const pending = hold("launcher.launchChecked");
    const request = vi.spyOn(Client.prototype, "request");
    const hook = mount("launcher-ready", <Hub />);
    await loaded(hook);
    const button = await miniLaunch();
    await waitFor(() =>
      expect(caches.at(-1)?.getQueryState(["launcher"])?.fetchStatus).toBe(
        "idle",
      ),
    );
    const view = caches.at(-1)?.getQueryData<LauncherView>(["launcher"]);
    if (!view) throw new Error("Missing launcher snapshot");
    fireEvent.click(button);
    fireEvent.click(button);
    fireEvent.keyDown(window, { key: "l", ctrlKey: true });
    await waitFor(() => expect(pending.calls()).toBe(1));
    expect(
      request.mock.calls.filter(
        ([value]) => value.method === "launcher.favorite",
      ),
    ).toHaveLength(0);
    expect(
      request.mock.calls.find(
        ([value]) => value.method === "launcher.launchChecked",
      )?.[0],
    ).toEqual({
      method: "launcher.launchChecked",
      armedGeneration: "a".repeat(64),
      profile: view.profiles[0].id,
      baseRevision: view.revision,
    });
    await act(async () => pending.release());
  });
  it.each(["live", "unverified", "blocked", "running", "gate"])(
    "does not send sidebar launches with %s",
    async (reason) => {
      const request = vi.spyOn(Client.prototype, "request");
      const hook = mount("launcher-ready", <Hub />);
      await loaded(hook);
      const button = await miniLaunch();
      await waitFor(() =>
        expect(caches.at(-1)?.getQueryState(["launcher"])?.fetchStatus).toBe(
          "idle",
        ),
      );
      const cache = caches.at(-1),
        core = structuredClone(cache?.getQueryData<CoreStatus>(coreKey)),
        view = structuredClone(cache?.getQueryData<LauncherView>(["launcher"]));
      if (!cache || !core || !view) throw new Error("Missing snapshots");
      if (reason === "live") core.live = true;
      if (reason === "unverified") core.access.verified = false;
      if (reason === "blocked") core.access.blocked = true;
      if (reason === "running") view.running = true;
      const gate = document.createElement("dialog");
      if (reason === "gate") {
        gate.open = true;
        document.body.append(gate);
      }
      try {
        act(() => {
          cache.setQueryData(coreKey, core);
          cache.setQueryData(["launcher"], view);
          fireEvent.click(button);
        });
        expect(
          request.mock.calls.filter(
            ([value]) => value.method === "launcher.launchChecked",
          ),
        ).toHaveLength(0);
        await waitFor(() =>
          expect(document.querySelector(".v-toast")).toBeTruthy(),
        );
      } finally {
        gate.remove();
      }
    },
  );
  it("keeps the profile panel updated after leaving Launcher without duplicate wire watches", async () => {
    const wire = vi.spyOn(MessagePort.prototype, "postMessage");
    const hook = mount("launcher-ready", <Hub />);
    await loaded(hook);
    const count = (kind: string) =>
      wire.mock.calls.filter(
        ([message]) => message.kind === kind && message.topic === "launcher",
      ).length;
    await waitFor(() => expect(count("subscribe")).toBe(1));
    fireEvent.click(screen.getByRole("button", { name: "Lanzador" }));
    await screen.findAllByRole("button", { name: /Nuevo perfil/ });
    fireEvent.click(screen.getByRole("button", { name: "Ajustes" }));
    await screen.findByRole("heading", { name: "General" });
    expect(count("subscribe")).toBe(1);
    expect(count("unsubscribe")).toBe(0);
    const client = [...connections][0],
      view = caches.at(-1)?.getQueryData<LauncherView>(["launcher"]);
    if (!client || !view) throw new Error("Missing connection/snapshot");
    await act(async () => {
      await client.request({
        method: "launcher.profile.duplicate",
        id: view.profiles[0].id,
        baseRevision: view.revision,
      });
    });
    fireEvent.click(screen.getByRole("button", { name: "Lanzador" }));
    fireEvent.click(await screen.findByRole("tab", { name: "Perfiles" }));
    const panel = await screen.findByRole("navigation", {
      name: "Perfiles, panel",
    });
    await waitFor(() =>
      expect(panel.querySelectorAll(".v-launcher-profile-row")).toHaveLength(
        view.profiles.length + 1,
      ),
    );
    expect(count("subscribe")).toBe(1);
  });

  it("does not change the selected profile when the host declines a rail launch", async () => {
    const original = Client.prototype.request;
    vi.spyOn(Client.prototype, "request").mockImplementation(function (
      this: Client,
      value,
    ) {
      if (value.method === "launcher.launchChecked")
        return Promise.reject(new HostFailure({ kind: "rejected" }));
      return original.call(this, value);
    });
    const hook = mount("launcher-ready", <Hub />);
    await loaded(hook);
    const button = await miniLaunch();
    const cache = caches.at(-1);
    if (!cache) throw new Error("Missing cache");
    await waitFor(() =>
      expect(cache.getQueryState(["launcher"])?.fetchStatus).toBe("idle"),
    );
    cache.setQueryData(["launcher", "selection"], "keep-selection");
    fireEvent.click(button);
    await waitFor(() =>
      expect(document.querySelector(".v-toast")?.textContent).toContain(
        "No se pudo lanzar el perfil",
      ),
    );
    expect(cache.getQueryData(["launcher", "selection"])).toBe(
      "keep-selection",
    );
  });
  it.each(["rail", "screen"])(
    "shares a pending launch lease when %s is clicked first",
    async (first) => {
      const gate = hold("launcher.launchChecked");
      const hook = mount("launcher-ready", <Hub />);
      await loaded(hook);
      await miniLaunch();
      fireEvent.click(screen.getByRole("button", { name: "Lanzador" }));
      await waitFor(() =>
        expect(document.querySelector(".v-launcher-launch")).toBeTruthy(),
      );
      const launch =
        document.querySelector<HTMLButtonElement>(".v-launcher-launch");
      if (!launch) throw new Error("Missing Launcher launch button");
      const rail = await miniLaunch();
      await waitFor(() =>
        expect(caches.at(-1)?.getQueryState(["launcher"])?.fetchStatus).toBe(
          "idle",
        ),
      );
      try {
        act(() => {
          fireEvent.click(first === "rail" ? rail : launch);
          fireEvent.click(first === "rail" ? launch : rail);
        });
        await waitFor(() => expect(gate.calls()).toBe(1));
      } finally {
        await act(async () => gate.release());
      }
    },
  );
  it("explains a failed favorite request using its own action text", async () => {
    const original = Client.prototype.request;
    vi.spyOn(Client.prototype, "request").mockImplementation(function (
      this: Client,
      value,
    ) {
      if (value.method === "launcher.launchChecked")
        return Promise.reject(new HostFailure({ kind: "io" }));
      return original.call(this, value);
    });
    const hook = mount("launcher-ready", <Hub />);
    await loaded(hook);
    fireEvent.keyDown(window, { key: "l", ctrlKey: true });
    await waitFor(() =>
      expect(document.querySelector(".v-toast")?.textContent).toContain(
        t("shell.favoriteFailed"),
      ),
    );
  });
  it("retries only the losing intent and preserves the winner", async () => {
    const hook = mount("ajustes-conflicto");
    await conflict(hook);
    expect(hook.result.current.view?.general.updates).toBe(false);
    expect(await hook.guard("window")).toBe(false);
    await act(async () => hook.result.current.retry());
    await waitFor(() =>
      expect(hook.result.current.view?.general.minimized).toBe(true),
    );
    expect(hook.result.current.view?.general.updates).toBe(false);
    expect(hook.result.current.error).toBeUndefined();
    expect(await hook.guard("window")).toBe(true);
  });
  it("discards a failed intent without writing it", async () => {
    const hook = mount("ajustes-conflicto");
    await conflict(hook);
    await act(async () => hook.result.current.discard());
    await waitFor(() => expect(hook.result.current.error).toBeUndefined());
    expect(hook.result.current.view?.general.minimized).toBe(false);
    expect(hook.result.current.view?.general.updates).toBe(false);
    expect(await hook.guard("window")).toBe(true);
  });
  it("allows Live to close and forgets a failed intent", async () => {
    const hook = mount("ajustes-conflicto");
    await conflict(hook);
    expect(await hook.guard("window")).toBe(false);
    let allowed: boolean | undefined;
    await act(async () => {
      allowed = await hook.guard("live");
    });
    expect(allowed).toBe(true);
    expect(hook.result.current.error).toBeUndefined();
    expect(hook.result.current.view?.general.minimized).toBe(false);
    expect(await hook.guard("window")).toBe(true);
  });
  it.each(["ajustes-error", "ajustes-protegidos"])(
    "announces %s without overwriting the confirmed value",
    async (scene) => {
      const hook = mount(scene);
      await loaded(hook);
      act(() =>
        hook.result.current.update({ field: "minimized", value: true }),
      );
      await waitFor(() =>
        expect(hook.result.current.error?.detail.kind).toBe(
          scene === "ajustes-error" ? "io" : "protected",
        ),
      );
      expect(hook.result.current.view?.general.minimized).toBe(false);
      expect(await hook.guard("window")).toBe(false);
    },
  );
  it("does not send another update while a request is busy", async () => {
    const pending = hold("settings.update");
    const hook = mount();
    await loaded(hook);
    act(() => {
      hook.result.current.update({ field: "minimized", value: true });
      hook.result.current.update({ field: "palette", value: "rose" });
    });
    await waitFor(() => expect(hook.result.current.pending).toBe(true));
    await waitFor(() => expect(pending.calls()).toBe(1));
    await act(async () => pending.release());
    await waitFor(() =>
      expect(hook.result.current.view?.general.minimized).toBe(true),
    );
    expect(hook.result.current.view?.appearance.palette).toBe("vantare");
  });
  it.each([
    ["ajustes-error", "settings.failed"],
    ["ajustes-conflicto", "settings.conflict"],
  ] as const)(
    "keeps %s and its actions once, outside Settings",
    async (scene, title) => {
      // Inicio mide su tamaño y jsdom no trae ResizeObserver.
      vi.stubGlobal(
        "ResizeObserver",
        class {
          observe() {}
          unobserve() {}
          disconnect() {}
        },
      );
      const hook = mount(
        scene,
        <>
          <Outside />
          <Hub />
        </>,
      );
      await loaded(hook);
      const user = userEvent.setup();
      await user.click(
        screen.getByRole("button", { name: "Fuera de Ajustes" }),
      );
      fireEvent.keyDown(window, { key: "=", ctrlKey: true });
      await waitFor(() => expect(hook.result.current.error).toBeDefined());
      expect(
        screen.getByRole("button", { name: t("settings.retry") }),
      ).toBeDefined();
      expect(
        screen.getByRole("button", { name: t("settings.discard") }),
      ).toBeDefined();
      // Una sola vez: en la barra, sin repetirlo en un mensaje ni explicarlo.
      expect(screen.getAllByText(t(title))).toHaveLength(1);
      // La explicación no se ve; llega por teclado y lector desde sus botones.
      const retry = screen.getByRole("button", { name: t("settings.retry") });
      const help = document.getElementById(
        retry.getAttribute("aria-describedby") ?? "",
      );
      expect(help?.textContent).toBe(t(`${title}Help`));
      expect(help?.closest(".v-callout")).toBeNull();
      expect(help?.closest("[hidden]")).not.toBeNull();
      await user.click(
        screen.getByRole("button", { name: t("settings.discard") }),
      );
      await waitFor(() => expect(hook.result.current.error).toBeUndefined());
    },
  );
  it("does not relaunch a favorite on repeated keydown or while pending", async () => {
    const pending = hold("launcher.launchChecked");
    const hook = mount("launcher-ready", <Hub />);
    await loaded(hook);
    fireEvent.keyDown(window, { key: "l", ctrlKey: true, repeat: true });
    expect(pending.calls()).toBe(0);
    fireEvent.keyDown(window, { key: "l", ctrlKey: true });
    fireEvent.keyDown(window, { key: "l", ctrlKey: true });
    await waitFor(() => expect(pending.calls()).toBe(1));
    await act(async () => pending.release());
  });
  it("does not dispatch the favorite shortcut without verified access", async () => {
    const pending = hold("launcher.launchChecked");
    const hook = mount("ajustes-base", <Hub />);
    await loaded(hook);
    fireEvent.keyDown(window, { key: "l", ctrlKey: true });
    expect(pending.calls()).toBe(0);
  });
  it("never launches with extended modifiers or AltGr, with a positive Ctrl L control", async () => {
    const pending = hold("launcher.launchChecked");
    const hook = mount("launcher-ready", <Hub />);
    await loaded(hook);
    fireEvent.keyDown(window, { key: "l", ctrlKey: true, altKey: true });
    fireEvent.keyDown(window, { key: "l", ctrlKey: true, shiftKey: true });
    const altGr = new KeyboardEvent("keydown", {
      key: "@",
      ctrlKey: true,
      altKey: true,
      cancelable: true,
    });
    window.dispatchEvent(altGr);
    expect(altGr.defaultPrevented).toBe(false);
    expect(pending.calls()).toBe(0);
    fireEvent.keyDown(window, { key: "l", ctrlKey: true });
    await waitFor(() => expect(pending.calls()).toBe(1));
    await act(async () => pending.release());
  });
  it("does not toggle the sidebar or palette again when a key is held", async () => {
    const hook = mount("launcher-ready", <Hub />);
    await loaded(hook);
    const sidebar = () => document.querySelector(".v-sidebar")?.className;
    const before = sidebar();
    fireEvent.keyDown(window, { key: "b", ctrlKey: true });
    const after = sidebar();
    expect(after).not.toBe(before);
    fireEvent.keyDown(window, { key: "b", ctrlKey: true, repeat: true });
    expect(sidebar()).toBe(after);
    fireEvent.keyDown(window, { key: "k", ctrlKey: true });
    await waitFor(() =>
      expect(document.querySelector("[data-command-palette]")).toBeTruthy(),
    );
    fireEvent.keyDown(window, { key: "k", ctrlKey: true, repeat: true });
    expect(document.querySelector("[data-command-palette]")).toBeTruthy();
  });
});

describe("saving keeps keyboard controls focusable", () => {
  it.each([
    ["Claro u oscuro", "Claro"],
    ["Espacio entre filas", "Compacto"],
    ["Letra", "Segoe UI"],
  ])("keeps %s focused through two arrows while saving", async (group, key) => {
    const pending = hold("settings.update");
    const hook = mount("ajustes-base", <Appearance />);
    await loaded(hook);
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: key }));
    await waitFor(() => expect(hook.result.current.pending).toBe(true));
    await user.keyboard("{ArrowRight}{ArrowRight}");
    expect(
      screen
        .getByRole("group", { name: group })
        .contains(document.activeElement),
    ).toBe(true);
    await waitFor(() => expect(pending.calls()).toBe(1));
    await act(async () => pending.release());
  });
  it("says it in the row of the setting that failed and goes back to what is saved", async () => {
    const hook = mount("ajustes-error", <General />);
    await loaded(hook);
    const control = screen.getByRole("switch", { name: "Empezar minimizado" });
    await userEvent.setup().click(control);
    const alert = await screen.findByRole("alert");
    expect(alert.textContent).toBe(
      "No se ha podido guardar. Se queda como estaba.",
    );
    expect(alert.closest("[data-fila]")?.getAttribute("data-fila")).toBe(
      "minimized",
    );
    expect(control.getAttribute("aria-checked")).toBe("false");
    await waitFor(() => expect(hook.result.current.error).toBeUndefined());
    expect(await hook.guard("window")).toBe(true);
  });
});

describe("visual QA avatar projection", () => {
  it("loads the demo name without requiring a visit to Account", async () => {
    const request = vi.spyOn(Client.prototype, "request");
    const hook = mount("visual-dark:ajustes-con-diseno", <Hub />);
    await loaded(hook);
    expect((await screen.findByLabelText("Marco Vidal")).textContent).toBe(
      "MV",
    );
    expect(screen.getByRole("heading", { name: /^General$/ })).toBeTruthy();
    expect(
      request.mock.calls.some(([request]) => request.method === "pilot.load"),
    ).toBe(false);
  });
});

describe("Rendimiento y atajos over the simulated host", () => {
  it("saves the global level, keeps focus through pending arrows and reads it back", async () => {
    const gate = hold("settings.update");
    const hook = mount("ajustes-con-diseno", <Performance />);
    await loaded(hook);
    const radio = screen.getByRole("radio", { name: t("track.balanced") });
    radio.focus();
    await userEvent.setup().keyboard("{ArrowRight}{ArrowRight}");
    expect(gate.calls()).toBe(1);
    expect(document.activeElement).not.toBe(document.body);
    await act(async () => gate.release());
    await waitFor(() =>
      expect(hook.result.current.view?.track.level).toBe("economy"),
    );
  });
  it("saves hide off track independently of other preferences", async () => {
    const hook = mount("ajustes-con-diseno", <Performance />);
    await loaded(hook);
    await userEvent
      .setup()
      .click(screen.getByRole("switch", { name: trackText.hide }));
    await waitFor(() =>
      expect(hook.result.current.view?.track.hideOffTrack).toBe(true),
    );
    expect(hook.result.current.view?.general.density).toBe("balanced");
  });
  it("reads profile shortcuts without launching or registering them", async () => {
    const request = vi.spyOn(Client.prototype, "request");
    const hook = mount("ajustes-base", <Shortcuts />);
    await loaded(hook);
    await screen.findByText("Ctrl Alt F8");
    for (const heading of [
      "Lanzar un perfil, también con el juego delante",
      "Con Vantare delante",
    ])
      expect(screen.getByRole("heading", { name: heading })).toBeTruthy();
    for (const label of ["Ctrl +", "Ctrl −", "Ctrl 0", "Ctrl Mayús N"])
      expect(screen.getByText(label)).toBeTruthy();
    expect(
      request.mock.calls.some(([value]) => value.method === "shortcuts.get"),
    ).toBe(true);
    expect(
      request.mock.calls.some(
        ([value]) => value.method === "launcher.favorite",
      ),
    ).toBe(false);
  });
  it("changes a Hub key, refuses the ones in use and restores the default", async () => {
    localStorage.clear();
    const hook = mount("ajustes-base", <Shortcuts />);
    await loaded(hook);
    const user = userEvent.setup();
    const sidebar = () =>
      screen.getByRole("button", { name: /^Plegar el menú: / });
    await user.click(sidebar());
    fireEvent.keyDown(window, { key: "k", code: "KeyK", ctrlKey: true });
    expect(
      screen.getByText("Ctrl K ya abre el buscador. Pulsa otra."),
    ).toBeTruthy();
    fireEvent.keyDown(window, { key: "v", code: "KeyV", ctrlKey: true });
    expect(screen.getByText("Ctrl V es de Windows. Pulsa otra.")).toBeTruthy();
    fireEvent.keyDown(window, { key: "j", code: "KeyJ" });
    expect(screen.getByText("Añade Ctrl o Alt.")).toBeTruthy();
    fireEvent.keyDown(window, { key: "j", code: "KeyJ", ctrlKey: true });
    await waitFor(() => expect(sidebar().textContent).toBe("Ctrl J"));
    await user.click(screen.getByRole("button", { name: "Volver a Ctrl B" }));
    expect(sidebar().textContent).toBe("Ctrl B");
    localStorage.clear();
  });
});

describe("shortcut reference state", () => {
  it("shows the native empty profile row only in visual QA", async () => {
    const hook = mount("visual-dark:ajustes-con-diseno", <Shortcuts />);
    await loaded(hook);
    await screen.findByText("Todavía no tienes perfiles");
    expect(screen.queryByText("Ctrl Alt F8")).toBeNull();
  });
});

describe("layout availability and shortcut read failures", () => {
  it("offers no level until the core has a layout", async () => {
    const request = vi.spyOn(Client.prototype, "request");
    const hook = mount("ajustes-base", <Performance />);
    await loaded(hook);
    await screen.findByText(trackText.noDesign);
    expect(screen.queryByRole("radio")).toBeNull();
    expect(
      request.mock.calls.filter(
        ([value]) => value.method === "settings.update",
      ),
    ).toHaveLength(0);
  });
  it("does not edit a protected layout", async () => {
    const hook = mount("ajustes-layout-protegido", <Performance />);
    await loaded(hook);
    await screen.findByText(trackText.badDesign);
    expect(screen.queryByRole("radio")).toBeNull();
  });
  it("shows shortcut failures with an explicit reload action", async () => {
    const hook = mount("atajos-error", <Shortcuts />);
    await loaded(hook);
    await screen.findByText("No se pueden leer tus perfiles");
    expect(
      screen.getByRole("button", { name: "Volver a leerlos" }),
    ).toBeTruthy();
  });
  it("keeps level keyboard focus even with the core offline", async () => {
    const hook = mount("ajustes-con-diseno", <Performance />);
    await loaded(hook);
    const radio = screen.getByRole("radio", { name: t("track.balanced") });
    radio.focus();
    await userEvent.setup().keyboard("{ArrowRight}");
    expect(document.activeElement).not.toBe(document.body);
    await waitFor(() =>
      expect(hook.result.current.view?.track.level).toBe("economy"),
    );
  });
});

describe("Versión over the simulated host", () => {
  const restart = () => screen.queryByRole("button", { name: help.restart });
  it("reads staged information and sends one restart request", async () => {
    const request = vi.spyOn(Client.prototype, "request");
    const hook = mount("actualizacion-lista", <Help />);
    await loaded(hook);
    await userEvent
      .setup()
      .click(await screen.findByRole("button", { name: help.restart }));
    await waitFor(() =>
      expect(
        request.mock.calls.filter(
          ([value]) => value.method === "updates.restart",
        ),
      ).toHaveLength(1),
    );
  });
  it("announces a vetoed restart in its row", async () => {
    let veto: Parameters<Client["onCloseVeto"]>[0] | undefined;
    vi.spyOn(Client.prototype, "onCloseVeto").mockImplementation((listener) => {
      veto = listener;
      return () => {};
    });
    const hook = mount("actualizacion-lista", <Help />);
    await loaded(hook);
    await screen.findByRole("button", { name: help.restart });
    act(() => veto?.("restart"));
    expect(screen.getByText(help.restartVeto)).toBeTruthy();
    expect(restart()).toBeTruthy();
  });
  it("shows a read error and keeps reload available", async () => {
    const hook = mount("actualizacion-error", <Help />);
    await loaded(hook);
    await screen.findByText(help.invalid);
    expect(restart()).toBeNull();
  });
  it("does not offer installation in a development checkout", async () => {
    const hook = mount("ajustes-base", <Help />);
    await loaded(hook);
    await screen.findByText(help.loose);
    expect(restart()).toBeNull();
    expect(screen.queryByRole("button", { name: help.search })).toBeNull();
  });
  it("vetoes restart if a settings save failed but permits Live", async () => {
    const hook = mount("ajustes-error");
    await loaded(hook);
    act(() => hook.result.current.update({ field: "minimized", value: true }));
    await waitFor(() => expect(hook.result.current.error).toBeDefined());
    expect(await hook.guard("restart")).toBe(false);
    expect(await hook.guard("live")).toBe(true);
  });
});

describe("Privacidad and Diagnóstico over the simulated host", () => {
  it("keeps choices reachable during a transient cleanup lock", async () => {
    mount("privacidad-limpieza-ocupada", <Privacy />);
    await screen.findByText(privacyPage.cleanup);
    const choice = screen.getByRole("switch", { name: privacyPage.crashes });
    expect(choice.hasAttribute("disabled")).toBe(false);
    await userEvent.setup().click(choice);
    await waitFor(() =>
      expect(choice.getAttribute("aria-checked")).toBe("true"),
    );
    await waitFor(() =>
      expect(screen.queryByText(privacyPage.cleanup)).toBeNull(),
    );
  });
  it("acknowledges a durable choice with cleanup pending without conflict or unsaved guard", async () => {
    const hook = mount("privacidad-limpieza-error", <Privacy />);
    const choice = await screen.findByRole("switch", {
      name: privacyPage.crashes,
    });
    await userEvent.setup().click(choice);
    await screen.findByText(privacyPage.cleanup);
    expect(choice.getAttribute("aria-checked")).toBe("true");
    expect(screen.queryByRole("alert")).toBeNull();
    expect(await hook.guard("window")).toBe(true);
  });
  it("saves an explicit local choice without enabling the other permission", async () => {
    const hook = mount("privacidad-mail", <Privacy />);
    await loaded(hook);
    const user = userEvent.setup();
    const crashes = await screen.findByRole("switch", {
      name: privacyPage.crashes,
    });
    await user.click(crashes);
    await waitFor(() =>
      expect(crashes.getAttribute("aria-checked")).toBe("true"),
    );
    expect(
      screen
        .getByRole("switch", { name: privacyPage.usage })
        .getAttribute("aria-checked"),
    ).toBe("false");
    const mail = screen.getByRole("switch", { name: privacyPage.mail });
    await waitFor(() => expect(mail.hasAttribute("data-disabled")).toBe(false));
    await user.click(mail);
    await waitFor(() => expect(mail.getAttribute("aria-checked")).toBe("true"));
  });
  it("loads the visual settings session email choice and keeps its actions keyboard usable", async () => {
    const request = vi.spyOn(Client.prototype, "request");
    const hook = mount("visual-dark:ajustes-con-diseno", <Privacy />);
    await loaded(hook);
    const mail = await screen.findByRole("switch", { name: privacyPage.mail });
    await waitFor(() => expect(mail.hasAttribute("data-disabled")).toBe(false));
    const user = userEvent.setup();
    mail.focus();
    await user.keyboard(" ");
    await waitFor(() => expect(mail.getAttribute("aria-checked")).toBe("true"));
    expect(
      request.mock.calls
        .filter(([value]) => value.method === "mail.set")
        .map(([value]) => value),
    ).toEqual([{ method: "mail.set", consent: true, source: "settings" }]);
    for (const name of [privacyPage.crashes, privacyPage.usage])
      expect(
        screen.getByRole("switch", { name }).getAttribute("aria-checked"),
      ).toBe("false");
  });
  it("keeps the unknown email choice in other visual scenes", async () => {
    const hook = mount("visual-dark:privacidad-uso", <Privacy />);
    await loaded(hook);
    await screen.findByText(privacyPage.mailSignIn);
    expect(
      screen
        .getByRole("switch", { name: privacyPage.mail })
        .getAttribute("aria-checked"),
    ).toBe("false");
  });
  it("retries only the failed privacy field after a conflict", async () => {
    const hook = mount("privacidad-conflicto", <Privacy />);
    await loaded(hook);
    const user = userEvent.setup();
    const crashes = await screen.findByRole("switch", {
      name: privacyPage.crashes,
    });
    await user.click(crashes);
    await screen.findByRole("alert");
    expect(
      screen
        .getByRole("switch", { name: privacyPage.usage })
        .getAttribute("aria-checked"),
    ).toBe("true");
    await user.click(screen.getByRole("button", { name: "Reintentar" }));
    await waitFor(() =>
      expect(crashes.getAttribute("aria-checked")).toBe("true"),
    );
    expect(
      screen
        .getByRole("switch", { name: privacyPage.usage })
        .getAttribute("aria-checked"),
    ).toBe("true");
  });
  it("protects an unreadable privacy document and reports Busy without changing consent", async () => {
    const hook = mount("privacidad-ocupada", <Privacy />);
    await loaded(hook);
    const crashes = await screen.findByRole("switch", {
      name: privacyPage.crashes,
    });
    await userEvent.setup().click(crashes);
    await screen.findByRole("alert");
    expect(crashes.getAttribute("aria-checked")).toBe("false");
    await userEvent
      .setup()
      .click(screen.getByRole("button", { name: "Descartar" }));
    await waitFor(() =>
      expect(screen.queryByRole("button", { name: "Reintentar" })).toBeNull(),
    );
  });
  it("puts the email switch back and says so when the change fails", async () => {
    const request = vi.spyOn(Client.prototype, "request");
    const hook = mount("privacidad-mail-error", <Privacy />);
    await loaded(hook);
    const mail = await screen.findByRole("switch", { name: privacyPage.mail });
    await waitFor(() => expect(mail.hasAttribute("data-disabled")).toBe(false));
    await userEvent.setup().click(mail);
    await screen.findByText(privacyPage.mailFailed);
    expect(mail.getAttribute("aria-checked")).toBe("false");
    expect(
      request.mock.calls.filter(([value]) => value.method === "mail.set"),
    ).toHaveLength(1);
  });
  it("shows a refused privacy policy action inline", async () => {
    const hook = mount("ajustes-base", <Privacy />);
    await loaded(hook);
    await userEvent
      .setup()
      .click(screen.getByRole("button", { name: "Leerla" }));
    await screen.findByText(privacyPage.policyFailed);
  });
  it("does not infer email permission while services are unavailable", async () => {
    const request = vi.spyOn(Client.prototype, "request");
    const hook = mount("ajustes-base", <Privacy />);
    await loaded(hook);
    await screen.findByText(privacyPage.mailOffline);
    const control = screen.getByRole("switch", { name: privacyPage.mail });
    await userEvent.setup().click(control);
    expect(control.getAttribute("aria-checked")).toBe("false");
    expect(
      request.mock.calls.filter(([value]) => value.method === "mail.set"),
    ).toHaveLength(0);
  });
  it("keeps a protected privacy document read only", async () => {
    const request = vi.spyOn(Client.prototype, "request");
    const hook = mount("privacidad-protegida", <Privacy />);
    await loaded(hook);
    await screen.findByText("Tus ajustes no se pueden cambiar ahora");
    const control = screen.getByRole("switch", { name: privacyPage.crashes });
    expect(control.getAttribute("aria-disabled")).toBe("true");
    await userEvent.setup().click(control);
    expect(
      request.mock.calls.filter(([value]) => value.method === "privacy.update"),
    ).toHaveLength(0);
  });
  it("prepares an allow-listed report then requests copy", async () => {
    const request = vi.spyOn(Client.prototype, "request");
    const hook = mount("diagnostico-observado", <Help />);
    await loaded(hook);
    const user = userEvent.setup();
    expect(
      screen.queryByRole("textbox", { name: help.reportLabel }),
    ).toBeNull();
    await user.click(await screen.findByRole("button", { name: help.see }));
    await screen.findByRole("textbox", { name: help.reportLabel });
    await user.click(screen.getByRole("button", { name: help.copy }));
    await screen.findByRole("button", { name: t("common.copied") });
    expect(
      request.mock.calls.filter(
        ([value]) => value.method === "diagnostics.copy",
      ),
    ).toHaveLength(1);
  });
});

describe("window controls over the simulated bridge", () => {
  it("reflects maximize/restore and closes through the existing client guard", async () => {
    const close = vi.spyOn(Client.prototype, "closeWindow");
    const hook = mount("ajustes-base", <WindowControls />);
    await loaded(hook);
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Maximizar" }));
    await user.click(await screen.findByRole("button", { name: "Restaurar" }));
    await screen.findByRole("button", { name: "Maximizar" });
    await user.click(screen.getByRole("button", { name: "Cerrar ventana" }));
    expect(close).toHaveBeenCalledOnce();
  });
});

describe("Soporte en Versión y ayuda", () => {
  it("mantiene a mano el enlace de Discord", async () => {
    const hook = mount("ajustes-base", <Help />);
    await loaded(hook);
    // Issue 3036: el soporte está en Ajustes y en Cuenta.
    expect(screen.getByRole("link", { name: help.discordAction })).toBeTruthy();
  });
});

/** El coche favorito del formulario de datos de piloto, ya abierto. */
async function pilotCar() {
  fireEvent.click(
    await screen.findByRole("button", {
      name: /^(Cambiar|Rellenar) tus datos$/,
    }),
  );
  return screen.getByRole("textbox", {
    name: cuentaText.car,
  }) as HTMLInputElement;
}
const savePilot = () =>
  screen.getByRole("button", { name: cuentaText.pilotSave });
const field = (name: string) =>
  screen.getByRole("textbox", { name }) as HTMLInputElement;

describe("pilot data over the simulated host", () => {
  it("saves with the loaded revision, reloads the ACK and discards later edits", async () => {
    const request = vi.spyOn(Client.prototype, "request");
    mount("cuenta-base", <Cuenta />);
    fireEvent.change(await pilotCar(), { target: { value: "Coche QA" } });
    await userEvent.setup().click(savePilot());
    await waitFor(() =>
      expect(
        screen.queryByRole("textbox", { name: cuentaText.car }),
      ).toBeNull(),
    );
    expect(
      request.mock.calls.some(
        ([r]) =>
          r.method === "pilot.save" &&
          r.baseRevision === "1" &&
          r.fields.favoriteCar === "Coche QA",
      ),
    ).toBe(true);
    const car = await pilotCar();
    fireEvent.change(car, { target: { value: "Otra edición" } });
    await userEvent
      .setup()
      .click(screen.getByRole("button", { name: cuentaText.cancel }));
    expect((await pilotCar()).value).toBe("Coche QA");
  });
  it.each(["cuenta-error", "cuenta-ocupada", "cuenta-conflicto"])(
    "preserves the draft after %s and reloads only explicitly",
    async (scene) => {
      mount(scene, <Cuenta />);
      const car = await pilotCar();
      fireEvent.change(car, { target: { value: "Borrador QA" } });
      await userEvent.setup().click(savePilot());
      await screen.findByText(t("pilot.failed"));
      expect(car.value).toBe("Borrador QA");
      await userEvent
        .setup()
        .click(screen.getByRole("button", { name: t("pilot.reload") }));
      await waitFor(() =>
        expect(screen.queryByText(t("pilot.failed"))).toBeNull(),
      );
      expect(document.body.textContent).not.toContain("Borrador QA");
      if (scene === "cuenta-conflicto")
        expect(field(cuentaText.team).value).toBe("Cambio concurrente QA");
    },
  );
  it("retries a stale pilot revision preserving both the draft and concurrent fields", async () => {
    mount("cuenta-conflicto", <Cuenta />);
    fireEvent.change(await pilotCar(), { target: { value: "Mi borrador" } });
    const user = userEvent.setup();
    await user.click(savePilot());
    await user.click(
      await screen.findByRole("button", { name: t("pilot.retry") }),
    );
    // Guardado: el formulario se cierra y la ficha lleva las dos cosas.
    await waitFor(() => {
      expect(document.body.textContent).toContain("Mi borrador");
      expect(document.body.textContent).toContain("Cambio concurrente QA");
      expect(screen.queryByText(t("pilot.failed"))).toBeNull();
    });
  });
  it("keeps the pilot draft after leaving Cuenta and points back to it from Ajustes", async () => {
    mount(
      "cuenta-base",
      <ShellLayout
        header={<SectionTabsSlot />}
        sidebar={null}
        rail={<SectionRailSlot fallback={null} />}
      >
        <CuentaOrSettings />
      </ShellLayout>,
    );
    fireEvent.change(await pilotCar(), { target: { value: "Pendiente QA" } });
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "Ir a Ajustes" }));
    await screen.findByText(t("pilot.unsaved"));
    await user.click(
      screen.getByRole("button", { name: t("settings.account") }),
    );
    expect(
      (
        (await screen.findByRole("textbox", {
          name: cuentaText.car,
        })) as HTMLInputElement
      ).value,
    ).toBe("Pendiente QA");
  });
  it("opens Cuenta from its Ajustes tab", async () => {
    mount(
      "cuenta-base",
      <ShellLayout header={<SectionTabsSlot />} sidebar={null} rail={null}>
        <CuentaOrSettings start="settings" />
      </ShellLayout>,
    );
    await userEvent
      .setup()
      .click(await screen.findByRole("tab", { name: t("settings.account") }));
    expect(await screen.findByText(cuentaText.pilotTitle)).toBeTruthy();
  });
  it("keeps a reachable reload action when the core is disconnected", async () => {
    mount("cuenta-desconectada", <Cuenta />);
    await screen.findByText(t("pilot.unavailable"));
    const reload = screen.getByRole("button", { name: t("settings.reload") });
    reload.focus();
    expect(document.activeElement).toBe(reload);
  });
  it("vetoes ordinary close for a dirty draft but lets Live discard it", async () => {
    const guards: Guard[] = [];
    const add = Client.prototype.addCloseGuard;
    vi.spyOn(Client.prototype, "addCloseGuard").mockImplementation(function (
      this: Client,
      guard,
    ) {
      guards.push(guard);
      return add.call(this, guard);
    });
    mount("cuenta-base", <Cuenta />);
    fireEvent.change(await pilotCar(), { target: { value: "Pendiente" } });
    expect(await guards[0]("window")).toBe(false);
    let allowed = false;
    await act(async () => {
      allowed = await guards[0]("live");
    });
    expect(allowed).toBe(true);
  });
});

function RestartVeto({ guard }: { guard: () => boolean }) {
  const { client } = useHost();
  useEffect(() => client?.addCloseGuard(guard), [client, guard]);
  return null;
}
describe("restart feedback", () => {
  it("shows a vetoed restart instead of discarding another screen edit", async () => {
    const guard = vi.fn(() => false);
    const sent = vi.spyOn(Client.prototype, "send");
    mount(
      "actualizacion-lista",
      <>
        <RestartVeto guard={guard} />
        <Help />
      </>,
    );
    const restart = await screen.findByRole("button", {
      name: help.restart,
    });
    await userEvent.setup().click(restart);
    await screen.findByText(help.restartVeto);
    await waitFor(() =>
      expect(
        sent.mock.calls.some(
          ([message]) => message.kind === "closeAnswer" && !message.allow,
        ),
      ).toBe(true),
    );
    expect(guard).toHaveBeenCalledWith("restart");
    expect(screen.getByText(help.restartVeto)).toBeTruthy();
  });
  it("shows closing after accepted restart until the real window closes", async () => {
    mount("actualizacion-lista", <Help />);
    await userEvent
      .setup()
      .click(await screen.findByRole("button", { name: help.restart }));
    await screen.findByRole("button", { name: help.restarting });
  });
});

describe("notification preferences", () => {
  it("saves each notice on its own", async () => {
    const calls = vi.spyOn(Client.prototype, "request");
    const hook = mount("ajustes-base", <General />);
    await loaded(hook);
    for (const [name, field] of [
      ["Cuando haya una versión nueva", "updates"],
      ["Cuando el Lanzador acabe o falle", "launcher"],
    ] as const) {
      const before = hook.result.current.view?.general[field];
      fireEvent.click(screen.getByRole("switch", { name }));
      await waitFor(() =>
        expect(hook.result.current.view?.general[field]).toBe(!before),
      );
    }
    expect(
      calls.mock.calls.filter(([r]) => r.method === "settings.update"),
    ).toHaveLength(2);
  });
  it("offers the test notice only while Windows notices are on", async () => {
    const calls = vi.spyOn(Client.prototype, "request");
    const hook = mount("ajustes-base", <General />);
    await loaded(hook);
    vi.stubGlobal("vantare", { platform: "win32" });
    const control = screen.getByRole("switch", { name: "Avisos de Windows" });
    const test = () =>
      screen.queryByRole("button", { name: "Enviar uno de prueba" });
    await userEvent.setup().click(control);
    await waitFor(() =>
      expect(hook.result.current.view?.general.toasts).toBe(false),
    );
    expect(test()).toBeNull();
    await userEvent.setup().click(control);
    await waitFor(() =>
      expect(hook.result.current.view?.general.toasts).toBe(true),
    );
    await userEvent.setup().click(test() as HTMLElement);
    // El host simulado lo rechaza: se dice dónde mirar.
    await screen.findByText(
      "Windows no ha enseñado el aviso. Mira si tiene puesto «No molestar».",
    );
    expect(
      calls.mock.calls.some(([r]) => r.method === "notifications.test"),
    ).toBe(true);
  });
});

function LeaveAndReturn() {
  const [visible, setVisible] = useState(true);
  return (
    <>
      <button type="button" onClick={() => setVisible(!visible)}>
        Salir y volver
      </button>
      {visible && <Performance />}
    </>
  );
}
it("says when recording will change, also after leaving the page", async () => {
  const hook = mount("ajustes-base", <LeaveAndReturn />);
  await loaded(hook);
  const name = { name: trackText.record };
  fireEvent.click(await screen.findByRole("switch", name));
  await waitFor(() =>
    expect(hook.result.current.view?.general.grabacion).toBe(false),
  );
  expect(screen.getByText(trackText.recordOff)).toBeTruthy();
  const leave = screen.getByRole("button", { name: "Salir y volver" });
  fireEvent.click(leave);
  fireEvent.click(leave);
  expect(screen.getByText(trackText.recordOff)).toBeTruthy();
  fireEvent.click(screen.getByRole("switch", name));
  await waitFor(() =>
    expect(hook.result.current.view?.general.grabacion).toBe(true),
  );
  expect(screen.queryByText(trackText.recordOff)).toBeNull();
});
