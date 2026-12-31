// @vitest-environment jsdom

// «Adjuntar el registro»: va dentro del informe, en un solo envío y con una sola
// revisión, con lo escrito tal cual.
import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { Client } from "../src/renderer/bridge/client";
import { reportText } from "../src/renderer/i18n/testing-report";
import { testingTriageText } from "../src/renderer/i18n/testing-triage";
import { pruebasText as ui } from "../src/renderer/screens/testing/pruebas.es";
import { LogView } from "../src/renderer/ui/pruebas/LogView";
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
  expect(await screen.findByRole("checkbox", { name: plain })).toBeTruthy();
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

it("reads the log as text and keeps the whole technical detail folded", async () => {
  const accepted = "2026-11-10T12:00:00Z";
  const content = JSON.stringify([
    { level: "ERROR", module: "services", relative_ms: 61000 },
    { level: "INFO", module: "services", relative_ms: 3000 },
  ]);
  const payload = JSON.stringify({
    p_title: "x",
    p_body: "x",
    p_context: { consent: { accepted_at: accepted } },
    p_attachments: [{ kind: "app_log", content, sha256: "0" }],
  });
  render(<LogView payload={payload} />);
  const clock = (ago: number) =>
    new Date(Date.parse(accepted) - ago).toLocaleTimeString("es-ES");
  const rows = screen.getAllByRole("listitem").map((row) => row.textContent);
  expect(rows).toEqual([
    `${clock(61000)}${ui.logFailed}${ui.logError}`,
    `${clock(3000)}${ui.logDone}${ui.logInfo}`,
  ]);
  const detail = document.querySelector("details");
  expect(detail?.open).toBe(false);
  // Entero, salvo los dos campos del texto, que se enseñan aparte.
  const { p_title, p_body, ...rest } = JSON.parse(payload);
  expect(JSON.parse(log()?.textContent ?? "")).toEqual(rest);
});

it("says when the log was cut instead of claiming it is empty", () => {
  const cut = { kind: "app_log", content: 'vel":"INFO"}]' };
  render(<LogView payload={JSON.stringify({ p_attachments: [cut] })} />);
  expect(screen.getByText(ui.logCut)).toBeTruthy();
  expect(screen.queryByText(ui.logEmpty)).toBeNull();
  expect(log()?.textContent).toContain("app_log");
});

it("does not invent events when the log carries none", () => {
  render(<LogView payload={JSON.stringify({ p_attachments: [] })} />);
  expect(screen.queryByRole("listitem")).toBeNull();
  expect(screen.getByText(ui.logEmpty)).toBeTruthy();
});
