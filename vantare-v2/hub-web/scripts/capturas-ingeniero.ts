/**
 * Capturas y repaso de la pantalla del Ingeniero y de sus créditos.
 *   bun scripts/capturas-ingeniero.ts <carpeta> [casos separados por coma]
 */
import assert from "node:assert/strict";
import { mkdir } from "node:fs/promises";
import { resolve } from "node:path";
import { chromium, type Page } from "playwright-core";
import AxeBuilder from "./axe.ts";
import { sectionTab } from "./nav.ts";
import { webQaPreview } from "./web-qa";

const output = resolve(process.argv[2] ?? "test-results/capturas-ingeniero");
const only = process.argv[3]?.split(",");
const nav = (page: Page, name: RegExp) =>
  page.getByRole("navigation").getByRole("button", { name }).first().click();
const cases = [
  ["apagado", "ingeniero-apagadovoz", undefined],
  ["apagado-sin-voz", "ingeniero-apagado", undefined],
  [
    "recien-encendido",
    "ingeniero-apagadovoz",
    (page: Page) =>
      page.getByRole("button", { name: "Encender el Ingeniero" }).click(),
  ],
  ["encendido-normal", "ingeniero-encendido", undefined],
  ["encendido-poco", "ingeniero-poco", undefined],
  ["volumen-cero", "ingeniero-volumencero", undefined],
  ["sin-voz-italiano", "ingeniero-sinvoz", undefined],
  ["sin-voz", "ingeniero-soloescrito", undefined],
  ["callado", "ingeniero-callado", undefined],
  ["tecla-ocupada", "ingeniero-teclaocupada", undefined],
  ["ajustes-ilegibles", "ingeniero-roto", undefined],
  ["primera-vez", "ingeniero-primera", undefined],
] as const;

/** Nada se corta, se sale de lado ni pide barra, y axe no encuentra fallos. */
async function review(page: Page, root: string, label: string) {
  assert.deepEqual(
    await page.evaluate(() => {
      const wide = document.documentElement.scrollWidth - innerWidth;
      const cut = [...document.querySelectorAll<HTMLElement>(".h-eng *")]
        .filter(
          (node) =>
            node.offsetParent &&
            !node.closest(".v-sr-only") &&
            getComputedStyle(node).overflowX !== "visible" &&
            node.scrollWidth > node.clientWidth + 1,
        )
        .map((node) => node.className);
      return { wide: Math.max(0, wide), cut };
    }),
    { wide: 0, cut: [] },
    `${label}: ancho`,
  );
  // La pantalla del Ingeniero cabe entera también a 1280×720.
  if (root === ".h-eng")
    assert.equal(
      await page
        .locator(".v-shell-main")
        .evaluate((main) => Math.max(0, main.scrollHeight - main.clientHeight)),
      0,
      `${label}: alto`,
    );
  const report = await new AxeBuilder({ page }).include(root).analyze();
  assert.deepEqual(
    report.violations.map((item) => `${item.id} ${item.nodes[0]?.target}`),
    [],
    `${label}: axe`,
  );
}

const server = await webQaPreview();
const base = server.resolvedUrls?.local[0] ?? "";
const browser = await chromium.launch();
try {
  await mkdir(output, { recursive: true });
  for (const [width, height] of [
    [1440, 900],
    [1280, 720],
  ] as const)
    for (const scheme of ["dark", "light"] as const) {
      const context = await browser.newContext({
        viewport: { width, height },
        colorScheme: scheme,
        locale: "es-ES",
        reducedMotion: "reduce",
      });
      const page = await context.newPage();
      page.setDefaultTimeout(15000);
      const shot = async (name: string, root: string) => {
        await page.evaluate(() => document.fonts.ready);
        await page.waitForTimeout(400);
        const file = `${width}x${height}-${scheme === "dark" ? "oscuro" : "claro"}-${name}.png`;
        await review(page, root, file);
        await page.screenshot({ path: resolve(output, file) });
        console.log(file);
      };
      const heights = new Set<number>();
      for (const [name, scene, act] of cases) {
        if (only && !only.includes(name)) continue;
        await page.goto(`${base}?escena=visual-${scheme}:${scene}`);
        await nav(page, /^Ingeniero/);
        await page.locator(".h-eng-big").waitFor();
        await act?.(page);
        const row = page.locator('[data-fila="chatter"]');
        if (await row.count()) {
          const [height, lines] = await row.evaluate((node) => {
            const text = node.querySelector(".h-eng-levels") as HTMLElement;
            return [
              node.getBoundingClientRect().height,
              text.offsetHeight /
                Number.parseFloat(getComputedStyle(text).lineHeight),
            ];
          });
          assert.equal(Math.round(lines), 1, `${name} ${width}: una línea`);
          heights.add(height);
        }
        await shot(name, ".h-eng");
      }
      assert.ok(heights.size <= 1, `la fila cambia de alto: ${[...heights]}`);
      if (only && !only.includes("creditos")) {
        await context.close();
        continue;
      }
      await page.goto(`${base}?escena=visual-${scheme}:ajustes-con-diseno`);
      await sectionTab(page, "Versión y ayuda");
      await page.locator('[data-fila="creditos"]').scrollIntoViewIfNeeded();
      await shot("creditos", ".v-ajustes");
      await context.close();
    }
} finally {
  await browser.close();
  await server.close();
}
