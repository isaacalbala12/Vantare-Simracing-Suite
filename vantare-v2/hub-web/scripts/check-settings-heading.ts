import assert from "node:assert/strict";
import type { Page } from "playwright-core";
import { sectionTab } from "./nav.ts";

/**
 * Ajustes: el buscador no puede tapar el título de la sección (#2633).
 * Chromium mide el layout real; jsdom no evalúa estas media queries.
 */
// Cuenta no está: es otra pantalla, sin buscador.
const tabs = [
  "General",
  "Apariencia",
  "Rendimiento en pista",
  "Atajos",
  "Actualizaciones",
  "Privacidad",
  "Diagnóstico",
] as const;

const sizes = [
  [1440, 900],
  [1280, 900],
  [1280, 820],
  [1280, 800],
  [1280, 720],
  // 1280x900 con zoom 125 %: el viewport CSS baja a 1024x720.
  [1024, 720],
] as const;

export async function checkSettingsHeading(page: Page, base: string) {
  const original = page.viewportSize();
  try {
    for (const [width, height] of sizes) {
      await page.setViewportSize({ width, height });
      await page.goto(`${base}?escena=ajustes-con-diseno`);
      await page
        .getByRole("tab", { name: "General", exact: true, includeHidden: true })
        .waitFor({ state: "attached" });
      const sidebar = page.locator(".v-sidebar");
      if (
        await sidebar.evaluate((node) =>
          node.classList.contains("v-sidebar--collapsed"),
        )
      )
        await page
          .getByRole("button", {
            name: /^(Plegar|Desplegar) el menú/,
            exact: true,
          })
          .first()
          .click();
      for (const scheme of ["light", "dark"] as const) {
        await page.evaluate((value) => {
          document.documentElement.dataset.scheme = value;
        }, scheme);
        for (const tab of tabs) {
          await sectionTab(page, tab);
          await page.getByRole("tabpanel").waitFor();
          const geometry = await page.locator(".h-head").evaluate((header) => {
            const title = header.querySelector("h1");
            const search = header.querySelector("input");
            if (!title || !search) return null;
            const a = title.getBoundingClientRect();
            const b = search.getBoundingClientRect();
            const h = header.getBoundingClientRect();
            return {
              overlap:
                Math.min(a.right, b.right) - Math.max(a.left, b.left) > 0 &&
                Math.min(a.bottom, b.bottom) - Math.max(a.top, b.top) > 0,
              inside: b.right <= h.right + 1 && b.width > 0,
            };
          });
          assert.ok(geometry, `${tab}: settings heading is missing`);
          const label = `${tab} ${width}x${height} ${scheme}`;
          assert.equal(geometry.overlap, false, `${label}: el buscador tapa`);
          assert.ok(geometry.inside, `${label}: el buscador se sale`);
        }
      }
    }
  } finally {
    await page.setViewportSize(original ?? { width: 1440, height: 900 });
  }
}
