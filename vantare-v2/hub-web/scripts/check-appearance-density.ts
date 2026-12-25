import assert from "node:assert/strict";
import type { Page } from "playwright-core";
import { sectionTab } from "./nav.ts";

export async function checkAppearanceDensity(original: Page, base: string) {
  const browser = original.context().browser();
  assert.ok(browser);
  const context = await browser.newContext();
  try {
    for (const [width, height] of [
      [1440, 900],
      [1280, 800],
    ]) {
      const page = await context.newPage();
      page.setDefaultTimeout(15000);
      try {
        await page.setViewportSize({ width, height });
        await page.goto(`${base}?escena=visual-dark:ajustes-con-diseno`);
        await sectionTab(page, "Apariencia");
        await page
          .locator(".v-appearance-groups .v-setting-row")
          .first()
          .waitFor();
        await page.evaluate(async () => {
          await document.fonts.ready;
        });
        for (const scheme of ["dark", "light"]) {
          await page.evaluate((value) => {
            document.documentElement.dataset.scheme = value;
          }, scheme);
          for (const expanded of [false, true]) {
            const sidebar = page.locator(".v-sidebar");
            if (
              (await sidebar.evaluate(
                (node) => !node.classList.contains("v-sidebar--collapsed"),
              )) !== expanded
            )
              await page
                .getByRole("button", {
                  name: /^(Plegar|Desplegar) el menú/,
                })
                .first()
                .click();
            assert.equal(
              await sidebar.evaluate(
                (node) => !node.classList.contains("v-sidebar--collapsed"),
              ),
              expanded,
            );
            const groups = page.locator(".v-appearance-groups");
            assert.equal(await groups.count(), 1);
            const rows = groups.locator(
              ".v-setting-row:not(.v-setting-row--optional)",
            );
            assert.equal(
              await rows.count(),
              4,
              "Positive control: interface and motion controls remain",
            );
            assert.ok(
              await groups.evaluate(
                (node) => node.scrollWidth <= node.clientWidth + 1,
              ),
              "Appearance must not overflow sideways",
            );
            await sectionTab(page, "Atajos");
            const shortcutDescriptions = page.locator(
              ".v-setting-row > div:first-child > p.v-muted",
            );
            await shortcutDescriptions.first().waitFor();
            assert.ok(
              (await shortcutDescriptions.count()) > 0,
              "Positive control: shortcut scope/status text exists",
            );
            for (const description of await shortcutDescriptions.all())
              assert.ok(
                await description.isVisible(),
                "Appearance density must never hide shortcut warnings or scope text",
              );
            await sectionTab(page, "Apariencia");
            await groups.waitFor();
          }
        }
      } finally {
        await page.close();
      }
    }
  } finally {
    await context.close();
  }
}
