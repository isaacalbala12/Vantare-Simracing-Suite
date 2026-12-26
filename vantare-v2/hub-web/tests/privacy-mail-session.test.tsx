// @vitest-environment jsdom
import { CSPProvider } from "@base-ui/react/csp-provider";
import {
  MutationCache,
  QueryClient,
  QueryClientProvider,
} from "@tanstack/react-query";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type {
  AccountView,
  HostToUi,
  PrivacyView,
} from "../src/contract/generated/contract";
import corpus from "../src/contract/generated/corpus.json";
import {
  AccountSessionContext,
  createAccountSession,
} from "../src/renderer/app/AccountSession";
import { coreKey, offline } from "../src/renderer/app/Host";
import { privacy as text } from "../src/renderer/i18n/ajustes.es";
import { Privacy } from "../src/renderer/screens/settings/Privacy";

const fake = vi.hoisted(() => ({
  client: { request: vi.fn(), addCloseGuard: () => () => {} },
}));
vi.mock("../src/renderer/app/Host", async (original) => ({
  ...(await original<typeof import("../src/renderer/app/Host")>()),
  useHost: () => ({ client: fake.client }),
}));
let session: ReturnType<typeof createAccountSession>;
let cache: QueryClient;
function confirm() {
  session.confirm({
    session: "signedIn",
    gate: "none",
    blocked: false,
  } as AccountView);
}
beforeEach(() => {
  session = createAccountSession();
  confirm();
  cache = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  cache.setQueryData(coreKey, {
    ...offline,
    services: "connected",
    access: { ...offline.access, verified: true },
  });
  const sample = (corpus.host as HostToUi[]).find(
    (m) => m.kind === "response" && m.result.method === "privacy.get",
  );
  if (sample?.kind !== "response" || sample.result.method !== "privacy.get")
    throw Error("missing privacy fixture");
  const privacy: PrivacyView = {
    ...sample.result.value,
    protected: false,
    cleanupPending: false,
  };
  fake.client.request
    .mockReset()
    .mockImplementation(async (r) =>
      r.method === "privacy.get"
        ? { method: r.method, value: privacy }
        : { method: r.method, value: { consent: r.consent ?? false } },
    );
});
afterEach(() => {
  cleanup();
  cache.clear();
});
function mount() {
  return render(
    <QueryClientProvider client={cache}>
      <AccountSessionContext.Provider value={session}>
        <CSPProvider disableStyleElements>
          <Privacy />
        </CSPProvider>
      </AccountSessionContext.Provider>
    </QueryClientProvider>,
  );
}
const mailSwitch = () => screen.getByRole("switch", { name: text.mail });
const blocked = () =>
  mailSwitch().getAttribute("aria-disabled") === "true" ||
  mailSwitch().hasAttribute("disabled") ||
  mailSwitch().hasAttribute("data-disabled");
const checked = () => mailSwitch().getAttribute("aria-checked") === "true";
/** La elección guardada se ha leído y se puede cambiar. */
async function loaded() {
  await screen.findByRole("switch", { name: text.mail });
  await waitFor(() => {
    expect(blocked()).toBe(false);
    expect(checked()).toBe(false);
  });
}
function nextAccount() {
  act(() => {
    session.invalidate();
    confirm();
  });
}
function pending() {
  session.confirm({
    session: "pending",
    gate: "none",
    blocked: false,
  } as AccountView);
}
const writes = () =>
  fake.client.request.mock.calls.filter(([r]) => r.method === "mail.set");

it("rechecks confirmation before dispatching a queued mail mutation in the same generation", async () => {
  mount();
  await loaded();
  const generation = session.getSnapshot().generation;
  act(() => {
    fireEvent.click(mailSwitch());
    pending();
  });
  await act(async () => {});
  expect(session.getSnapshot().generation).toBe(generation);
  expect(writes()).toHaveLength(0);
});

