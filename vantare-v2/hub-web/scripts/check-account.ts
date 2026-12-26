import assert from "node:assert/strict";
import { writeFile } from "node:fs/promises";
import { resolve } from "node:path";
import type { Page } from "playwright-core";
import { accessText } from "../src/renderer/i18n/access.es.ts";
import {
  accountText,
  cuentaText as text,
} from "../src/renderer/i18n/account.es.ts";
import AxeBuilder from "./axe.ts";
import { checkAccountLicense } from "./check-account-license.ts";
import { accountScenes } from "./visual-diff/account.ts";
export async function checkAccount(page: Page, base: string, evidence: string) {
  const reports: { state: string; violations: unknown[] }[] = [];
  const check = async (state: string) => {
    const report = await new AxeBuilder({ page })
      .withTags(["wcag2a", "wcag2aa", "wcag21aa"])
      .analyze();
    reports.push({ state, violations: report.violations });
    await writeFile(
      resolve(evidence, "account-axe.json"),
      JSON.stringify(reports, null, 2),
    );
    assert.deepEqual(report.violations, [], `account ${state}`);
    // axe no mide el contraste sobre un degradado, como el de los botones.
    const recoloured = await page
      .locator(".v-button-label")
      .evaluateAll((labels) =>
        labels
          .filter(
            (label) =>
              label.parentElement &&
              getComputedStyle(label).color !==
                getComputedStyle(label.parentElement).color,
          )
          .map((label) => label.textContent),
      );
    assert.deepEqual(recoloured, [], `button label colour ${state}`);
  };
  const exact = (name: string) =>
    page.getByRole("button", { name, exact: true });
  const open = async (scheme: string, scene: string) => {
    await page.goto(`${base}?escena=visual-${scheme}:${scene}`);
    await page.locator(".v-sidebar").waitFor();
    await page.locator(".v-sidebar-account, .v-account-link").first().click();
    await page
      .getByRole("heading", { name: "Marco Vidal", exact: true })
      .waitFor();
    await page.waitForFunction(
      (expected) => document.documentElement.dataset.scheme === expected,
      scheme,
    );
    await page.evaluate(() => document.fonts.ready);
  };
  for (const scheme of ["dark", "light"]) {
    await page.goto(`${base}?escena=visual-${scheme}:cuenta-base`);
    await accountScenes["cuenta-base"].prepare(page);
    await page.evaluate(() => document.fonts.ready);
    for (const expanded of [false, true]) {
      const nav = page.locator(".v-sidebar");
      if (
        (await nav.evaluate(
          (node) => !node.classList.contains("v-sidebar--collapsed"),
        )) !== expanded
      )
        await page.keyboard.press("Control+b");
      // Tira de 70; desplegado, además el menú de sección (280) y su margen.
      assert.equal((await nav.boundingBox())?.width, expanded ? 358 : 70);
      await check(`${scheme}/expanded=${expanded}`);
    }
    // Comprar y dejar de esperar.
    await open(scheme, "cuenta-gratis");
    await page
      .getByRole("radio", { name: new RegExp(text.tariffs.proMonthly.name) })
      .check({ force: true });
    await check(`${scheme}/free`);
    await page.screenshot({
      path: resolve(evidence, `account-free-${scheme}.png`),
    });
    await exact(text.tariffs.proMonthly.buy).click();
    await page.getByText(text.waiting, { exact: true }).waitFor();
    assert.equal(await page.getByRole("radio").count(), 0);
    await check(`${scheme}/purchaseWaiting`);
    await exact(text.stopWaiting).click();
    await page.getByRole("radio").first().waitFor();
    // Eliminar: el botón no deja confirmar sin el correo.
    await exact(text.deleteAction).click();
    const dialog = page.getByRole("alertdialog", {
      name: text.deleteTitle,
      exact: true,
    });
    const hold = dialog.getByRole("button", {
      name: text.deleteHold,
      exact: true,
    });
    assert.equal(await hold.isDisabled(), true);
    await dialog.getByRole("textbox").fill("marco@ejemplo.com");
    assert.equal(await hold.isDisabled(), false);
    await check(`${scheme}/delete`);
    await page.screenshot({
      path: resolve(evidence, `account-delete-${scheme}.png`),
    });
    await dialog
      .getByRole("button", { name: text.cancel, exact: true })
      .click();
    await dialog.waitFor({ state: "detached" });
    // Datos de piloto en edición.
    await exact(text.pilotEdit).click();
    await check(`${scheme}/pilotForm`);
    await exact(text.cancel).click();
    await exact(accountText.logout).click();
    await page
      .getByRole("button", { name: accessText.email, exact: true })
      .waitFor();
    await open(scheme, "cuenta-founders");
    await page.getByText(text.foundersPlan, { exact: true }).waitFor();
    assert.equal(await page.getByRole("radio").count(), 0);
    await check(`${scheme}/founders`);
  }
  await checkAccountLicense(page, base, evidence);
}
