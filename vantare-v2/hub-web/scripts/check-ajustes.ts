import assert from "node:assert/strict";
import { mkdir } from "node:fs/promises";
import { resolve } from "node:path";
import type { Page } from "playwright-core";
import AxeBuilder from "./axe.ts";
import { sectionTab } from "./nav.ts";

/** Las páginas de Ajustes, con una fila que dice que ya está pintada. */
export const paginasDeAjustes = [
  ["General", "general", "toasts"],
  ["Apariencia", "apariencia", "reducedMotion"],
  ["En pista", "en-pista", "grabacion"],
  ["Atajos", "atajos", "commands"],
  ["Privacidad", "privacidad", "policy"],
  ["Versión y ayuda", "version-y-ayuda", "discord"],
] as const;

/** La letra de un botón es la del botón: nada la repinta desde fuera. */
async function recoloured(page: Page) {
  return page
    .locator(".v-ajustes .v-button-label")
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
}

/**
 * Las páginas de Ajustes a los tamaños del Hub, en claro y en oscuro: nada se
 * sale de lado, ningún control queda sin nombre y axe no encuentra fallos.
 * Con VANTARE_AJUSTES_CAPTURAS guarda además una captura de cada una.
 */
export async function checkAjustes(original: Page, base: string) {
  const browser = original.context().browser();
  assert.ok(browser);
  const folder = process.env.VANTARE_AJUSTES_CAPTURAS;
  if (folder) await mkdir(folder, { recursive: true });
  const context = await browser.newContext({ reducedMotion: "reduce" });
  try {
    const page = await context.newPage();
    page.setDefaultTimeout(15000);
    for (const [width, height] of [
      [1440, 900],
      [1280, 720],
      // 1280x900 con zoom 125 %.
      [1024, 720],
    ]) {
      await page.setViewportSize({ width, height });
      await page.goto(`${base}?escena=visual-dark:ajustes-con-diseno`);
      for (const [name, file, row] of paginasDeAjustes) {
        await sectionTab(page, name);
        await page.locator(`.v-ajustes [data-fila="${row}"]`).waitFor();
        await page.evaluate(() => document.fonts.ready);
        for (const scheme of ["light", "dark"]) {
          await page.evaluate((value) => {
            document.documentElement.dataset.scheme = value;
          }, scheme);
          const label = `${name} ${width}x${height} ${scheme}`;
          assert.deepEqual(
            await page.locator(".v-ajustes").evaluate((sheet) => {
              const right = sheet.getBoundingClientRect().right;
              return [...sheet.querySelectorAll<HTMLElement>("*")]
                .filter(
                  (node) =>
                    node.offsetParent &&
                    node.getBoundingClientRect().right > right + 1,
                )
                .map((node) => node.className || node.tagName)
                .slice(0, 3);
            }),
            [],
            `${label}: se sale de lado`,
          );
          assert.deepEqual(await recoloured(page), [], `${label}: botones`);
          const report = await new AxeBuilder({ page })
            .include(".v-shell-main")
            .analyze();
          assert.deepEqual(
            report.violations.map(
              (item) => `${item.id}: ${item.nodes[0]?.target.join(" ")}`,
            ),
            [],
            label,
          );
          if (folder && width !== 1024) {
            // La página entera, aunque haya que desplazarse.
            const tall = await page
              .locator(".v-ajustes")
              .evaluate((sheet) => sheet.getBoundingClientRect().height + 160);
            await page.screenshot({
              path: resolve(
                folder,
                `${file}-${width}x${height}-${scheme === "light" ? "claro" : "oscuro"}.png`,
              ),
            });
            if (tall > height) {
              await page.setViewportSize({
                width,
                height: Math.ceil(tall),
              });
              await page.screenshot({
                path: resolve(
                  folder,
                  `${file}-${width}-entera-${scheme === "light" ? "claro" : "oscuro"}.png`,
                ),
              });
              await page.setViewportSize({ width, height });
            }
          }
        }
      }
    }
  } finally {
    await context.close();
  }
}
