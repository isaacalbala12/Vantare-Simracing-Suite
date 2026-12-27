// @vitest-environment jsdom
// Revisión 8 de #3049: pruebas que HOY FALLAN. Lo escrito en el asistente de
// Estrategia (hasta 28 campos) no se guarda en ningún sitio hasta «Crear».
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
} from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import type { Request } from "../src/contract/generated/contract";
import { createMockHost } from "../src/mock/host";
import { coreKey, offline } from "../src/renderer/app/Host";
import { SectionChromeProvider } from "../src/renderer/app/SectionChrome";
import { UiProvider } from "../src/renderer/app/UiState";
import { HostFailure } from "../src/renderer/bridge/client";
import Screen from "../src/renderer/screens/strategy/entry";
import "../src/renderer/screens/strategy/StrategyReal";

const state = vi.hoisted(() => ({ client: undefined as object | undefined }));
vi.mock("../src/renderer/app/Host", async (original) => ({
  ...(await original<typeof import("../src/renderer/app/Host")>()),
  useHost: () => ({ client: state.client, hello: {} }),
}));
// El circuito conocido sale de la carrera: aquí no hay ninguna.
vi.mock("../src/renderer/app/Race", () => ({ useRace: () => ({}) }));
vi.mock("../src/renderer/app/SettingsState", () => ({
  useSettings: () => ({ view: { general: { analisisBeta: true } } }),
}));
vi.mock("../src/renderer/qa/strategy-entry", () => ({
  StrategyEntry: ({ fallback }: { fallback: React.ReactNode }) => fallback,
}));
vi.mock("../src/renderer/screens/upcoming/Upcoming", () => ({
  Upcoming: () => <p>próximamente</p>,
}));
afterEach(cleanup);

const connected = {
  ...offline,
  rights: "connected" as const,
  services: "connected" as const,
  accountGeneration: "a".repeat(64),
  access: {
    ...offline.access,
    verified: true,
    tester: true,
    strategy: true,
  },
};
const tree = (cache: QueryClient, section: "strategy" | "home") => (
  <QueryClientProvider client={cache}>
    <UiProvider>
      <SectionChromeProvider>
        {section === "strategy" ? <Screen /> : <p>Inicio</p>}
      </SectionChromeProvider>
    </UiProvider>
  </QueryClientProvider>
);
async function writeInTheWizard() {
  const host = createMockHost("strategy-empty");
  state.client = {
    listen: () => () => {},
    subscribe: () => () => {},
    request: async (request: Request) => {
      const reply = host({ kind: "request", id: 1, request });
      if (reply?.kind === "response") return reply.result;
      throw new HostFailure(
        reply?.kind === "failure" ? reply.error : { kind: "io" },
      );
    },
  };
  const cache = new QueryClient();
  cache.setQueryData(coreKey, connected);
  const view = render(tree(cache, "strategy"));
  await screen.findByRole("button", { name: "Nueva estrategia" });
  fireEvent.click(screen.getByRole("button", { name: "Nueva estrategia" }));
  fireEvent.click(screen.getByRole("button", { name: "Continuar" }));
  fireEvent.change(screen.getByRole("combobox", { name: "Circuito" }), {
    target: { value: "Fuji Speedway" },
  });
  return { cache, view };
}
async function expectKept() {
  // let the screen come back (and read the host) if it was taken away
  await act(async () => {
    await new Promise((done) => setTimeout(done, 200));
  });
  const field = screen.queryByRole("combobox", { name: "Circuito" });
  expect((field as HTMLInputElement | null)?.value).toBe("Fuji Speedway");
}

it("sin tocar nada, lo escrito sigue ahí (control)", async () => {
  await writeInTheWizard();
  await expectKept();
});

it("un relanzamiento del núcleo no borra lo escrito en el asistente", async () => {
  const { cache } = await writeInTheWizard();
  act(() => cache.setQueryData(coreKey, offline));
  await screen.findByText("próximamente");
  act(() =>
    cache.setQueryData(coreKey, {
      ...connected,
      accountGeneration: "b".repeat(64),
    }),
  );
  await expectKept();
});

it("mirar otra sección no borra lo escrito en el asistente", async () => {
  const { cache, view } = await writeInTheWizard();
  view.rerender(tree(cache, "home"));
  view.rerender(tree(cache, "strategy"));
  await expectKept();
});
