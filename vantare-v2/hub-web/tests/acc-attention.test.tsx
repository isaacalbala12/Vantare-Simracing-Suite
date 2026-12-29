// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, renderHook } from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, expect, it, vi } from "vitest";
import { UiProvider } from "../src/renderer/app/UiState";
import { useAttention } from "../src/renderer/screens/home/attention";

const fake = vi.hoisted(() => ({ gameOpen: false, apps: [] as string[] }));
vi.mock("../src/renderer/app/AccState", () => ({
  useAcc: () => ({ view: { state: "off", gameOpen: fake.gameOpen } }),
}));
vi.mock("../src/renderer/screens/launcher/state", async (original) => ({
  ...(await original<object>()),
  useLauncherSnapshot: () => ({
    view: {
      protected: false,
      scanning: false,
      running: false,
      profiles: [{ id: "p", name: "P", imported: false, apps: fake.apps }],
      apps: fake.apps.map((id) => ({ id, name: id, available: true })),
    },
  }),
}));
vi.mock("../src/renderer/app/Host", async (original) => ({
  ...(await original<object>()),
  useHost: () => ({}),
}));
vi.mock("../src/renderer/app/UpdatesState", () => ({
  useUpdates: () => ({}),
}));
vi.mock("../src/renderer/ui/Layers", () => ({
  useToastManager: () => ({ add: () => {} }),
}));
afterEach(cleanup);

function ids() {
  const cache = new QueryClient();
  const { result, unmount } = renderHook(() => useAttention(), {
    wrapper: ({ children }: { children: ReactNode }) => (
      <QueryClientProvider client={cache}>
        <UiProvider>{children}</UiProvider>
      </QueryClientProvider>
    ),
  });
  const found = result.current.map((item) => item.id);
  unmount();
  return found;
}

it("asks for ACC only of someone who uses it", () => {
  Object.assign(fake, { gameOpen: false, apps: ["lmu"] });
  expect(ids()).not.toContain("acc");
  Object.assign(fake, { gameOpen: false, apps: ["acc"] });
  expect(ids()).toContain("acc");
  Object.assign(fake, { gameOpen: true, apps: ["lmu"] });
  expect(ids()).toContain("acc");
});
