// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useEffect } from "react";
import { afterEach, expect, it, vi } from "vitest";
import * as host from "../src/renderer/app/Host";
import { UiProvider } from "../src/renderer/app/UiState";
import { NotificationsPopover } from "../src/renderer/screens/notifications/NotificationsPopover";
import { useNotifications } from "../src/renderer/screens/notifications/NotificationsState";
import { NotificationsProvider } from "./notifications-provider";

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});
function cache(verified = true, tester = true) {
  const query = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  query.setQueryData(host.coreKey, {
    ...host.offline,
    access: { ...host.offline.access, verified, blocked: false, tester },
  });
  return query;
}
function Seed() {
  const center = useNotifications();
  useEffect(() => {
    for (const source of ["beta", "launcher", "system"] as const)
      center.add({
        source,
        severity: "info",
        dedupeKey: source,
        title: source,
        text: source,
      });
  }, [center.add]);
  return (
    <button type="button" onClick={() => center.read()}>
      Leer todos
    </button>
  );
}
it("updates the bell dot with read state and tester visibility", async () => {
  vi.spyOn(host, "useHost").mockReturnValue({});
  const query = cache();
  const { container } = render(
    <QueryClientProvider client={query}>
      <UiProvider>
        <NotificationsProvider>
          <Seed />
          <NotificationsPopover />
        </NotificationsProvider>
      </UiProvider>
    </QueryClientProvider>,
  );
  await waitFor(() =>
    expect(
      screen.getByRole("button", { name: "Avisos del Hub 3" }),
    ).toBeTruthy(),
  );
  // a la vista, solo un punto; el número, para el lector de pantalla
  expect(container.querySelector(".v-notification-bell-dot")?.textContent).toBe(
    "",
  );
  act(() =>
    query.setQueryData(host.coreKey, {
      ...host.offline,
      access: {
        ...host.offline.access,
        verified: true,
        blocked: false,
        tester: false,
      },
    }),
  );
  await waitFor(() =>
    expect(
      screen.getByRole("button", { name: "Avisos del Hub 2" }),
    ).toBeTruthy(),
  );
  await userEvent.click(screen.getByRole("button", { name: "Leer todos" }));
  expect(container.querySelector(".v-notification-bell-dot")).toBeNull();
});
