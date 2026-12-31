// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, renderHook } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import coreFixture from "../fixtures/core-offline.json";
import type { CoreStatus, HostToUi } from "../src/contract/generated/contract";
import { calendarReference } from "../src/mock/calendar-reference";
import { coreKey } from "../src/renderer/app/Host";
import { HostFailure } from "../src/renderer/bridge/client";
import { useCalendar } from "../src/renderer/screens/calendar/CalendarState";

const host = vi.hoisted(() => ({
  client: {
    request: vi.fn(),
    listen: vi.fn((_listener: (message: HostToUi) => void) => () => {}),
  },
}));
vi.mock("../src/renderer/app/Host", async (original) => ({
  ...(await original<typeof import("../src/renderer/app/Host")>()),
  useHost: () => host,
}));
const caches: QueryClient[] = [];
afterEach(() => {
  cleanup();
  vi.useRealTimers();
  for (const cache of caches) cache.clear();
  caches.length = 0;
  host.client = {
    request: vi.fn(),
    listen: vi.fn((_listener: (message: HostToUi) => void) => () => {}),
  };
});
function mount(allowed = true, connected = false) {
  const core = structuredClone(coreFixture) as CoreStatus;
  if (connected) core.services = "connected";
  core.access = {
    ...core.access,
    verified: allowed,
    blocked: false,
    calendar: allowed,
  };
  const cache = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  caches.push(cache);
  cache.setQueryData(coreKey, core);
  const hook = renderHook(useCalendar, {
    wrapper: ({ children }) => (
      <QueryClientProvider client={cache}>{children}</QueryClientProvider>
    ),
  });
  return { ...hook, cache, core };
}
it("pauses the hidden visual clock but still receives authoritative calendar updates", async () => {
  vi.useFakeTimers();
  vi.setSystemTime(1000);
  const hidden = vi.spyOn(document, "hidden", "get").mockReturnValue(false);
  try {
    const value = calendarReference();
    host.client.request.mockResolvedValue({ method: "calendar.load", value });
    let receive!: (message: HostToUi) => void;
    host.client.listen.mockImplementation((listener) => {
      receive = listener;
      return () => {};
    });
    const hook = mount();
    await act(async () => {});
    const before = hook.result.current.now;
    hidden.mockReturnValue(true);
    act(() => document.dispatchEvent(new Event("visibilitychange")));
    act(() => vi.advanceTimersByTime(20_000));
    expect(hook.result.current.now).toBe(before);
    const updated = { ...value, checked: 1234 };
    act(() =>
      receive({
        kind: "event",
        event: { topic: "calendarRefreshed", value: updated, error: null },
      }),
    );
    expect(hook.result.current.view).toEqual(updated);
    hidden.mockReturnValue(false);
    act(() => document.dispatchEvent(new Event("visibilitychange")));
    expect(hook.result.current.now).toBe(Date.now());
    expect(host.client.request).toHaveBeenCalledTimes(1);
  } finally {
    hidden.mockRestore();
  }
});
it("does not request local or remote data without calendar access", async () => {
  const hook = mount(false);
  await act(async () => {
    await hook.result.current.refresh();
  });
  expect(host.client.request).not.toHaveBeenCalled();
  expect(hook.result.current.allowed).toBe(false);
});
it("preserves cached data on transport failure and locks simultaneous refreshes", async () => {
  const value = calendarReference();
  host.client.request.mockResolvedValueOnce({ method: "calendar.load", value });
  const hook = mount();
  await act(async () => {});
  expect(hook.result.current.view).toEqual(value);
  let fail: (error: unknown) => void = () => {};
  host.client.request.mockImplementationOnce(
    () =>
      new Promise((_, reject) => {
        fail = reject;
      }),
  );
  let pending: Promise<void> = Promise.resolve();
  act(() => {
    pending = hook.result.current.refresh();
    void hook.result.current.refresh();
  });
  expect(host.client.request).toHaveBeenCalledTimes(2);
  await act(async () => {
    fail(new HostFailure({ kind: "coreUnavailable" }));
    await pending;
  });
  expect(hook.result.current.view).toEqual(value);
  expect(hook.result.current.failure).toBe("coreUnavailable");
  expect(hook.result.current.busy).toBe(false);
  expect(hook.result.current.check).toBe("failed");
});
it("says it is working on a manual refresh and when it has ended", async () => {
  const value = calendarReference();
  host.client.request.mockResolvedValueOnce({ method: "calendar.load", value });
  const hook = mount();
  await act(async () => {});
  expect(hook.result.current.check).toBeUndefined();
  let finish: (reply: unknown) => void = () => {};
  host.client.request.mockImplementationOnce(
    () =>
      new Promise((resolve) => {
        finish = resolve;
      }),
  );
  vi.useFakeTimers();
  let pending: Promise<void> = Promise.resolve();
  act(() => {
    pending = hook.result.current.refresh();
  });
  expect(hook.result.current.check).toBe("working");
  await act(async () => {
    finish({ method: "calendar.refresh", value });
    await pending;
  });
  expect(hook.result.current.check).toBe("done");
  act(() => vi.advanceTimersByTime(4000));
  expect(hook.result.current.check).toBeUndefined();
});
it("drops late data when calendar access is revoked", async () => {
  const value = calendarReference();
  let finish: (reply: unknown) => void = () => {};
  host.client.request.mockImplementation(
    () =>
      new Promise((resolve) => {
        finish = resolve;
      }),
  );
  const hook = mount();
  expect(hook.result.current.busy).toBe(true);
  await act(async () => {
    hook.cache.setQueryData(coreKey, {
      ...hook.core,
      access: { ...hook.core.access, calendar: false },
    });
  });
  await act(async () => {
    finish({ method: "calendar.load", value });
  });
  expect(hook.result.current.allowed).toBe(false);
  expect(hook.result.current.view).toBeUndefined();
  expect(hook.result.current.busy).toBe(false);
});
it("ignores a reply from the previous client after reconnecting", async () => {
  let finish: (reply: unknown) => void = () => {};
  host.client.request.mockImplementation(
    () =>
      new Promise((resolve) => {
        finish = resolve;
      }),
  );
  const hook = mount(),
    next = { ...calendarReference(), following: [] };
  host.client = {
    listen: vi.fn((_listener: (message: HostToUi) => void) => () => {}),
    request: vi
      .fn()
      .mockResolvedValue({ method: "calendar.load", value: next }),
  };
  await act(async () => {
    hook.rerender();
  });
  expect(hook.result.current.view).toEqual(next);
  await act(async () => {
    finish({ method: "calendar.load", value: calendarReference() });
  });
  expect(hook.result.current.view).toEqual(next);
  expect(hook.result.current.busy).toBe(false);
});

