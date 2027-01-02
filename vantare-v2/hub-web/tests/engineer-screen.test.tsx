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
} from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import type { EngineerView } from "../src/contract/generated/contract";
import * as accState from "../src/renderer/app/AccState";
import { HostProvider } from "../src/renderer/app/Host";
import {
  SectionChromeProvider,
  SectionTabsSlot,
} from "../src/renderer/app/SectionChrome";
import { UiProvider } from "../src/renderer/app/UiState";
import { Client } from "../src/renderer/bridge/client";
import { engineer as text } from "../src/renderer/i18n/engineer.es";
import Engineer from "../src/renderer/ui/engineer/Engineer";
import { discordSupportUrl } from "../src/shared/support";
import { drafts, GrabDrafts } from "./drafts-grab";

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.restoreAllMocks();
  window.history.replaceState(null, "", "/");
});

function mount(scene: string) {
  window.history.replaceState(null, "", `/?escena=ingeniero-${scene}`);
  const sent = vi.spyOn(Client.prototype, "request");
  const cache = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  const tree = (screen: boolean) => (
    <QueryClientProvider client={cache}>
      <HostProvider>
        <UiProvider>
          <CSPProvider disableStyleElements>
            <SectionChromeProvider>
              <GrabDrafts />
              <SectionTabsSlot />
              {screen && <Engineer />}
            </SectionChromeProvider>
          </CSPProvider>
        </UiProvider>
      </HostProvider>
    </QueryClientProvider>
  );
  const ui = render(tree(true));
  return {
    cache,
    leave: () => ui.rerender(tree(false)),
    back: () => ui.rerender(tree(true)),
    previews: () =>
      sent.mock.calls.flatMap(([request]) =>
        request.method === "engineer.preview" ? [request.intent] : [],
      ),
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

// El núcleo elige la variante que suena y no la dice: no se escribe ninguna.
it("says it is testing the voice without quoting a phrase", async () => {
  mount("encendido");
  await ready(text.on);
  fireEvent.click(button(text.test));
  await ready(text.testingVoice);
  // «Lo último que dijo» sí cita avisos, y puede haber cargado ya.
  await screen.findAllByText(/Coche a la izquierda/);
  expect(document.querySelector(".h-eng-now")?.textContent).not.toContain(
    "Coche a la izquierda",
  );
});

it("tests the voice once, by itself, after being turned on", async () => {
  const host = mount("apagadovoz");
  await ready(text.offVoice);
  expect(host.previews()).toEqual([]);
  fireEvent.click(button(text.turnOn));
  await ready(text.testingVoice);
  expect(host.previews()).toEqual(["radio.check"]);
});

it("does not test the voice just by opening the screen", async () => {
  const host = mount("encendido");
  await ready(text.on);
  await act(() => new Promise((done) => setTimeout(done, 100)));
  expect(host.previews()).toEqual([]);
});

it("says the volume is at zero and raises it with one button", async () => {
  const host = mount("volumencero");
  await ready(text.on);
  expect(screen.getByText(text.volumeZero)).toBeTruthy();
  expect(maybe(text.test)).toBeNull();
  fireEvent.click(button(text.raiseVolume));
  await waitFor(() => expect(host.saves()).toMatchObject([{ volume: 70 }]));
});

it("offers support when not even the Spanish voice is installed", async () => {
  mount("soloescrito");
  await ready(text.writtenOnly);
  expect(
    screen.getByRole("link", { name: text.support }).getAttribute("href"),
  ).toBe(discordSupportUrl);
});

it("does not promise a voice in the languages that only have text", async () => {
  mount("sinvoz");
  await ready(text.writtenOnly);
  expect(screen.getByText(text.textOnly("Italiano"))).toBeTruthy();
  cleanup();
  mount("encendido");
  await ready(text.on);
  expect(screen.getByText(text.voiceOnly)).toBeTruthy();
});

it("offers only little and normal, and says what changes", async () => {
  const host = mount("encendido");
  await ready(text.on);
  const group = screen.getByRole("group", { name: text.level });
  expect(
    [...group.querySelectorAll("button")].map((item) => item.textContent),
  ).toEqual(["Poco", "Normal"]);
  fireEvent.click(button("Poco"));
  expect(button("Poco").getAttribute("aria-pressed")).toBe("true");
  await waitFor(() => expect(host.saves()).toMatchObject([{ chatter: "low" }]));
});

it("explains only the chosen level and says it on choosing", async () => {
  mount("encendido");
  await ready(text.on);
  const row = () => document.querySelector('[data-fila="chatter"]');
  // Las dos ocupan su sitio, para que la fila no cambie de alto; se ve una.
  const seen = () =>
    [...(row()?.querySelectorAll(".h-eng-levels > span") ?? [])]
      .filter((line) => !line.hasAttribute("data-off"))
      .map((line) => line.textContent);
  const heard = () => row()?.querySelector('[role="status"]')?.textContent;
  expect(seen()).toEqual([text.levelHelp.normal]);
  expect(heard()).toBe(text.levelHelp.normal);
  expect(row()?.querySelectorAll(".h-eng-levels > span")).toHaveLength(2);
  fireEvent.click(button("Poco"));
  expect(seen()).toEqual([text.levelHelp.low]);
  expect(heard()).toBe(text.levelHelp.low);
});

it("shows a saved high level as normal and keeps it", async () => {
  const host = mount("mucho");
  await ready(text.on);
  expect(button("Normal").getAttribute("aria-pressed")).toBe("true");
  fireEvent.click(button("Normal"));
  fireEvent.click(screen.getByRole("switch", { name: "Banderas" }));
  await waitFor(() =>
    expect(host.saves()).toMatchObject([{ chatter: "high", flags: false }]),
  );
  expect(host.saves()).toHaveLength(1);
});

it("has no switch for completed laps and keeps what was saved", async () => {
  const host = mount("vueltas");
  await ready(text.on);
  expect(screen.queryByRole("switch", { name: "Vueltas" })).toBeNull();
  expect(screen.getAllByRole("switch")).toHaveLength(4);
  fireEvent.click(screen.getByRole("switch", { name: "Banderas" }));
  await waitFor(() => expect(host.saves()).toMatchObject([{ laps: true }]));
  fireEvent.click(screen.getByRole("tab", { name: text.saidTab }));
  await screen.findByRole("heading", { name: "Carrera, Spa-Francorchamps" });
  expect(maybe(/^Vueltas/)).toBeNull();
});

it("says only when it speaks", () => {
  expect(text.onHelp).toBe("Habla en cuanto sales a pista.");
});

const wait = (ms: number) =>
  act(() => new Promise((done) => setTimeout(done, ms)));
// Mientras se guarda el botón está ocupado y no atiende.
const turnOn = async () => {
  await waitFor(() =>
    expect(button(text.turnOn).getAttribute("aria-busy")).not.toBe("true"),
  );
  fireEvent.click(button(text.turnOn));
};
const turnOff = () => fireEvent.click(button(text.turnOff));
const warnings = () =>
  screen.queryAllByRole("alert").map((item) => item.textContent);
/** Lo que llegaría del núcleo después. */
const arrives = (cache: QueryClient, change: object) =>
  act(async () => {
    cache.setQueryData(["engineer"], (view: object) => ({
      ...view,
      ...change,
    }));
  });

it("turning off and on again waits for the new one, without a false warning", async () => {
  const host = mount("apagadolento");
  await ready(text.offVoice);
  await turnOn();
  await ready(text.testingVoice);
  turnOff();
  await ready(text.offVoice);
  await turnOn();
  await waitFor(() => expect(big()).toBe(text.testingVoice), {
    timeout: 6000,
  });
  expect(warnings()).toEqual([]);
  // La primera, la que contestó el que se iba y la que sonó.
  expect(host.previews().length).toBeLessThanOrEqual(4);
}, 15000);

/** Los primeros `answers` los contesta esto; después, el núcleo de siempre. */
function answering(
  ...answers: ("disabled" | "old" | "muted" | "busy" | "noAccess")[]
) {
  const asked: string[] = [];
  vi.spyOn(Client.prototype, "request").mockImplementation(async function (
    this: Client,
    ...args: Parameters<typeof send>
  ) {
    const result = args[0].method === "engineer.preview" && answers.shift();
    if (!result) return send.apply(this, args);
    asked.push(result);
    return { method: "engineer.preview", result };
  });
  return asked;
}
/** Con el reloj de mentira: avanza solo y además se puede adelantar. */
const clocked = () => vi.useFakeTimers({ shouldAdvanceTime: true });
// A pasos: React solo corre sus efectos al cerrar cada `act`.
async function advance(ms: number) {
  for (let left = ms; left > 0; left -= 500)
    await act(() => vi.advanceTimersByTimeAsync(Math.min(500, left)));
}

// Sin marcha ya lo dice la pantalla: el saludo se olvida sin aviso.
it("drops the greeting after ten seconds, silently if it is not running", async () => {
  clocked();
  const host = mount("parado");
  await ready(text.notRunning);
  turnOff();
  await ready(text.offVoice);
  await turnOn();
  await ready(text.notRunning);
  await advance(11_000);
  expect(warnings()).toEqual([]);
  await arrives(host.cache, { running: true });
  await advance(2000);
  expect(big()).toBe(text.on);
  expect(button(text.test)).toBeTruthy();
  expect(warnings()).toEqual([]);
  expect(host.previews()).toEqual([]);
});

it("stops asking a running one that never takes the order", async () => {
  clocked();
  const host = mount("apagadosordo");
  await ready(text.offVoice);
  await turnOn();
  await advance(10_500);
  expect(warnings()).toEqual([text.results.noAnswer]);
  const asked = host.previews().length;
  expect(asked).toBeGreaterThan(3);
  await advance(10_000);
  expect(host.previews()).toHaveLength(asked);
});

it("is not revived by an answer that comes late", async () => {
  clocked();
  mount("apagadovoz");
  await ready(text.offVoice);
  const release: (() => void)[] = [];
  let asked = 0;
  vi.spyOn(Client.prototype, "request").mockImplementation(async function (
    this: Client,
    ...args: Parameters<typeof send>
  ) {
    if (args[0].method !== "engineer.preview") return send.apply(this, args);
    asked += 1;
    await new Promise<void>((done) => release.push(done));
    return { method: "engineer.preview", result: "disabled" };
  });
  await turnOn();
  await waitFor(() => expect(asked).toBe(1));
  await advance(10_500);
  await act(async () => release[0]?.());
  await advance(5000);
  expect(asked).toBe(1);
  expect(warnings()).toEqual([text.results.noAnswer]);
});

it("keeps the new greeting when the old answer arrives afterwards", async () => {
  mount("apagadovoz");
  await ready(text.offVoice);
  let release: (() => void) | undefined;
  let asked = 0;
  vi.spyOn(Client.prototype, "request").mockImplementation(async function (
    this: Client,
    ...args: Parameters<typeof send>
  ) {
    if (args[0].method !== "engineer.preview" || asked++)
      return send.apply(this, args);
    await new Promise<void>((done) => {
      release = done;
    });
    return { method: "engineer.preview", result: "busy" };
  });
  await turnOn();
  await waitFor(() => expect(asked).toBe(1));
  turnOff();
  await ready(text.offVoice);
  await turnOn();
  await ready(text.on);
  await act(async () => release?.());
  await ready(text.testingVoice);
  expect(warnings()).toEqual([]);
});

it("asks for the radio check with the button too", async () => {
  const host = mount("encendido");
  await ready(text.on);
  fireEvent.click(button(text.test));
  await ready(text.testingVoice);
  expect(host.previews()).toEqual(["radio.check"]);
});

it("does not warn about an answer on its way when the ten seconds end", async () => {
  clocked();
  const host = mount("parado");
  await ready(text.notRunning);
  turnOff();
  await ready(text.offVoice);
  let release: (() => void) | undefined;
  vi.spyOn(Client.prototype, "request").mockImplementation(async function (
    this: Client,
    ...args: Parameters<typeof send>
  ) {
    if (args[0].method !== "engineer.preview") return send.apply(this, args);
    await new Promise<void>((done) => {
      release = done;
    });
    return { method: "engineer.preview", result: "played" };
  });
  await turnOn();
  await ready(text.notRunning);
  await advance(9500);
  await arrives(host.cache, { running: true });
  await advance(1500);
  expect(warnings()).toEqual([]);
  await act(async () => release?.());
  await ready(text.testingVoice);
  expect(warnings()).toEqual([]);
});

it("keeps the greeting when the access has not arrived yet", async () => {
  mount("apagadovoz");
  await ready(text.offVoice);
  answering("noAccess");
  await turnOn();
  await waitFor(() => expect(big()).toBe(text.testingVoice), {
    timeout: 3000,
  });
  expect(warnings()).toEqual([]);
});

it("shows a late warning without taking the focus from where you are", async () => {
  clocked();
  mount("apagadosordo");
  await ready(text.offVoice);
  await turnOn();
  await ready(text.on);
  const volume = screen.getByRole("slider", { name: text.volume });
  act(() => volume.focus());
  await advance(11_000);
  expect(warnings()).toEqual([text.results.noAnswer]);
  expect(document.activeElement).toBe(volume);
});

it("muted with the game open says the key once and can still be tried", async () => {
  const { cache } = mount("callado");
  await ready(text.muted);
  await arrives(cache, { keyState: "registered" });
  await screen.findByText(text.mutedHelp("F8"));
  // Con el juego delante, el núcleo contesta que está callado.
  answering("muted");
  fireEvent.click(button(text.test));
  await wait(100);
  expect(big()).toBe(text.muted);
  expect(warnings()).toEqual([]);
});

it("forgets the greeting on leaving the screen", async () => {
  const host = mount("parado");
  await ready(text.notRunning);
  turnOff();
  await ready(text.offVoice);
  await turnOn();
  await ready(text.notRunning);
  host.leave();
  host.back();
  await arrives(host.cache, { running: true });
  await wait(100);
  expect(host.previews()).toEqual([]);
});

it.each([
  ["«Probar la voz»", () => text.test],
  ["«Oír»", () => text.hearName("Banderas")],
])("is replaced by %s pressed while it waits", async (_, name) => {
  const host = mount("apagadovoz");
  await ready(text.offVoice);
  const asked = answering("disabled");
  await turnOn();
  await waitFor(() => expect(asked).toHaveLength(1));
  fireEvent.click(button(name()));
  await wait(2000);
  // La del saludo y la mía: ningún reintento detrás.
  expect(host.previews()).toHaveLength(2);
});

it("tries again when the answer is that the request got old", async () => {
  mount("apagadovoz");
  await ready(text.offVoice);
  answering("old");
  await turnOn();
  await waitFor(() => expect(big()).toBe(text.testingVoice), {
    timeout: 3000,
  });
  expect(warnings()).toEqual([]);
});

it("asks for nothing until the turning on is saved", async () => {
  const host = mount("apagadovoz");
  await ready(text.offVoice);
  // Uno de antes que aún da señales.
  await arrives(host.cache, { running: true });
  const next = heldSaves();
  await turnOn();
  await ready(text.on);
  await wait(100);
  expect(host.previews()).toEqual([]);
  await next();
  await waitFor(() => expect(host.previews()).toHaveLength(1));
});

it("does not call «enciéndelo» something that is on", async () => {
  mount("encendido");
  await ready(text.on);
  answering("disabled");
  fireEvent.click(button(text.test));
  await waitFor(() => expect(warnings()).toEqual([text.results.noAnswer]));
});

it("says it is muted once, and forgets it when it speaks again", async () => {
  const { cache } = mount("encendido");
  await ready(text.on);
  answering("muted");
  fireEvent.click(button(text.test));
  await waitFor(() => expect(warnings()).toEqual([text.results.muted]));
  await arrives(cache, { muted: true });
  await ready(text.muted);
  expect(warnings()).toEqual([]);
  await arrives(cache, { muted: false });
  await ready(text.on);
  expect(warnings()).toEqual([]);
});

it("forgets the result when the engineer stops and comes back", async () => {
  const { cache } = mount("encendido");
  await ready(text.on);
  answering("busy");
  fireEvent.click(button(text.test));
  await waitFor(() => expect(warnings()).toEqual([text.results.busy]));
  await arrives(cache, { running: false });
  await ready(text.notRunning);
  await arrives(cache, { running: true });
  await ready(text.on);
  expect(warnings()).toEqual([]);
});

it("ignores a held Enter on the buttons that turn it on and off", async () => {
  mount("encendido");
  await ready(text.on);
  const held = (name: string) =>
    fireEvent.keyDown(button(name), { key: "Enter", repeat: true });
  // `false`: se le ha quitado la pulsación al botón.
  expect(held(text.turnOff)).toBe(false);
  turnOff();
  await ready(text.offVoice);
  expect(held(text.turnOn)).toBe(false);
});

it("keeps the focus on screen when turning it on cannot be saved", async () => {
  mount("apagadovoz");
  await ready(text.offVoice);
  const next = heldSaves(true);
  button(text.turnOn).focus();
  await turnOn();
  await ready(text.starting);
  await next();
  await screen.findByText(text.notSaved);
  await waitFor(() =>
    expect(document.activeElement?.className).toContain("h-eng-big"),
  );
});

it("greets once, however much the view changes afterwards", async () => {
  const host = mount("apagadovoz");
  await ready(text.offVoice);
  await turnOn();
  await ready(text.testingVoice);
  fireEvent.click(screen.getByRole("switch", { name: "Banderas" }));
  await arrives(host.cache, { running: false });
  await arrives(host.cache, { running: true });
  await wait(100);
  expect(host.previews()).toHaveLength(1);
});

it.each(["apagado", "apagadocero"])(
  "turned on without a voice or without volume (%s), asks for no test",
  async (scene) => {
    const host = mount(scene);
    await waitFor(() => expect(button(text.turnOn)).toBeTruthy());
    await turnOn();
    await waitFor(() => expect(button(text.turnOff)).toBeTruthy());
    await wait(100);
    expect(host.previews()).toEqual([]);
  },
);

it("turning off while it starts cancels the test", async () => {
  const host = mount("parado");
  await ready(text.notRunning);
  turnOff();
  await ready(text.offVoice);
  await turnOn();
  await ready(text.notRunning);
  turnOff();
  await ready(text.offVoice);
  // Con todo guardado, o lo que llega de fuera se pisaría.
  await waitFor(() =>
    expect(button(text.turnOn).getAttribute("aria-busy")).not.toBe("true"),
  );
  // Encendido desde otro sitio: aquí ya no se pide nada.
  const view = host.cache.getQueryData(["engineer"]) as {
    settings: object;
  };
  await arrives(host.cache, {
    settings: { ...view.settings, enabled: true },
    running: true,
  });
  await ready(text.on);
  await wait(100);
  expect(host.previews()).toEqual([]);
});

it("keeps the greeting while moving between its tabs", async () => {
  const host = mount("parado");
  await ready(text.notRunning);
  turnOff();
  await ready(text.offVoice);
  await turnOn();
  await ready(text.notRunning);
  fireEvent.click(screen.getByRole("tab", { name: text.saidTab }));
  await screen.findByRole("heading", { name: "Carrera, Spa-Francorchamps" });
  fireEvent.click(screen.getByRole("tab", { name: text.voiceTab }));
  fireEvent.click(screen.getByRole("tab", { name: text.saidTab }));
  await arrives(host.cache, { running: true });
  await waitFor(() => expect(host.previews()).toHaveLength(1));
});

it("moves the focus to the state, never to a button that undoes it", async () => {
  mount("apagadovoz");
  await ready(text.offVoice);
  const onState = () =>
    waitFor(() =>
      expect(document.activeElement).toBe(document.querySelector(".h-eng-big")),
    );
  button(text.turnOn).focus();
  await turnOn();
  await ready(text.testingVoice);
  await onState();
  button(text.turnOff).focus();
  turnOff();
  await ready(text.offVoice);
  await onState();
});

it("raises the volume to a level that does not startle", async () => {
  const host = mount("volumencero");
  await ready(text.on);
  fireEvent.click(button(text.raiseVolume));
  await waitFor(() => expect(host.saves()).toMatchObject([{ volume: 70 }]));
});

it("says once that the volume is at zero", async () => {
  mount("volumencero");
  await ready(text.on);
  fireEvent.click(button(text.hearName("Banderas")));
  await wait(100);
  expect(warnings()).toEqual([]);
  expect(screen.getAllByText(text.volumeZero)).toHaveLength(1);
});

it.each([
  [
    "volume",
    () =>
      fireEvent.keyDown(screen.getByRole("slider", { name: text.volume }), {
        key: "ArrowRight",
      }),
  ],
  ["language", () => fireEvent.click(button(text.voices.en))],
  [
    "turning it off and on",
    async () => {
      turnOff();
      await ready(text.offVoice);
      expect(warnings()).toEqual([]);
      await turnOn();
    },
  ],
])("forgets the result of the test on changing the %s", async (_, change) => {
  mount("encendido");
  await ready(text.on);
  let answered = false;
  vi.spyOn(Client.prototype, "request").mockImplementation(async function (
    this: Client,
    ...args: Parameters<typeof send>
  ) {
    if (args[0].method === "engineer.preview" && !answered) {
      answered = true;
      return { method: "engineer.preview", result: "busy" };
    }
    return send.apply(this, args);
  });
  fireEvent.click(button(text.test));
  await waitFor(() => expect(warnings()).toEqual([text.results.busy]));
  await change();
  await waitFor(() => expect(warnings()).toEqual([]));
});

it("shows nothing of a test still unanswered when it was turned off", async () => {
  mount("encendido");
  await ready(text.on);
  const next = heldSaves(true, "engineer.preview");
  fireEvent.click(button(text.test));
  turnOff();
  await ready(text.offVoice);
  await next();
  await wait(100);
  expect(warnings()).toEqual([]);
});

it("keeps the laps line in an old session that has them", async () => {
  mount("vueltasantiguas");
  await ready(text.on);
  fireEvent.click(screen.getByRole("tab", { name: text.saidTab }));
  await screen.findByRole("heading", { name: "Carrera, Spa-Francorchamps" });
  expect(button(/^Vueltas/).textContent).toContain("1");
});

it("turns off at once and saves it", async () => {
  const host = mount("encendido");
  await ready(text.on);
  fireEvent.click(button(text.turnOff));
  await ready(text.offVoice);
  await waitFor(() => expect(host.saves()).toMatchObject([{ enabled: false }]));
  expect(maybe(text.test)).toBeNull();
});

it("is off with one message and one button until someone turns it on", async () => {
  const host = mount("apagado");
  // Sin voces en el PC no promete hablar.
  await ready(text.offWritten);
  const panel = document.querySelector(".h-eng");
  expect(panel?.querySelectorAll("button")).toHaveLength(1);
  expect(panel?.querySelectorAll("p")).toHaveLength(1);
  expect(host.saves()).toEqual([]);
  fireEvent.click(button(text.turnOn));
  // Nunca «No arranca» antes de haberlo intentado.
  await ready(text.starting);
  await waitFor(() => expect(host.saves()).toMatchObject([{ enabled: true }]));
  await ready(text.writtenOnly);
});

it("says it is starting and can be turned off meanwhile", async () => {
  mount("arrancando");
  await ready(text.starting);
  expect(maybe(text.restart)).toBeNull();
  expect(maybe(text.test)).toBeNull();
  expect(button(text.turnOff)).toBeTruthy();
});

it("tries again when it does not start", async () => {
  mount("parado");
  await ready(text.notRunning);
  fireEvent.click(button(text.restart));
  await ready(text.starting);
});

it("without any voice says it only writes and offers nothing that sounds", async () => {
  mount("soloescrito");
  await ready(text.writtenOnly);
  for (const name of [
    text.test,
    text.useSpanish,
    text.hearName(text.families.spotter[0]),
    new RegExp(`^${text.muteKeyName}`),
  ])
    expect(maybe(name)).toBeNull();
  expect(screen.queryByRole("slider")).toBeNull();
  expect(button(text.turnOff)).toBeTruthy();
});

it("says so when the account loses its right", async () => {
  mount("sinderecho");
  await ready(text.noAccess);
  expect(button(text.account)).toBeTruthy();
  expect(maybe(text.turnOn)).toBeNull();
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
  await ready(text.writtenOnly);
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
  await screen.findByText(text.howVaried);
  fireEvent.click(screen.getByRole("tab", { name: text.saidTab }));
  await screen.findByText(text.emptyTitle);
});

it("announces the same fuel warnings with ACC installed", async () => {
  vi.spyOn(accState, "useAcc").mockReturnValue({
    view: { state: "off", gameOpen: false },
  } as ReturnType<typeof accState.useAcc>);
  mount("encendido");
  await ready(text.on);
  expect(screen.getByText("Medio depósito, 2 litros y 1 litro")).toBeTruthy();
});

it("saves the radio effect from its own row, under the volume", async () => {
  const host = mount("encendido");
  await ready(text.on);
  const sliders = screen.getAllByRole("slider");
  expect(sliders.map((slider) => slider.getAttribute("aria-label"))).toEqual([
    text.volume,
    text.radioEffect,
  ]);
  expect(text.radioEffect).toBe("Efecto de radio");
  const effect = screen.getByRole("slider", { name: text.radioEffect });
  expect(effect.getAttribute("aria-valuenow")).toBe("10");
  fireEvent.keyDown(effect, { key: "ArrowRight" });
  await waitFor(() =>
    expect(host.saves()).toMatchObject([{ radioEffect: 11, volume: 70 }]),
  );
  await waitFor(() => expect(effect.getAttribute("aria-valuenow")).toBe("11"));
});

const send = Client.prototype.request;

// Retiene cada guardado hasta que la prueba lo suelta.
function heldSaves(failing = false, method = "engineer.save") {
  const release: (() => void)[] = [];
  vi.spyOn(Client.prototype, "request").mockImplementation(async function (
    this: Client,
    ...args: Parameters<typeof send>
  ) {
    if (args[0].method === method) {
      await new Promise<void>((done) => release.push(done));
      if (failing) throw new Error("disk full");
    }
    return send.apply(this, args);
  });
  return async () => {
    await waitFor(() => expect(release.length).toBeGreaterThan(0));
    release.shift()?.();
  };
}

it("keeps the change made while another one is being saved", async () => {
  const { saves } = mount("encendido");
  const next = heldSaves();
  await ready(text.on);
  const [first, second] = screen.getAllByRole("switch");
  const was = [first, second].map((s) => s?.getAttribute("aria-checked"));
  fireEvent.click(first as HTMLElement);
  // El segundo, con el primero ya de camino.
  await waitFor(() => expect(saves()).toHaveLength(1));
  fireEvent.click(second as HTMLElement);
  await next();
  await next();
  await waitFor(() => expect(saves()).toHaveLength(2));
  await waitFor(() =>
    expect(screen.queryByRole("switch", { busy: true })).toBeNull(),
  );
  for (const [i, control] of [first, second].entries())
    expect(control?.getAttribute("aria-checked")).not.toBe(was[i]);
  expect(screen.queryByText(text.notSaved)).toBeNull();
});

it("says so and goes back to what is really saved when saving fails", async () => {
  const { saves } = mount("encendido");
  const next = heldSaves(true);
  await ready(text.on);
  const [first, second] = screen.getAllByRole("switch");
  const was = [first, second].map((s) => s?.getAttribute("aria-checked"));
  fireEvent.click(first as HTMLElement);
  // El segundo, con el primero ya de camino.
  await waitFor(() => expect(saves()).toHaveLength(1));
  fireEvent.click(second as HTMLElement);
  await next();
  await next();
  await screen.findByText(text.notSaved);
  await waitFor(() => {
    for (const [i, control] of [first, second].entries())
      expect(control?.getAttribute("aria-checked")).toBe(was[i]);
  });
});

it("keeps the volume and the radio effect changed while the other is being saved", async () => {
  const { saves } = mount("encendido");
  const next = heldSaves();
  await ready(text.on);
  const slider = (name: string) => screen.getByRole("slider", { name });
  fireEvent.keyDown(slider(text.volume), { key: "ArrowRight" });
  await waitFor(() => expect(saves()).toHaveLength(1));
  fireEvent.keyDown(slider(text.radioEffect), { key: "ArrowRight" });
  await waitFor(() =>
    expect(slider(text.radioEffect).getAttribute("aria-valuenow")).toBe("11"),
  );
  await next();
  await next();
  await waitFor(() =>
    expect(saves().at(-1)).toMatchObject({ volume: 71, radioEffect: 11 }),
  );
  expect(slider(text.volume).getAttribute("aria-valuenow")).toBe("71");
  expect(slider(text.radioEffect).getAttribute("aria-valuenow")).toBe("11");
});

it.each(["saved", "failed"])(
  "after an account change, a half-done save (%s) writes nothing for the next person",
  async (outcome) => {
    const { cache, leave, saves } = mount("encendido");
    const next = heldSaves(outcome === "failed");
    await ready(text.on);
    const [first, second] = screen.getAllByRole("switch");
    fireEvent.click(first as HTMLElement);
    await waitFor(() => expect(saves()).toHaveLength(1));
    fireEvent.click(second as HTMLElement);
    // Fuera de la pantalla: nada vuelve a pedir la vista por su cuenta.
    leave();
    act(() => drafts.clear());
    await next();
    await act(() => new Promise((done) => setTimeout(done, 100)));
    // Lo que quedaba por mandar no sale, y la vista anterior no vuelve.
    expect(saves()).toHaveLength(1);
    expect(cache.getQueryData(["engineer"])).toBeUndefined();
  },
);

it("after an account change, a half-done restart does not put the old view back", async () => {
  const { cache, leave } = mount("parado");
  const next = heldSaves(false, "engineer.restart");
  await ready(text.notRunning);
  fireEvent.click(button(text.restart));
  leave();
  act(() => drafts.clear());
  await next();
  await act(() => new Promise((done) => setTimeout(done, 100)));
  expect(cache.getQueryData(["engineer"])).toBeUndefined();
});

it.each(["saved", "failed"])(
  "back on the screen before the save answers, it stops spinning when it is %s",
  async (outcome) => {
    const { cache, leave, back } = mount("apagado");
    const next = heldSaves(outcome === "failed");
    await ready(text.offWritten);
    fireEvent.click(button(text.turnOn));
    leave();
    back();
    await next();
    if (outcome === "failed") await screen.findByText(text.notSaved);
    else {
      await ready(text.writtenOnly);
      // Encendido no hay botón que gire: se apaga desde fuera y vuelve a salir.
      act(() =>
        cache.setQueryData<EngineerView>(["engineer"], (view) =>
          view
            ? { ...view, settings: { ...view.settings, enabled: false } }
            : view,
        ),
      );
    }
    await waitFor(() =>
      expect(button(text.turnOn).getAttribute("aria-busy")).not.toBe("true"),
    );
  },
);
