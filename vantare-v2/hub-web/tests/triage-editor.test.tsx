// @vitest-environment jsdom

// «Adjuntar el registro»: es la recogida de datos del PC del núcleo (triage),
// con las tres partes del registro y nada de lo escrito.
import { act, fireEvent, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { triageItems } from "../src/contract/generated/triage";
import { Client } from "../src/renderer/bridge/client";
import { reportText } from "../src/renderer/i18n/testing-report";
import { testingTriageText } from "../src/renderer/i18n/testing-triage";
import { pruebasText as ui } from "../src/renderer/screens/testing/pruebas.es";
import {
  box,
  button,
  mount,
  reports,
  setup,
  teardown,
} from "./pruebas-harness";

// El envío está apagado (#3024); aquí se prueba la pantalla con él encendido.
vi.mock("../src/renderer/screens/testing/report-sending", () => ({
  reportSendingAvailable: true,
}));

afterEach(teardown);
beforeEach(() => setup("testing-tester-reports"));

const consent = `${reportText.consent}. ${testingTriageText.consent}`;
const attached = {
  method: "triage.prepare",
  selection: {
    items: triageItems.filter((item) =>
      ["system", "session", "app_log"].includes(item),
    ),
  },
  consent: true,
};
const prepares = (calls: { mock: { calls: unknown[][] } }) =>
  calls.mock.calls
    .map((call) => call[0] as { method: string })
    .filter((request) => request.method === "triage.prepare");

async function fill() {
  await mount();
  fireEvent.change(box(ui.field), { target: { value: "TEXTO_PRIVADO" } });
  act(() => reports.edit({ module: "hub" }));
}
const attach = () =>
  fireEvent.click(screen.getByRole("switch", { name: ui.attach }));

it("is off unless the tester turns it on", async () => {
  await fill();
  const calls = vi.spyOn(Client.prototype, "request");
  fireEvent.click(button(ui.review));
  expect(
    await screen.findByRole("checkbox", { name: reportText.consent }),
  ).toBeTruthy();
  expect(
    calls.mock.calls.filter(([request]) =>
      request.method.startsWith("triage."),
    ),
  ).toEqual([]);
});

it("shows the log before sending, without the written text, and sends each once", async () => {
  await fill();
  const calls = vi.spyOn(Client.prototype, "request");
  attach();
  fireEvent.click(button(ui.review));
  const accept = await screen.findByRole("checkbox", { name: consent });
  await waitFor(() =>
    expect(document.querySelector(".h-pruebas-log")).toBeTruthy(),
  );
  expect(prepares(calls)).toEqual([attached]);
  expect(document.querySelector(".h-pruebas-log")?.textContent).not.toContain(
    "TEXTO_PRIVADO",
  );
  fireEvent.click(accept);
  await waitFor(() => expect(button(reportText.send).disabled).toBe(false));
  fireEvent.click(button(reportText.send));
  expect(await screen.findByRole("heading", { name: ui.sent })).toBeTruthy();
  await waitFor(() =>
    expect(
      calls.mock.calls.filter(([request]) => request.method === "triage.send"),
    ).toHaveLength(1),
  );
  expect(
    calls.mock.calls.filter(([request]) => request.method === "report.send"),
  ).toHaveLength(1);
});

it("revokes the reviewed log when the text changes", async () => {
  await fill();
  attach();
  fireEvent.click(button(ui.review));
  await screen.findByRole("checkbox", { name: consent });
  fireEvent.change(box(ui.field), { target: { value: "Otra cosa" } });
  expect(screen.queryByRole("checkbox", { name: consent })).toBeNull();
  expect(document.querySelector(".h-pruebas-log")).toBeNull();
});

it("retries Busy without losing the selection", async () => {
  window.history.replaceState(null, "", "/?escena=testing-tester-triage-busy");
  await fill();
  const calls = vi.spyOn(Client.prototype, "request");
  attach();
  fireEvent.click(button(ui.review));
  await waitFor(() =>
    expect(document.querySelector(".h-pruebas-log")).toBeTruthy(),
  );
  expect(prepares(calls)).toEqual([attached, attached]);
});
