import assert from "node:assert/strict";
import { resolve } from "node:path";
import type { Page } from "playwright-core";
import { accessText } from "../src/renderer/i18n/access.es.ts";
import {
  accountText,
  cuentaText as text,
} from "../src/renderer/i18n/account.es.ts";
import AxeBuilder from "./axe.ts";

/**
 * Account/license QA scenes of the simulated Hub (mock/modules/account-license.ts):
 * unverified → verified → signed out, and a blocked account. Each state is
 * checked with axe and captured for review.
 */
export async function checkAccountLicense(
  page: Page,
  base: string,
  evidence: string,
) {
  const state = async (scheme: string, name: string) => {
    const report = await new AxeBuilder({ page })
      .withTags(["wcag2a", "wcag2aa", "wcag21aa"])
      .analyze();
    assert.deepEqual(report.violations, [], `license ${scheme}/${name}`);
    await page.screenshot({
      path: resolve(evidence, `licencia-${scheme}-${name}.png`),
    });
  };
  const open = async (scheme: string, scene: string) => {
    await page.goto(`${base}?escena=visual-${scheme}:${scene}`);
    await page.locator(".v-sidebar").waitFor();
    await page.locator(".v-sidebar-account, .v-account-link").first().click();
    await page
      .getByRole("heading", { name: "Marco Vidal", exact: true })
      .waitFor();
    await page.evaluate(() => document.fonts.ready);
  };
  // El menú sigue al evento `core`: Calendario está siempre, pero solo se abre
  // con el acceso de tester comprobado; si no, dice por qué.
  const calendar = async (
    expected: "closed" | "open",
    scheme: string,
    name: string,
  ) => {
    await page.locator('.v-sidebar [data-nav="calendar"]').click();
    const reason = page.getByRole("heading", { name: /^Calendario está/ });
    if (expected === "closed") await reason.waitFor();
    else
      await page
        .locator(".v-calendar, .v-calendar-page, [role=tab]")
        .first()
        .waitFor();
    assert.equal(
      await reason.count(),
      expected === "closed" ? 1 : 0,
      `calendar menu ${scheme}/${name}`,
    );
    await page.locator('.v-sidebar [data-nav="account"]').click();
    await page
      .getByRole("heading", { name: "Marco Vidal", exact: true })
      .waitFor();
  };
  const shows = (value: string) =>
    page.getByText(value, { exact: true }).first().waitFor();
  const button = (name: string) =>
    page.getByRole("button", { name, exact: true });
  for (const scheme of ["dark", "light"]) {
    await open(scheme, "cuenta-transicion");
    await shows(text.unverified);
    await calendar("closed", scheme, "sin-verificar");
    await state(scheme, "1-sin-verificar");
    await button(text.check).click();
    await shows(text.testerPlan);
    await calendar("open", scheme, "verificado");
    await state(scheme, "2-verificado");
    await button(accountText.logout).click();
    await page
      .getByRole("button", { name: accessText.email, exact: true })
      .waitFor();
    await state(scheme, "3-sesion-cerrada");
    await open(scheme, "cuenta-bloqueada-caducada");
    await shows("La credencial ha caducado; comprueba el acceso.");
    await calendar("closed", scheme, "bloqueada");
    await state(scheme, "4-bloqueada");
    await button(text.check).click();
    await button(text.card).waitFor();
    // B3: the tester's date and warnings; a tester never sees a purchase.
    for (const [scene, warning] of [
      ["cuenta-tester", null],
      ["cuenta-tester-caduca", "Tu acceso caduca el"],
      ["cuenta-tester-gracia", "Estás en carrera"],
    ] as const) {
      await open(scheme, scene);
      if (warning) await page.getByText(warning).waitFor();
      else await shows(text.testerPlan);
      assert.equal(
        await page.getByRole("radio").count(),
        0,
        `purchase for a tester ${scheme}/${scene}`,
      );
      await state(scheme, `5-${scene}`);
    }
  }
}
