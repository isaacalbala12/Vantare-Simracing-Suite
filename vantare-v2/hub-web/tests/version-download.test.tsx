// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
} from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import type { VersionInfo } from "../src/contract/version-bridge";
import { help as text } from "../src/renderer/i18n/ajustes.es";
import { Version } from "../src/renderer/ui/ajustes/Version";

vi.mock("../src/renderer/app/Host", () => ({
  useHost: () => ({ client: undefined }),
}));
vi.mock("../src/renderer/app/UpdatesState", () => ({
  useUpdates: () => ({
    data: {
      installation: "installed",
      version: "1.0.0",
      channel: "testers",
      beta: null,
    },
  }),
}));
afterEach(() => {
  cleanup();
  vi.useRealTimers();
  Reflect.deleteProperty(window, "vantare");
});

const info: VersionInfo = {
  state: "available",
  version: "1.1.0",
  total: 100_000_000,
};
function mount(answer: (op: string) => Promise<VersionInfo>) {
  Object.assign(window, {
    vantare: { version: ({ op }: { op: string }) => answer(op) },
  });
  render(
    <QueryClientProvider client={new QueryClient()}>
      <Version />
    </QueryClientProvider>,
  );
}
const wait = (ms: number) => act(() => vi.advanceTimersByTimeAsync(ms));

it("answers the press at once and gives the time left only once it can be measured", async () => {
  vi.useFakeTimers();
  let now: VersionInfo = info;
  let asked = 0;
  mount(async (op) => {
    if (op === "download") asked++;
    return now;
  });
  await wait(100);
  fireEvent.click(screen.getByRole("button", { name: text.download }));
  await wait(100);
  const button = screen.getByRole("button", { name: text.starting });
  fireEvent.click(button);
  expect(asked).toBe(1);

  now = { ...info, state: "downloading", done: 10_000_000 };
  await wait(1100);
  expect(screen.getByText(text.unknownLeft)).toBeTruthy();
  expect(screen.getByText(text.progress(10, 100))).toBeTruthy();
  for (let done = 20; done <= 60; done += 10) {
    now = { ...now, done: done * 1_000_000 };
    await wait(1000);
  }
  expect(screen.queryByText(text.unknownLeft)).toBeNull();
  expect(screen.getByText(text.left(4))).toBeTruthy();
});

it("says it does not know the size instead of inventing it", async () => {
  vi.useFakeTimers();
  mount(async () => ({ state: "downloading", version: "1.1.0" }));
  await wait(100);
  expect(screen.getByText(text.unknownSize)).toBeTruthy();
  expect(screen.getByText(text.unknownLeft)).toBeTruthy();
  expect(screen.getByRole("progressbar").getAttribute("value")).toBeNull();
});
