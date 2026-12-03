import { afterEach, expect, it, vi } from "vitest";
import { testingQuestionnairesText as questionnaires } from "../src/renderer/i18n/testing-questionnaires";
import { testingSummaryText as summary } from "../src/renderer/i18n/testing-summary";
import { testingText } from "../src/renderer/screens/testing/es";

afterEach(() => {
  vi.doUnmock("../src/renderer/screens/testing/report-sending");
  vi.resetModules();
});

// Issue 3033: fuera del Testing Center ningún texto promete un envío que no existe.
async function texts(reportSendingAvailable: boolean) {
  vi.resetModules();
  vi.doMock("../src/renderer/screens/testing/report-sending", () => ({
    reportSendingAvailable,
  }));
  const { accountText } = await import("../src/renderer/i18n/account.es");
  const { privacyText } = await import("../src/renderer/i18n/privacy.es");
  const { workshopText } = await import("../src/renderer/i18n/workshop");
  return {
    account: [accountText.contributionHelp, accountText.contributionHelpTester],
    privacy: privacyText.whatHelp,
    workshop: [workshopText.noDemoDetails, workshopText.tooLargeDetails],
  };
}

it("con el envío apagado lo dice y no manda avisar desde Testing Center", async () => {
  const { account, privacy, workshop } = await texts(false);
  for (const text of account)
    expect(text).toContain(`${testingText.sendingUnavailable}.`);
  expect(privacy).toContain("todavía no se pueden enviar");
  for (const text of workshop) {
    expect(text).toContain("por el canal que te indiquemos en la invitación.");
    expect(text).not.toContain("desde Testing Center");
  }
});

it("con el envío encendido ofrece enviar y vuelve a remitir a Testing Center", async () => {
  const { account, privacy, workshop } = await texts(true);
  for (const text of account) {
    expect(text).toContain("enviar informes");
    expect(text).not.toContain("todavía no");
  }
  expect(privacy).toContain("solo se envían al confirmarlos");
  for (const text of workshop) expect(text).toMatch(/desde Testing Center\.$/);
});

it.each([true, false])(
  "privacidad dice que las respuestas a cuestionarios se envían (envío de informes: %s)",
  async (available) => {
    const { privacy } = await texts(available);
    expect(privacy).toMatch(/se envían al guardarlas, ligadas a tu cuenta\.$/);
  },
);

it("los recuentos del Testing Center distinguen uno de varios", () => {
  expect([0, 1, 2].map(questionnaires.count)).toEqual([
    "0 cuestionarios cargados (últimos 10)",
    "1 cuestionario cargado (últimos 10)",
    "2 cuestionarios cargados (últimos 10)",
  ]);
  expect([1, 2].map(summary.reports)).toEqual([
    "1 informe cargado (últimos 20)",
    "2 informes cargados (últimos 20)",
  ]);
  expect([1, 2].map(summary.receipts)).toEqual([
    "1 recibo de informe en esta sesión",
    "2 recibos de informes en esta sesión",
  ]);
  expect([1, 2].map(testingText.loadedReports)).toEqual([
    "1 informe cargado",
    "2 informes cargados",
  ]);
  expect([1, 2].map(testingText.acceptedReports)).toEqual([
    "1 aceptado",
    "2 aceptados",
  ]);
  expect([1, 2].map(testingText.fixedReports)).toEqual([
    "1 arreglado",
    "2 arreglados",
  ]);
});
