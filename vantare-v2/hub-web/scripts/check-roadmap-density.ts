import assert from "node:assert/strict";
import type { Page } from "playwright-core";
import { openRoadmap } from "./nav.ts";

/** Novedades: tarjeta y dos columnas que llegan al pie, sin salirse de ancho. */
export async function checkRoadmapDensity(page: Page, base: string) {
  const original = page.viewportSize();
  try {
    for (const [width, height] of [
      [1440, 900],
      [1280, 720],
    ]) {
      await page.setViewportSize({ width, height });
      await page.goto(`${base}?escena=roadmap-published`);
      await openRoadmap(page);
      await page.locator(".h-news-coming").waitFor();
      for (const scheme of ["dark", "light"]) {
        await page.evaluate((value) => {
          document.documentElement.dataset.scheme = value;
        }, scheme);
        const columns = page.locator(".h-news-scroll");
        assert.equal(await columns.count(), 2, "Las dos columnas");
        for (const column of await columns.all())
          assert.ok(
            await column.evaluate((node) => {
              const main = node.closest(".v-shell-main");
              if (!main) return false;
              const footer =
                main.getBoundingClientRect().bottom -
                parseFloat(getComputedStyle(main).paddingBottom);
              const bounds = node.getBoundingClientRect();
              return (
                bounds.height > 100 &&
                bounds.bottom <= footer + 2 &&
                node.scrollWidth <= node.clientWidth
              );
            }),
            `Novedades cortada a ${width}×${height}`,
          );
      }
    }
  } finally {
    if (original) await page.setViewportSize(original);
  }
}
