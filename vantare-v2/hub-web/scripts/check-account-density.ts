import assert from "node:assert/strict";
import type { Page } from "playwright-core";

export async function checkAccountDensity(page: Page, base: string) {
  const original = page.viewportSize();
  try {
    for (const [width, height] of [
      [1440, 900],
      [1280, 800],
      [1280, 720],
    ]) {
      await page.setViewportSize({ width, height });
      await page.goto(`${base}?escena=cuenta-base`);
      await page.locator(".v-account-link").click();
      await page.locator(".v-cuenta").waitFor();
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
          assert.ok(
            (await page.locator(".h-apartado").count()) >= 4,
            "Positive control: account sections must be present",
          );
          assert.ok(
            await page
              .locator(".v-cuenta")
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
