// @vitest-environment jsdom

// «Adjuntar el registro»: va dentro del informe, en un solo envío y con una sola
// revisión, con lo escrito tal cual.
import { act, fireEvent, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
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

const { retention } = testingTriageText;
/** Sin registro y con él: las dos dicen cuándo se borra lo escrito. */
const plain = `${reportText.consent}. ${retention}`;
const consent = `${reportText.consent}. ${testingTriageText.consent} ${retention}`;
/** Lo que pide la pantalla al anfitrión para revisar y enviar, en orden. */
const asked = (calls: { mock: { calls: unknown[][] } }) =>
  calls.mock.calls
    .map((call) => call[0] as { method: string })
    .filter(({ method }) => /^(triage|report)\./.test(method));
const log = () => document.querySelector(".h-pruebas-log");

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
    await screen.findByRole("checkbox", { name: plain }),
  ).toBeTruthy();
  expect(asked(calls)).toEqual([{ method: "report.prepare", log: false }]);
  expect(log()).toBeNull();
});

it("reviews report and log together and sends them in one request", async () => {
  await fill();
  const calls = vi.spyOn(Client.prototype, "request");
  attach();
  fireEvent.click(button(ui.review));
  const accept = await screen.findByRole("checkbox", { name: consent });
  expect(log()?.textContent).toContain("p_attachments");
  // Lo escrito se enseña una vez, no otra dentro del registro.
  const panel = screen.getByRole("region", { name: ui.all }).textContent;
  expect(panel?.split("TEXTO_PRIVADO")).toHaveLength(2);
  expect(log()?.textContent).not.toMatch(/p_title|p_body/);
  expect(button(reportText.send).disabled).toBe(true);
  fireEvent.click(accept);
  await waitFor(() => expect(button(reportText.send).disabled).toBe(false));
  const previewId = reports.preview?.id;
  fireEvent.click(button(reportText.send));
  expect(await screen.findByRole("heading", { name: ui.sent })).toBeTruthy();
  expect(asked(calls)).toEqual([
    { method: "report.prepare", log: true },
    { method: "report.send", previewId, consent: true },
  ]);
});

it("says what goes out, with the written text as it is", async () => {
  await fill();
  fireEvent.click(button(ui.review));
  await screen.findByRole("checkbox", { name: plain });
  const panel = screen.getByRole("region", { name: ui.all }).textContent;
  for (const part of ["TEXTO_PRIVADO", ui.kind, ui.bug, ui.where, ui.version])
    expect(panel).toContain(part);
  expect(screen.getByText(ui.noPersonal)).toBeTruthy();
});

it("shows markup and links as plain text", async () => {
  await fill();
  const written = "<b>negrita</b>\nhttps://ejemplo.invalid";
  fireEvent.change(box(ui.field), { target: { value: written } });
  fireEvent.click(button(ui.review));
  await screen.findByRole("checkbox", { name: plain });
  const panel = screen.getByRole("region", { name: ui.all });
  expect(panel.textContent).toContain(written);
  expect(panel.querySelector("b, a")).toBeNull();
});

it("does not review a text longer than the server admits", async () => {
  await fill();
  fireEvent.change(box(ui.field), { target: { value: "a".repeat(1001) } });
  expect(screen.getByText(ui.tooLong)).toBeTruthy();
  expect(button(ui.send).disabled).toBe(true);
  fireEvent.change(box(ui.field), { target: { value: "a".repeat(1000) } });
  expect(screen.queryByText(ui.tooLong)).toBeNull();
  await waitFor(() => expect(button(ui.send).disabled).toBe(false));
});

it("revokes the reviewed log when the text changes", async () => {
  await fill();
  attach();
  fireEvent.click(button(ui.review));
  await screen.findByRole("checkbox", { name: consent });
  fireEvent.change(box(ui.field), { target: { value: "Otra cosa" } });
  expect(screen.queryByRole("checkbox", { name: consent })).toBeNull();
  expect(log()).toBeNull();
});

it.each([true, false])(
  "asks again when the log is switched after reviewing (starting with it: %s)",
  async (first) => {
    await fill();
    if (first) attach();
    fireEvent.click(button(ui.review));
    fireEvent.click(await screen.findByRole("checkbox"));
    expect(reports.consent).toBe(true);
    attach();
    expect(reports.consent).toBe(false);
    expect(reports.preview).toBeUndefined();
    fireEvent.click(button(ui.review));
    const again = await screen.findByRole("checkbox");
    expect(again.getAttribute("aria-checked")).toBe("false");
    expect(log() !== null).toBe(!first);
  },
);

it("drops a review that arrives after switching the log", async () => {
  await fill();
  const original = Client.prototype.request;
  let deliver: (() => void) | undefined;
  vi.spyOn(Client.prototype, "request").mockImplementation(function (
    this: Client,
    request,
  ) {
    const reply = original.call(this, request);
    if (request.method !== "report.prepare") return reply;
    return new Promise((resolve) => {
      deliver = () => resolve(reply);
    });
  });
  fireEvent.click(button(ui.review));
  await waitFor(() => expect(deliver).toBeDefined());
  attach();
  await act(async () => deliver?.());
  await waitFor(() => expect(reports.busy).toBe(false));
  expect(reports.preview).toBeUndefined();
});
