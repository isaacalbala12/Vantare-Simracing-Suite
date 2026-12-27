// @vitest-environment jsdom
// El circuito se rellena solo cuando se sabe: LMU abierto; si no, la próxima
// carrera. No se inventa ni pisa lo elegido o lo guardado.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
} from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import type { HostToUi, Request } from "../src/contract/generated/contract";
import { createMockHost } from "../src/mock/host";
import {
  SectionChromeProvider,
  SectionTabsSlot,
} from "../src/renderer/app/SectionChrome";
import { UiProvider } from "../src/renderer/app/UiState";
import { HostFailure } from "../src/renderer/bridge/client";
import Strategy from "../src/renderer/screens/strategy/StrategyReal";

const race = vi.hoisted(() => ({ track: null as string | null }));
vi.mock("../src/renderer/app/Race", () => ({
  useRace: () =>
    race.track ? { next: { series: { track: race.track } } } : {},
}));
afterEach(() => {
  cleanup();
  race.track = null;
});

type Sim = { connected: boolean; track: string | null };
const closed: Sim = { connected: false, track: null };

function mount(sim: Sim, scene = "empty") {
  const host = createMockHost(`strategy-${scene}`);
  let listener: (message: HostToUi) => void = () => {};
  const home = (value: Sim) => ({ sim: value }) as never;
  const client = {
    request: async (request: Request) => {
      if (request.method === "home.get")
        return { method: "home.get", value: home(sim) } as never;
      const reply = host({ kind: "request", id: 1, request });
      if (reply?.kind === "response") return reply.result as never;
      throw new HostFailure(
        reply?.kind === "failure" ? reply.error : { kind: "io" },
      );
    },
    listen: (next: (message: HostToUi) => void) => {
      listener = next;
      return () => {};
    },
    subscribe: () => () => {},
  };
  const tree = () => (
    <QueryClientProvider client={cache}>
      <UiProvider>
        <SectionChromeProvider>
          <SectionTabsSlot />
          <Strategy client={client as never} />
        </SectionChromeProvider>
      </UiProvider>
    </QueryClientProvider>
  );
  const cache = new QueryClient();
  const view = render(tree());
  return {
    rerender: () => view.rerender(tree()),
    publish: (value: Sim) =>
      act(() =>
        listener({
          kind: "event",
          event: { topic: "home", value: home(value) },
        } as HostToUi),
      ),
  };
}
const click = (name: string) =>
  fireEvent.click(screen.getByRole("button", { name }));
async function wizard() {
  fireEvent.click(
    await screen.findByRole("button", { name: "Nueva estrategia" }),
  );
  click("Continuar");
  // la respuesta de home.get
  await act(async () => {});
}
const track = () =>
  screen.getByRole("combobox", { name: "Circuito" }) as HTMLSelectElement;

it("takes the circuit of the open game before the next race", async () => {
  race.track = "Monza (WEC)";
  mount({ connected: true, track: "Fuji Speedway" });
  await wizard();
  expect(track().value).toBe("Fuji Speedway");
});

it("takes the next race when the game is closed", async () => {
  race.track = "Monza (WEC)";
  mount(closed);
  await wizard();
  expect(track().value).toBe("Autodromo Nazionale Monza");
});

it("asks to choose when neither is known", async () => {
  mount(closed);
  await wizard();
  expect(track().value).toBe("");
});

it("does not invent a circuit for a name of the game that is not in the list", async () => {
  race.track = "Monza (WEC)";
  mount({ connected: true, track: "Circuito de mi pueblo" });
  await wizard();
  expect(track().value).toBe("");
});

it("fills it when the game is opened afterwards", async () => {
  const hub = mount(closed);
  await wizard();
  await hub.publish({ connected: true, track: "Fuji Speedway" });
  expect(track().value).toBe("Fuji Speedway");
});

it("never replaces what the person chose", async () => {
  const hub = mount(closed);
  await wizard();
  fireEvent.change(track(), { target: { value: "Fuji Speedway" } });
  await hub.publish({ connected: true, track: "Sebring (WEC)" });
  expect(track().value).toBe("Fuji Speedway");
});

it("keeps the filled circuit once the person has gone past it", async () => {
  race.track = "Monza (WEC)";
  const hub = mount(closed);
  await wizard();
  fireEvent.change(screen.getByRole("textbox", { name: "Clase o coche" }), {
    target: { value: "Hypercar" },
  });
  click("Continuar");
  race.track = "Sebring (WEC)";
  hub.rerender();
  click("Atrás");
  expect(track().value).toBe("Autodromo Nazionale Monza");
});

it("fills it too when something else was written before knowing it", async () => {
  const hub = mount(closed);
  await wizard();
  fireEvent.change(screen.getByRole("textbox", { name: "Clase o coche" }), {
    target: { value: "Hypercar" },
  });
  await hub.publish({ connected: true, track: "Fuji Speedway" });
  expect(track().value).toBe("Fuji Speedway");
});

it("leaves the circuit of a saved plan as it is", async () => {
  race.track = "Monza (WEC)";
  mount({ connected: true, track: "Fuji Speedway" }, "plannedFuji");
  await screen.findByRole("button", { name: "Guardar" });
  fireEvent.click(screen.getByRole("tab", { name: "Datos" }));
  await act(async () => {});
  expect(track().value).not.toBe("Autodromo Nazionale Monza");
});
