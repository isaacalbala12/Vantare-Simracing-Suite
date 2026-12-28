// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { Acc } from "../src/renderer/ui/ajustes/Acc";

const fake = vi.hoisted(() => ({
  state: "off",
  sent: [] as string[],
}));
vi.mock("../src/renderer/app/Host", async (original) => ({
  ...(await original<object>()),
  useHost: () => ({
    client: {
      request: async ({ method }: { method: string }) => {
        fake.sent.push(method);
        return {
          method,
          value: {
            state: fake.state,
            reason: null,
            gameOpen: false,
            port: true,
            password: true,
          },
        };
      },
    },
  }),
}));
afterEach(() => {
  cleanup();
  fake.sent.length = 0;
});

function show(state: string) {
  fake.state = state;
  render(
    <QueryClientProvider client={new QueryClient()}>
      <Acc />
    </QueryClientProvider>,
  );
}

it("writes nothing until the person confirms", async () => {
  show("off");
  fireEvent.click(await screen.findByRole("button", { name: "Activar…" }));
  expect(screen.getByRole("alertdialog").textContent).toContain(
    "broadcasting.json",
  );
  fireEvent.click(screen.getByRole("button", { name: "Cancelar" }));
  expect(fake.sent).not.toContain("acc.enable");
  fireEvent.click(screen.getByRole("button", { name: "Activar…" }));
  fireEvent.click(screen.getByRole("button", { name: "Activar" }));
  await waitFor(() => expect(fake.sent).toContain("acc.enable"));
});

it("shows nothing without ACC", async () => {
  show("absent");
  await waitFor(() => expect(fake.sent).toContain("acc.get"));
  expect(screen.queryByText("Assetto Corsa Competizione")).toBeNull();
});
