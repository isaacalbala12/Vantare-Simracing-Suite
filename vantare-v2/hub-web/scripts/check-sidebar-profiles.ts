import assert from "node:assert/strict";
import type { Page } from "playwright-core";

/**
 * #2632. Los perfiles del Lanzador salen en un panel flotante junto al menú de
 * sección. En Chromium (jsdom no mide):
 * - la tira de iconos se ve entera: las siete secciones y Ajustes, sin cortes;
 * - el panel cabe en la ventana, lista todos los perfiles y el primero se ve
 *   entero; si no caben todos, se llega al último desplazando la lista;
 * - la cuenta queda al pie del menú, dentro de la ventana;
 * - Escape y pulsar fuera lo cierran y el foco vuelve a la pestaña.
 */
export async function checkSidebarProfiles(page: Page, base: string) {
  const viewport = page.viewportSize();
  try {
    for (const [width, height] of [
      [1440, 900],
      [1280, 800],
      [1280, 720],
    ] as const) {
      const at = `${width}×${height}`;
      await page.setViewportSize({ width, height });
      await page.goto(`${base}?escena=visual-dark:launcher-base`);
      await page.locator(".v-rail").waitFor();
      await page.getByRole("button", { name: /^Lanzador$/ }).click();
      await page.locator(".v-launcher-summary").waitFor({ state: "attached" });
      await page.evaluate(() => document.fonts.ready.then(() => undefined));

      const rail = await page
        .locator(".v-rail [data-nav]")
        .evaluateAll((nodes) =>
          nodes.map((node) => {
            const box = node.getBoundingClientRect();
            return {
              id: node.getAttribute("data-nav"),
              top: box.top,
              bottom: box.bottom,
              height: box.height,
            };
          }),
        );
      assert.equal(rail.length, 8, `${at}: siete secciones y Ajustes`);
      for (const item of rail) {
        assert.equal(item.height, 44, `${at}: «${item.id}» mide 44 px`);
        assert.ok(
          item.top >= 0 && item.bottom <= height,
          `${at}: «${item.id}» se sale de la ventana`,
        );
      }
      const account = await page
        .locator(".v-menu .v-account-link")
        .boundingBox();
      assert.ok(
        account && account.y + account.height <= height,
        `${at}: la cuenta queda fuera de la ventana`,
      );

      const tab = page.getByRole("tab", { name: "Perfiles", exact: true });
      const panel = page.locator(".v-flyout");
      await tab.click();
      await panel.waitFor();
      const rows = panel.locator(".v-launcher-profile-row");
      const count = await rows.count();
      assert.ok(count > 0, `Control positivo: perfiles en el panel a ${at}`);
      assert.equal(
        await panel.locator(".v-flyout-count").textContent(),
        String(count),
        `${at}: la cantidad del panel`,
      );
      const box = await panel.boundingBox();
      assert.ok(
        box && box.x >= 0 && box.y >= 0 && box.y + box.height <= height,
        `${at}: el panel no cabe en la ventana`,
      );
      for (const row of [rows.first(), rows.last()]) {
        await row.scrollIntoViewIfNeeded();
        const whole = await row.evaluate((node) => {
          const list = node.closest(".v-flyout-rows");
          if (!list) return false;
          const bounds = list.getBoundingClientRect();
          const rect = node.getBoundingClientRect();
          return rect.top >= bounds.top - 1 && rect.bottom <= bounds.bottom + 1;
        });
        assert.ok(whole, `${at}: un perfil no se llega a ver entero`);
      }

      const focused = () =>
        page.waitForFunction(
          () =>
            document.activeElement?.getAttribute("data-flyout-trigger") ===
            "profiles",
        );
      await page.keyboard.press("Escape");
      await panel.waitFor({ state: "detached" });
      await focused();
      await tab.click();
      await panel.waitFor();
      await page.mouse.click(width - 8, height / 2);
      await panel.waitFor({ state: "detached" });
      await focused();
    }
  } finally {
    if (viewport) await page.setViewportSize(viewport);
  }
}
