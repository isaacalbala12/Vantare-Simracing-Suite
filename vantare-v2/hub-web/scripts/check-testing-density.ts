import assert from "node:assert/strict";
import type { Page } from "playwright-core";

/** Pruebas: dos columnas sin pisarse y el formulario entero a la vista o con su desplazamiento. */
export async function checkTestingDensity(page: Page, base: string) {
  const original = page.viewportSize();
  try {
    for (const [width, height] of [
      [1440, 900],
      [1280, 720],
    ]) {
      await page.setViewportSize({ width, height });
      await page.goto(`${base}?escena=testing-tester-reports`);
      await page.locator('[data-nav="home"]').click();
      await page.locator('[data-menu="testing"]').click();
      const text = page.getByRole("textbox", { name: "Qué ha pasado" });
      await text.waitFor();
      for (const scheme of ["dark", "light"]) {
        await page.evaluate((value) => {
          document.documentElement.dataset.scheme = value;
        }, scheme);
        const card = await page.locator(".h-pruebas-card").boundingBox();
        const mine = await page.locator(".h-pruebas-mine").boundingBox();
        assert.ok(card && mine, "Pruebas necesita sus dos columnas");
        assert.ok(card.x + card.width <= mine.x, "Las columnas se pisan");
        assert.ok(card.y + card.height <= height, "La tarjeta se sale");
        assert.equal(await text.isVisible(), true);
        assert.equal(
          await page.evaluate(
            () => document.documentElement.scrollWidth <= innerWidth,
          ),
          true,
          "Desplazamiento horizontal",
        );
      }
    }
  } finally {
    if (original) await page.setViewportSize(original);
  }
}
