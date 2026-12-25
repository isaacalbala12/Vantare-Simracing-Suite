import assert from "node:assert/strict";
import type { Page } from "playwright-core";

export async function checkAccountDensity(page: Page, base: string) {
  const original = page.viewportSize();
  try {
    for (const [width, height] of [
      [1440, 900],
      [1280, 800],
    ]) {
      await page.setViewportSize({ width, height });
      await page.goto(`${base}?escena=cuenta-base`);
      await page.locator(".v-account-link").click();
      await page.locator(".v-account-overview").waitFor();
      for (const scheme of ["dark", "light"]) {
        await page.evaluate((value) => {
          document.documentElement.dataset.scheme = value;
        }, scheme);
        for (const expanded of [false, true]) {
          const nav = page.locator(".v-sidebar");
          if (
            (await nav.evaluate(
              (node) => !node.classList.contains("v-sidebar--collapsed"),
            )) !== expanded
          )
            await page
              .getByRole("button", {
                name: /^(Plegar|Desplegar) el menú/,
                exact: true,
              })
              .first()
              .click();
          const heading = page.locator(".v-account-identity h1");
          assert.equal(
            await heading.evaluate((node) => getComputedStyle(node).fontSize),
            "20px",
          );
          assert.equal(
            await page.locator(".v-account-contribution").isVisible(),
            true,
          );
          const modules = page.locator(".v-account-module");
          assert.ok(
            (await modules.count()) >= 5,
            "Positive control: account modules must be present",
          );
          assert.ok(
            await page
              .locator(".v-account-page")
              .evaluate((node) => node.scrollWidth <= node.clientWidth + 1),
            "Account column must not overflow sideways",
          );
        }
      }
    }
  } finally {
    if (original) await page.setViewportSize(original);
  }
}
