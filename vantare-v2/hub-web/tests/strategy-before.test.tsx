// @vitest-environment jsdom
// «Antes de salir», con el plan aceptado: el overlay según los diseños de Studio
// y la reserva de Datos. Y lo que llevaba al Ingeniero acaba en Plan.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { useState } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Request, StudioView } from "../src/contract/generated/contract";
import { createMockHost } from "../src/mock/host";
import { useDraft } from "../src/renderer/app/drafts";
import {
  SectionChromeProvider,
  SectionTabsSlot,
} from "../src/renderer/app/SectionChrome";
import { UiProvider, useUi } from "../src/renderer/app/UiState";
import { HostFailure } from "../src/renderer/bridge/client";
import Engineer from "../src/renderer/screens/engineer/entry";
import { useOverlayCheck } from "../src/renderer/screens/strategy/useOverlayCheck";
import { StrategyScreen } from "../src/renderer/ui/strategy/StrategyScreen";

afterEach(cleanup);

type Change = (view: StudioView) => void;
function clientFor(scene: string, studio?: Change) {
  const strategy = createMockHost(`strategy-${scene}`);
  const layouts = createMockHost("studio-base");
  return {
    request: vi.fn(async (request: Request) => {
      const host = request.method === "studio.get" ? layouts : strategy;
      const reply = host({ kind: "request", id: 1, request });
      if (reply?.kind === "failure") throw new HostFailure(reply.error);
      if (reply?.kind !== "response") throw Error("Missing response");
      if (reply.result.method === "studio.get") studio?.(reply.result.value);
      return reply.result;
    }),
  };
}
function Screen({ client }: { client: ReturnType<typeof clientFor> }) {
  const overlay = useOverlayCheck(client);
  return <StrategyScreen client={client} overlay={overlay} />;
}
function Where() {
  return <p data-testid="where">{useUi((state) => state.section)}</p>;
}
function mount(scene: string, studio?: Change) {
  const client = clientFor(scene, studio);
  render(
    <UiProvider>
      <SectionChromeProvider>
        <SectionTabsSlot />
        <Screen client={client} />
        <Where />
      </SectionChromeProvider>
    </UiProvider>,
  );
  return client;
}
const fuel = (view: StudioView) =>
  view.instances.filter((item) => item.kind === "fuel-strategy");
const beforeBox = () => screen.findByRole("region", { name: "Antes de salir" });
const where = () => screen.getByTestId("where").textContent;

describe("Antes de salir", () => {
  it("says the overlay is placed and shows the reserve once", async () => {
    mount("acceptedFuji");
    const box = await beforeBox();
    await waitFor(() => expect(box.textContent).toContain("Colocado"));
    expect(box.textContent).toMatch(
      /Reserva de combustible\d*.*(vuelta|Sin reserva)/,
    );
    expect(screen.queryByRole("button", { name: /Studio/ })).toBeNull();
  });

  it("offers to place it in Studio when no layout has it", async () => {
    mount("acceptedFuji", (view) => {
      view.instances = view.instances.filter(
        (item) => item.kind !== "fuel-strategy",
      );
    });
    fireEvent.click(
      await screen.findByRole("button", { name: "Colocarlo en Studio" }),
    );
    expect(where()).toBe("studio");
  });

  it("offers it too when there is no design yet", async () => {
    mount("acceptedFuji", (view) => {
      view.state = "missing";
      view.instances = [];
    });
    expect(
      await screen.findByRole("button", { name: "Colocarlo en Studio" }),
    ).toBeTruthy();
  });

  it("does not put today's reserve next to an outdated plan", async () => {
    mount("acceptedStale");
    const box = await beforeBox();
    expect(box.textContent).not.toContain("Reserva");
  });

  it("does not call it placed when it is hidden in the race", async () => {
    mount("acceptedFuji", (view) => {
      for (const item of fuel(view)) item.showIn.race = false;
    });
    expect(
      await screen.findByText("Colocado, pero no se ve en carrera"),
    ).toBeTruthy();
    expect(screen.getByRole("button", { name: "Abrir Studio" })).toBeTruthy();
  });

  it("says nothing of the overlay when the layouts cannot be read", async () => {
    const client = mount("acceptedFuji", (view) => {
      view.state = "protected";
    });
    const box = await beforeBox();
    await waitFor(() =>
      expect(client.request).toHaveBeenCalledWith({ method: "studio.get" }),
    );
    expect(box.textContent).not.toContain("overlay");
    expect(box.textContent).not.toContain("Overlay");
  });

  it("is not there for a proposal", async () => {
    mount("plannedFuji");
    await screen.findByRole("button", { name: "Aceptar propuesta" });
    expect(screen.queryByRole("region", { name: "Antes de salir" })).toBeNull();
  });

  it("takes to the reserve in Datos without marking it wrong", async () => {
    mount("acceptedFuji");
    fireEvent.click(
      await screen.findByRole("button", { name: "Cambiar en Datos" }),
    );
    const field = screen.getByRole("textbox", {
      name: "Reserva de combustible",
    });
    await waitFor(() => expect(document.activeElement).toBe(field));
    expect(field.getAttribute("aria-invalid")).toBeNull();
  });
});

// lo escrito en otra visita: la pestaña Datos
function ToData() {
  const [, setTab] = useDraft("strategy.tab", "plan");
  return (
    <button type="button" onClick={() => setTab("data")}>
      datos
    </button>
  );
}
function KeptTab() {
  const [tab] = useDraft("strategy.tab", "plan");
  return <p data-testid="tab">{tab}</p>;
}
function OldLink() {
  const [open, setOpen] = useState(false);
  return open ? (
    <Engineer />
  ) : (
    <button type="button" onClick={() => setOpen(true)}>
      abrir
    </button>
  );
}

it("takes what led to the Engineer to Plan", async () => {
  render(
    <QueryClientProvider client={new QueryClient()}>
      <UiProvider>
        <ToData />
        <OldLink />
        <KeptTab />
        <Where />
      </UiProvider>
    </QueryClientProvider>,
  );
  fireEvent.click(screen.getByText("datos"));
  fireEvent.click(screen.getByText("abrir"));
  await waitFor(() => expect(where()).toBe("strategy"));
  expect(screen.getByTestId("tab").textContent).toBe("plan");
});