it.each(["2026-11-09T09:00:00Z", "2026-11-08T09:00:00Z"])(
  "leaves periodic refresh to the host on %s",
  async (date) => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date(date));
    const value = calendarReference();
    host.client.request.mockImplementation(
      async (request: { method: string }) => ({
        method: request.method,
        value,
      }),
    );
    const hook = mount(true, true);
    await act(async () => {});
    expect(host.client.request).toHaveBeenCalledExactlyOnceWith({
      method: "calendar.load",
    });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(15 * 60_000);
    });
    expect(host.client.request).toHaveBeenCalledTimes(1);
    expect(hook.result.current.busy).toBe(false);
  },
);
it("consumes closed background updates and ignores a load that resolves after them", async () => {
  let receive!: (message: HostToUi) => void;
  host.client.listen.mockImplementation((listener) => {
    receive = listener;
    return () => {};
  });
  let finish!: (reply: unknown) => void;
  host.client.request.mockImplementation(
    () =>
      new Promise((r) => {
        finish = r;
      }),
  );
  const hook = mount();
  const next = calendarReference();
  next.checked = 1234;
  await act(async () => {
    finish({ method: "calendar.load", value: calendarReference() });
    receive({
      kind: "event",
      event: { topic: "calendarRefreshed", value: next, error: null },
    });
  });
  expect(hook.result.current.view).toEqual(next);
  expect(hook.result.current.loaded).toBe(true);
  expect(hook.result.current.busy).toBe(false);
  await act(async () => {
    receive({
      kind: "event",
      event: {
        topic: "calendarRefreshed",
        value: next,
        error: "coreUnavailable",
      },
    });
  });
  expect(hook.result.current.failure).toBe("coreUnavailable");
  await act(async () => {
    hook.cache.setQueryData(coreKey, {
      ...hook.core,
      access: { ...hook.core.access, calendar: false },
    });
  });
  await act(async () => {
    receive({
      kind: "event",
      event: { topic: "calendarRefreshed", value: next, error: null },
    });
  });
  expect(hook.result.current.view).toBeUndefined();
});
