// @vitest-environment jsdom

import { act, fireEvent, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import type { CoreStatus } from "../src/contract/generated/contract";
import { coreKey } from "../src/renderer/app/Host";
import { Client } from "../src/renderer/bridge/client";
import { reportText } from "../src/renderer/i18n/testing-report";
import { testingTriageText as triage } from "../src/renderer/i18n/testing-triage";
import { pruebasText as ui } from "../src/renderer/screens/testing/pruebas.es";
import { reportSendingAvailable } from "../src/renderer/screens/testing/report-sending";
import {
  box,
  button,
  cache,
  mount,
  reports,
  setup,
  teardown,
  tree,
} from "./pruebas-harness";

afterEach(teardown);

const sendCalls =
  /^(report\.(prepare|retryPrepare|send)|triage\.(send|report))/;

function expectNoSending() {
  expect(screen.getByText(ui.noSending)).toBeTruthy();
  for (const name of [ui.send, ui.review, reportText.send, reportText.pending])
    expect(screen.queryByRole("button", { name })).toBeNull();
  for (const name of [reportText.consent, triage.consent])
    expect(screen.queryByRole("checkbox", { name })).toBeNull();
}

it("ships with report sending switched off", () => {
  expect(reportSendingAvailable).toBe(false);
});

it("keeps the draft and shows what would go, without preview or send requests", async () => {
  await setup("testing-tester-reports");
  await mount();
  const calls = vi.spyOn(Client.prototype, "request");
  expectNoSending();
  fireEvent.change(box(ui.field), { target: { value: "Se quedó vacío" } });
  fireEvent.click(button(ui.saveDraft));
  expect(await screen.findByRole("button", { name: ui.saved })).toBeTruthy();
  fireEvent.click(button(ui.reviewOff));
  const panel = screen.getByRole("region", { name: ui.allOff }).textContent;
  expect(panel).toContain(ui.staysHere);
  expect(panel).not.toMatch(/Lo que has escrito\d|letra/);
  expect(panel).toContain(ui.bug);
  expect(panel).toContain(ui.pcHelp);
  expectNoSending();
  expect(
    calls.mock.calls.filter(([request]) => sendCalls.test(request.method)),
  ).toEqual([]);
});

it("does not promise to keep the text while the service that saves it is down", async () => {
  await setup("testing-tester-reports");
  await mount();
  expect(screen.getByText(ui.savedHere, { exact: false })).toBeTruthy();
  act(() =>
    cache.setQueryData(coreKey, {
      ...cache.getQueryData<CoreStatus>(coreKey),
      services: "unavailable",
    }),
  );
  expect(await screen.findByText(ui.offline)).toBeTruthy();
  expect(screen.queryByText(ui.savedHere, { exact: false })).toBeNull();
});

it("offers the local diagnostic as the manual way out and comes back", async () => {
  await setup("testing-tester-reports");
  await mount();
  fireEvent.change(box(ui.field), { target: { value: "Se conserva" } });
  fireEvent.click(button(ui.export));
  expect(screen.queryByRole("textbox", { name: ui.field })).toBeNull();
  fireEvent.click(button(ui.back));
  expect(box(ui.field).value).toBe("Se conserva");
});

// El anfitrión niega testing.refresh sin acceso de tester (issue 3034).
it("offers no report lookup nor new text to a verified account without tester access", async () => {
  await setup("testing-reports");
  const calls = vi.spyOn(Client.prototype, "request");
  await mount();
  expect(screen.getByRole("heading", { name: ui.onlyTesters })).toBeTruthy();
  expect(screen.queryByRole("textbox")).toBeNull();
  expect(screen.queryByText(ui.mine)).toBeNull();
  expect(
    calls.mock.calls.filter(
      ([request]) => request.method === "testing.refresh",
    ),
  ).toEqual([]);
});

it("keeps what an account without tester access had already written", async () => {
  await setup("testing-reports");
  const view = await mount();
  act(() => reports.edit({ observedText: "Lo que escribí" }));
  await act(async () => {
    view.rerender(tree(undefined, false));
  });
  view.rerender(tree());
  expect(box(ui.field).value).toBe("Lo que escribí");
  expectNoSending();
  expect(screen.queryByRole("switch", { name: ui.attach })).toBeNull();
});

it("asks a tester once for what was sent", async () => {
  await setup("testing-tester-reports");
  const calls = vi.spyOn(Client.prototype, "request");
  await mount();
  await waitFor(() =>
    expect(
      calls.mock.calls.filter(
        ([request]) => request.method === "testing.refresh",
      ),
    ).toHaveLength(1),
  );
});

// El registro se enseña aunque no se pueda enviar; ocupado, se vuelve a pedir.
it("shows the log and retries Busy without losing the selection", async () => {
  await setup("testing-tester-triage-busy");
  await mount();
  const calls = vi.spyOn(Client.prototype, "request");
  fireEvent.click(screen.getByRole("switch", { name: ui.attach }));
  fireEvent.click(button(ui.reviewOff));
  await waitFor(() =>
    expect(document.querySelector(".h-pruebas-log")).toBeTruthy(),
  );
  const attached = {
    method: "triage.prepare",
    selection: { items: ["system", "session", "app_log"] },
    consent: true,
  };
  expect(calls.mock.calls.map(([request]) => request)).toEqual([
    attached,
    attached,
  ]);
  expectNoSending();
});
