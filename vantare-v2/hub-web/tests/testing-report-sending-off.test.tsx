// @vitest-environment jsdom

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import type { ReactNode } from "react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { AccountProvider } from "../src/renderer/app/AccountState";
import { HostProvider } from "../src/renderer/app/Host";
import { Client } from "../src/renderer/bridge/client";
import { reportText } from "../src/renderer/i18n/testing-report";
import { testingTriageText as triage } from "../src/renderer/i18n/testing-triage";
import { testingText as text } from "../src/renderer/screens/testing/es";
import {
  ReportsProvider,
  useReports,
} from "../src/renderer/screens/testing/ReportsState";
import { reportSendingAvailable } from "../src/renderer/screens/testing/report-sending";
import {
  Reports,
  type ReportsView,
} from "../src/renderer/screens/testing/Testing";
import { TestingRail } from "../src/renderer/screens/testing/TestingRail";
import { ToastProvider } from "../src/renderer/ui/Layers";

let cache: QueryClient;
function Ready() {
  const state = useReports();
  return (
    <output data-testid="ready">
      {String(state.available && state.loaded)}
    </output>
  );
}
beforeEach(async () => {
  await import("../src/mock/host");
  vi.stubGlobal("matchMedia", () => ({
    matches: false,
    addEventListener() {},
    removeEventListener() {},
  }));
  cache = new QueryClient({ defaultOptions: { queries: { retry: false } } });
});
afterEach(() => {
  cleanup();
  cache.clear();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  window.history.replaceState(null, "", "/");
});
async function mount(scene: string, view?: ReportsView, extra?: ReactNode) {
  window.history.replaceState(null, "", `/?escena=${scene}`);
  render(
    <QueryClientProvider client={cache}>
      <HostProvider>
        <ToastProvider>
          <AccountProvider>
            <ReportsProvider>
              <Ready />
              <Reports view={view} />
              {extra}
              <TestingRail />
            </ReportsProvider>
          </AccountProvider>
        </ToastProvider>
      </HostProvider>
    </QueryClientProvider>,
  );
  await waitFor(() =>
    expect(screen.getByTestId("ready").textContent).toBe("true"),
  );
}
function expectNoSending() {
  expect(screen.getByText(text.sendingUnavailable)).toBeTruthy();
  expect(screen.getByText(text.sendingUnavailableHelp)).toBeTruthy();
  for (const name of [
    text.send,
    triage.send,
    triage.prepare,
    reportText.prepare,
    reportText.pending,
  ])
    expect(screen.queryByRole("button", { name })).toBeNull();
  for (const name of [text.localConsent, text.consent, triage.consent])
    expect(screen.queryByRole("checkbox", { name })).toBeNull();
  expect(screen.getByRole("button", { name: text.diagnostic })).toBeTruthy();
  expect(screen.getByText(text.goodReportLocalHelp)).toBeTruthy();
  expect(screen.queryByText(text.goodReportHelp)).toBeNull();
}

it("ships with report sending switched off", () => {
  expect(reportSendingAvailable).toBe(false);
});
it.each([
  ["simple report", "testing-reports"],
  ["tester review", "testing-tester-reports"],
])(
  "replaces the unsaved notes of the %s with the draft that is kept",
  async (_name, scene) => {
    await mount(scene);
    expectNoSending();
    expect(screen.queryAllByRole("textbox")).toEqual([]);
    expect(screen.queryByText(text.localHelp)).toBeNull();
    expect(screen.queryByText(triage.help)).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: text.writeDraft }));
    expect(
      screen.getByRole("textbox", { name: reportText.action }),
    ).toBeTruthy();
    expect(screen.getByText(reportText.notesLocal)).toBeTruthy();
  },
);
it("goes from my reports to the saved draft", async () => {
  await mount("testing-tester-reports");
  fireEvent.click(screen.getByRole("button", { name: text.myReports }));
  fireEvent.click(screen.getByRole("button", { name: text.newReport }));
  expect(screen.getByRole("textbox", { name: reportText.action })).toBeTruthy();
});
it("keeps the local draft in the composer without preview or send requests", async () => {
  await mount("testing-tester-reports", "compose");
  const calls = vi.spyOn(Client.prototype, "request");
  expectNoSending();
  expect(screen.getByText(reportText.notesLocal)).toBeTruthy();
  fireEvent.change(screen.getByRole("textbox", { name: reportText.action }), {
    target: { value: "Abrir Testing Center" },
  });
  const save = screen.getByRole("button", { name: reportText.save });
  await waitFor(() => expect(save.hasAttribute("disabled")).toBe(false));
  fireEvent.click(save);
  await waitFor(() =>
    expect(screen.queryByRole("button", { name: reportText.save })).toBeNull(),
  );
  expectNoSending();
  expect(
    calls.mock.calls.filter(([request]) =>
      /^(report\.(prepare|retryPrepare|send)|triage\.|testing\.contribute)/.test(
        request.method,
      ),
    ),
  ).toEqual([]);
});

// El anfitrión niega testing.refresh sin acceso de tester (issue 3034).
it.each([undefined, "list"] as const)(
  "offers no report lookup to a verified account without tester access (view %s)",
  async (view) => {
    const calls = vi.spyOn(Client.prototype, "request");
    await mount("testing-reports", view);
    for (const name of [text.myReports, text.reload])
      expect(screen.queryByRole("button", { name })).toBeNull();
    expect(screen.queryByText(text.emptyHelp)).toBeNull();
    expectNoSending();
    expect(screen.getByRole("button", { name: text.writeDraft })).toBeTruthy();
    expect(
      screen.getByRole("button", { name: text.withScreenshots }),
    ).toBeTruthy();
    expect(
      calls.mock.calls.filter(
        ([request]) => request.method === "testing.refresh",
      ),
    ).toEqual([]);
  },
);
it("keeps the report lookup for a tester", async () => {
  await mount("testing-tester-reports");
  const calls = vi.spyOn(Client.prototype, "request");
  fireEvent.click(screen.getByRole("button", { name: text.myReports }));
  expect(screen.getByRole("button", { name: text.reload })).toBeTruthy();
  await waitFor(() =>
    expect(calls).toHaveBeenCalledWith({ method: "testing.refresh" }),
  );
});
function Contribute() {
  const state = useReports();
  return (
    <>
      <button type="button" onClick={() => state.setConsent(true)}>
        consent
      </button>
      <button type="button" onClick={() => void state.contribute()}>
        contribute
      </button>
    </>
  );
}
it("shows what a non-tester already sent, still without a lookup", async () => {
  await mount("testing-reports", undefined, <Contribute />);
  const calls = vi.spyOn(Client.prototype, "request");
  fireEvent.click(screen.getByRole("button", { name: "consent" }));
  fireEvent.click(screen.getByRole("button", { name: "contribute" }));
  fireEvent.click(await screen.findByRole("button", { name: text.myReports }));
  expect(screen.getByText(text.listTitle)).toBeTruthy();
  expect(screen.queryByRole("button", { name: text.reload })).toBeNull();
  expect(
    calls.mock.calls.filter(
      ([request]) => request.method === "testing.refresh",
    ),
  ).toEqual([]);
});
