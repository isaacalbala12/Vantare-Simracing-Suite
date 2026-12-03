import { afterEach, expect, it, vi } from "vitest";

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
  const { accountText: account } = await import(
    "../src/renderer/i18n/account.es"
  );
  const { privacyText: privacy } = await import(
    "../src/renderer/i18n/privacy.es"
  );
  const { workshopText: workshop } = await import(
    "../src/renderer/i18n/workshop"
  );
  return { account, privacy, workshop };
}

it("con el envío apagado dice que no se puede enviar y no remite a Testing Center para avisar", async () => {
  const { account, privacy, workshop } = await texts(false);
  expect(privacy.whatHelp).toContain("todavía no se pueden enviar");
  expect(privacy.whatHelp).toContain("se envían al guardarlas");
  expect(account.contributionHelp).toContain("todavía no está disponible");
  expect(account.contributionHelpTester).toContain(
    "todavía no está disponible",
  );
  for (const text of [workshop.noDemoDetails, workshop.tooLargeDetails]) {
    expect(text).toContain("el canal que te indiquemos en la invitación");
    expect(text).not.toContain("desde Testing Center");
  }
});

it("con el envío encendido vuelve a remitir a Testing Center", async () => {
  const { account, privacy, workshop } = await texts(true);
  expect(privacy.whatHelp).toContain("solo se envían al confirmarlos");
  expect(account.contributionHelp).not.toContain("todavía no");
  expect(account.contributionHelpTester).not.toContain("todavía no");
  expect(workshop.noDemoDetails).toContain("avísanos desde Testing Center.");
  expect(workshop.tooLargeDetails).toContain(
    "Avísanos desde Testing Center con el identificador de la escena.",
  );
});
