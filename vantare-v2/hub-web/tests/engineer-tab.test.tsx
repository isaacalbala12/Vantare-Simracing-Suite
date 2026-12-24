// @vitest-environment jsdom
// Lo que lleva a Ingeniero abre la pestaña de Estrategia; desde ella, las otras
// pestañas vuelven a Estrategia. Sin la beta solo está la suya.
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { coreKey, offline } from "../src/renderer/app/Host";
import {
  SectionChromeProvider,
  SectionTabsSlot,
} from "../src/renderer/app/SectionChrome";
import { UiProvider, useUi } from "../src/renderer/app/UiState";
import Engineer from "../src/renderer/screens/engineer/entry";

const state = vi.hoisted(() => ({ beta: false }));
vi.mock("../src/renderer/app/SettingsState", () => ({
  useSettings: () => ({ view: { general: { analisisBeta: state.beta } } }),
}));
afterEach(cleanup);
function Where() {
  return <p>{useUi((state) => state.section)}</p>;
}

function open(beta: boolean) {
  state.beta = beta;
  const cache = new QueryClient();
  cache.setQueryData(coreKey, {
    ...offline,
    access: { ...offline.access, verified: true, tester: true, strategy: true },
  });
  render(
    <QueryClientProvider client={cache}>
      <UiProvider>
        <SectionChromeProvider>
          <SectionTabsSlot />
          <Engineer />
          <Where />
        </SectionChromeProvider>
      </UiProvider>
    </QueryClientProvider>,
  );
  return screen.getAllByRole("tab").map((tab) => tab.textContent);
}

it("shows only its own tab without the beta", () => {
  expect(open(false)).toEqual(["En directo e Ingeniero"]);
  expect(screen.getByText("En pista te dirá cuándo parar.")).toBeTruthy();
});

it("goes back to Strategy from the other tabs", () => {
  expect(open(true)).toEqual(["Plan", "Datos", "En directo e Ingeniero"]);
  fireEvent.click(screen.getByRole("tab", { name: "Datos" }));
  expect(screen.getByText("strategy")).toBeTruthy();
});
