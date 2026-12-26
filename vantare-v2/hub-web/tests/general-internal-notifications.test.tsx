// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import settings from "../fixtures/settings-base.json";
import { General } from "../src/renderer/screens/settings/General";
import { ToastProvider } from "../src/renderer/ui/Layers";

const fake = vi.hoisted(() => ({ update: vi.fn() }));
vi.mock("../src/renderer/app/SettingsState", () => ({
  useSettings: () => ({
    view: { ...settings, protected: false },
    pending: false,
    update: fake.update,
  }),
}));
vi.mock("../src/renderer/app/Host", async (original) => ({
  ...(await original<object>()),
  useHost: () => ({}),
}));
afterEach(() => {
  cleanup();
  vi.clearAllMocks();
});
it("enables emitted preferences and explains completion and Windows delivery", () => {
  const cache = new QueryClient();
  render(
    <QueryClientProvider client={cache}>
      <ToastProvider>
        <General />
      </ToastProvider>
    </QueryClientProvider>,
  );
  for (const [label, field] of [
    ["Cuando haya una versión nueva", "updates"],
    ["Cuando el Lanzador acabe o falle", "launcher"],
  ] as const) {
    const control = screen.getByRole("switch", { name: label });
    expect(control.getAttribute("aria-disabled")).not.toBe("true");
    expect(control.hasAttribute("disabled")).toBe(false);
    fireEvent.click(control);
    expect(fake.update).toHaveBeenCalledWith({
      field,
      value: !settings.general[field],
    });
  }
  // El interruptor de Windows manda sobre todos, también los del Calendario.
  expect(
    screen.getByText(
      settings.general.toasts
        ? "También los del Calendario."
        : "Los avisos salen solo dentro de Vantare.",
    ),
  ).toBeTruthy();
  cache.clear();
});
