// @vitest-environment jsdom
// El circuito sale de una lista cerrada. Un plan antiguo, escrito a mano, se
// abre y se guarda sin que su circuito cambie.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import type { Request } from "../src/contract/generated/contract";
import type { StrategyView } from "../src/contract/generated/strategy";
import { createMockHost } from "../src/mock/host";
import {
  SectionChromeProvider,
  SectionTabsSlot,
} from "../src/renderer/app/SectionChrome";
import { HostFailure } from "../src/renderer/bridge/client";
import { StrategyScreen } from "../src/renderer/ui/strategy/StrategyScreen";

afterEach(cleanup);

// lo que el host guardó en un plan de antes de la lista
const written = "Fuji de toda la vida";
function mount(known?: { track: string | null }, scene = "ready") {
  const host = createMockHost(`strategy-${scene}`);
  const request = vi.fn(async (asked: Request) => {
    const reply = host({ kind: "request", id: 1, request: asked });
    if (reply?.kind !== "response")
      throw new HostFailure(
        reply?.kind === "failure" ? reply.error : { kind: "io" },
      );
    const { result } = reply;
    if (
      result.method === "strategy.open" ||
      result.method === "strategy.view"
    ) {
      const view = result.value as StrategyView;
      if (view.form) view.form.fields.track = written;
    }
    return result;
  });
  render(
    <QueryClientProvider client={new QueryClient()}>
      <SectionChromeProvider>
        <SectionTabsSlot />
        <StrategyScreen client={{ request }} known={known} />
      </SectionChromeProvider>
    </QueryClientProvider>,
  );
  return request;
}
const track = () =>
  screen.getByRole("combobox", { name: "Circuito" }) as HTMLSelectElement;

it("keeps the circuit written by hand when an old plan is opened and saved", async () => {
  const request = mount({ track: "Autodromo Nazionale Monza" });
  await screen.findByRole("button", { name: "Guardar" });
  fireEvent.click(screen.getByRole("tab", { name: "Datos" }));
  // lo conocido no pisa lo guardado
  expect(track().value).toBe(written);
  expect(track().selectedOptions[0].textContent).toBe(
    `${written} (escrito a mano)`,
  );
  fireEvent.change(screen.getByRole("textbox", { name: "Depósito" }), {
    target: { value: "83" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Confirmar datos" }));
  await screen.findByText("Datos confirmados.");
  const sent = request.mock.calls
    .map(([asked]) => asked)
    .find((asked) => asked.method === "strategy.confirm");
  expect(sent).toMatchObject({ fields: { track: written } });
  await waitFor(() =>
    expect(
      (screen.getByRole("button", { name: "Guardar" }) as HTMLButtonElement)
        .disabled,
    ).toBe(false),
  );
  fireEvent.click(screen.getByRole("button", { name: "Guardar" }));
  await screen.findByText("Guardado.");
});

it("starts a new strategy with the circuit the Hub knows, and only from the list", async () => {
  mount({ track: "Sebring International Raceway" }, "empty");
  fireEvent.click(
    await screen.findByRole("button", { name: "Nueva estrategia" }),
  );
  fireEvent.click(screen.getByRole("button", { name: "Continuar" }));
  expect(track().value).toBe("Sebring International Raceway");
  expect(screen.queryByRole("textbox", { name: "Circuito" })).toBeNull();
});

it("asks to choose the circuit when it is not known", async () => {
  mount(undefined, "empty");
  fireEvent.click(
    await screen.findByRole("button", { name: "Nueva estrategia" }),
  );
  fireEvent.click(screen.getByRole("button", { name: "Continuar" }));
  expect(track().value).toBe("");
});
