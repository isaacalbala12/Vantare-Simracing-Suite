// @vitest-environment jsdom
import { CSPProvider } from "@base-ui/react/csp-provider";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { HostProvider } from "../src/renderer/app/Host";
import {
  SectionChromeProvider,
  SectionTabsSlot,
} from "../src/renderer/app/SectionChrome";
import { UiProvider } from "../src/renderer/app/UiState";
import { Client } from "../src/renderer/bridge/client";
import { engineer as text } from "../src/renderer/i18n/engineer.es";
import Engineer from "../src/renderer/ui/engineer/Engineer";

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  window.history.replaceState(null, "", "/");
});

function mount(scene: string) {
  window.history.replaceState(null, "", `/?escena=ingeniero-${scene}`);
  const sent = vi.spyOn(Client.prototype, "request");
  const cache = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  render(
    <QueryClientProvider client={cache}>
      <HostProvider>
        <UiProvider>
          <CSPProvider disableStyleElements>
            <SectionChromeProvider>
              <SectionTabsSlot />
              <Engineer />
            </SectionChromeProvider>
          </CSPProvider>
        </UiProvider>
      </HostProvider>
    </QueryClientProvider>,
  );
  return {
    saves: () =>
      sent.mock.calls.flatMap(([request]) =>
        request.method === "engineer.save" ? [request.settings] : [],
      ),
  };
}
const button = (name: string | RegExp) => screen.getByRole("button", { name });
const maybe = (name: string | RegExp) => screen.queryByRole("button", { name });
const big = () => document.querySelector(".h-eng-big")?.textContent;
const ready = (title: string) => waitFor(() => expect(big()).toBe(title));
const press = (key: string, extra: KeyboardEventInit = {}) =>
  fireEvent.keyDown(window, { key, code: key, ...extra });

it("shows the phrase it is playing, the one the core says", async () => {
  mount("encendido");
  await ready(text.on);
  fireEvent.click(button(text.test));
  await ready("«Coche a la izquierda»");
});

it("turns off at once and saves it", async () => {
  const host = mount("encendido");
  await ready(text.on);
  fireEvent.click(button(text.turnOff));
  await ready(text.off);
  await waitFor(() => expect(host.saves()).toMatchObject([{ enabled: false }]));
  expect(maybe(text.test)).toBeNull();
});

it("undoes and says so when it cannot be saved", async () => {
  mount("nosave");
  await ready(text.on);
  fireEvent.click(button(text.turnOff));
  await screen.findByText(text.notSaved);
  expect(big()).toBe(text.on);
});

it("says it is not running and offers nothing that needs it", async () => {
  mount("parado");
  await ready(text.notRunning);
  expect(maybe(text.test)).toBeNull();
  expect(button(text.turnOff)).toBeTruthy();
});

it("offers Spanish when the chosen voice is not installed", async () => {
  const host = mount("sinvoz");
  await ready(text.on);
  fireEvent.click(button(text.useSpanish));
  await waitFor(() => expect(host.saves()).toMatchObject([{ locale: "es" }]));
});

it("picks a lone function key, warns about F12 and keeps the old one if taken", async () => {
  const host = mount("encendido");
  await ready(text.on);
  const key = () => button(new RegExp(`^${text.muteKeyName}`));
  fireEvent.click(key());
  press("F12");
  expect(screen.getByRole("alert").textContent).toBe(text.keyF12);
  press("F9");
  await screen.findByText(text.keyProfile("F9", "Carrera"));
  expect(host.saves()).toMatchObject([{ muteKey: "f9" }]);
  expect(key().textContent).toBe("F8");
});

it("does not send to a key that only works with the game open", async () => {
  mount("callado");
  await ready(text.muted);
  expect(screen.getByText(text.mutedWaiting)).toBeTruthy();
  expect(screen.queryByText(text.mutedHelp("F8"))).toBeNull();
});

it("sets the level with one press", async () => {
  const host = mount("encendido");
  await ready(text.on);
  fireEvent.click(button(text.levels.danger));
  await waitFor(() =>
    expect(host.saves()).toMatchObject([
      { spotter: true, flags: true, fuel: false, pitstops: false, laps: false },
    ]),
  );
});

it("lists what it said, filtered by kind", async () => {
  mount("encendido");
  await ready(text.on);
  fireEvent.click(screen.getByRole("tab", { name: text.saidTab }));
  await screen.findByRole("heading", { name: "Carrera, Spa-Francorchamps" });
  expect(screen.getByText(text.alerts(12))).toBeTruthy();
  expect(screen.getByText(text.states.muted)).toBeTruthy();
  fireEvent.click(button(new RegExp(`^${text.shortFamilies.fuel}`)));
  expect(screen.queryByText("Coche a la derecha")).toBeNull();
  expect(screen.getByText("Queda un litro")).toBeTruthy();
});

it("says there is nothing yet before the first race", async () => {
  mount("primera");
  await ready(text.on);
  await screen.findByText(text.howRows[0][0]);
  fireEvent.click(screen.getByRole("tab", { name: text.saidTab }));
  await screen.findByText(text.emptyTitle);
});