it("rejects a mail response delivered while confirmation is absent in the same generation", async () => {
  mount();
  await loaded();
  let resolve!: (value: unknown) => void;
  fake.client.request.mockImplementationOnce(
    () =>
      new Promise((done) => {
        resolve = done;
      }),
  );
  fireEvent.click(mailSwitch());
  await waitFor(() => expect(resolve).toBeTypeOf("function"));
  act(pending);
  await act(async () =>
    resolve({ method: "mail.set", value: { consent: true } }),
  );
  const mutation = cache
    .getMutationCache()
    .getAll()
    .find(
      (m) =>
        m.state.variables &&
        (m.state.variables as { consent?: boolean }).consent === true,
    );
  expect(mutation?.state.status).toBe("error");
  expect(
    cache.getQueryData([
      "mail",
      session.getSnapshot().generation,
      true,
      "connected",
    ]),
  ).toBeUndefined();
});

it("does not publish consent when confirmation changes between mutation completion and its cache callback", async () => {
  cache = new QueryClient({
    mutationCache: new MutationCache({ onSuccess: () => pending() }),
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  cache.setQueryData(coreKey, {
    ...offline,
    services: "connected",
    access: { ...offline.access, verified: true },
  });
  mount();
  await loaded();
  fireEvent.click(mailSwitch());
  await waitFor(() => expect(writes()).toHaveLength(1));
  await act(async () => {});
  expect(session.getSnapshot().confirmed).toBe(false);
  expect(
    cache.getQueryData([
      "mail",
      session.getSnapshot().generation,
      true,
      "connected",
    ]),
  ).toBeUndefined();
});

it("releases the mail lock after settling so the next explicit choice can be saved", async () => {
  mount();
  await loaded();
  fireEvent.click(mailSwitch());
  await waitFor(() => {
    expect(checked()).toBe(true);
    expect(blocked()).toBe(false);
  });
  await act(async () => {});
  fireEvent.click(mailSwitch());
  await waitFor(() => expect(writes()).toHaveLength(2));
  expect(writes().map(([r]) => r.consent)).toEqual([true, false]);
});
it("does not retain A's saved consent in B while verified remains true", async () => {
  const original = fake.client.request.getMockImplementation();
  fake.client.request.mockImplementationOnce(async (r) => original?.(r));
  fake.client.request.mockImplementationOnce(async () => ({
    method: "mail.get",
    value: { consent: true },
  }));
  mount();
  await waitFor(() => expect(checked()).toBe(true));
  nextAccount();
  await loaded();
  expect(checked()).toBe(false);
  expect(cache.getQueriesData({ queryKey: ["mail", 0] })).toEqual([]);
});
it.each(["mail.get", "mail.set"])(
  "ignores a late %s from A without exposing its choice or retry in B",
  async (method) => {
    let resolve!: (reply: unknown) => void;
    const original = fake.client.request.getMockImplementation();
    if (!original) throw Error("missing host");
    if (method === "mail.get")
      fake.client.request.mockImplementation((r) =>
        r.method === method
          ? new Promise((done) => {
              resolve = done;
            })
          : original(r),
      );
    mount();
    if (method === "mail.set") {
      await loaded();
      fake.client.request.mockImplementation((r) =>
        r.method === method
          ? new Promise((done) => {
              resolve = done;
            })
          : original(r),
      );
      fireEvent.click(mailSwitch());
    }
    await waitFor(() => expect(resolve).toBeTypeOf("function"));
    fake.client.request.mockImplementation(original);
    nextAccount();
    await loaded();
    await act(async () => {
      resolve({ method, value: { consent: true } });
    });
    expect(checked()).toBe(false);
    expect(screen.queryByText(text.mailFailed)).toBeNull();
    expect(screen.queryByRole("button", { name: "Reintentar" })).toBeNull();
    expect(cache.getQueriesData({ queryKey: ["mail", 0] })).toEqual([]);
  },
);
it("prevents mail reads and writes while account confirmation is absent", async () => {
  session.invalidate();
  mount();
  await screen.findByRole("switch", { name: text.mail });
  expect(blocked()).toBe(true);
  fireEvent.click(mailSwitch());
  expect(
    fake.client.request.mock.calls.some(([r]) => r.method.startsWith("mail.")),
  ).toBe(false);
  act(confirm);
  await loaded();
});
