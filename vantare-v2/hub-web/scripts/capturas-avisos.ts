/**
 * Capturas de los avisos de la barra de título, uno a uno y los dos a la vez.
 *   bun scripts/capturas-avisos.ts <carpeta>
 * 1280×720 es lo mínimo que ve la app: el zoom nunca deja menos (window-zoom).
 */
import assert from "node:assert/strict";
import { mkdir } from "node:fs/promises";
import { resolve } from "node:path";
import { chromium, type Page } from "playwright-core";
import { webQaPreview } from "./web-qa";

const output = resolve(process.argv[2] ?? "test-results/capturas-avisos");
const nav = (page: Page, name: RegExp) =>
  page.getByRole("navigation").getByRole("button", { name }).first().click();
/** Un ajuste que no se guarda, pedido fuera de Ajustes (alejar con Ctrl -). */
async function failSetting(page: Page) {
  await nav(page, /^Inicio/);
  await page.keyboard.press("Control+-");
}
/** Un nombre que no se guarda en Cuenta; el aviso sigue al irse. */
async function failPilot(page: Page) {
  await page.getByRole("button", { name: /Marco Vidal/ }).click();
  await page.getByRole("button", { name: "Cambiar el nombre" }).click();
  await page.getByRole("textbox", { name: "Tu nombre" }).fill("Otro nombre");
  await page.keyboard.press("Enter");
  await page.waitForTimeout(400);
  await nav(page, /^Inicio/);
}
const cases = [
  ["grabacion", "avisos-barra", undefined],
  ["ajustes", "ajustes-error", failSetting],
  ["perfil", "cuenta-error", failPilot],
  ["los-dos", "avisos-barra", failSetting],
] as const;
const server = await webQaPreview();
const base = server.resolvedUrls?.local[0] ?? "";
const browser = await chromium.launch();
try {
  for (const [width, height] of [
    [1440, 900],
    [1280, 720],
  ] as const)
    for (const scheme of ["dark", "light"] as const)
      for (const [name, scene, provoke] of cases) {
        const context = await browser.newContext({
          viewport: { width, height },
          colorScheme: scheme,
          locale: "es-ES",
          reducedMotion: "reduce",
        });
        const page = await context.newPage();
        await page.goto(`${base}?escena=visual-${scheme}:${scene}`);
        await page.locator(".v-titlebar").waitFor();
        await provoke?.(page);
        const notice = page.locator(".v-titlebar-notice > .v-callout").first();
        await notice.waitFor({ timeout: 8000 }).catch(async (error) => {
          await page.screenshot({ path: resolve("test-results/fallo.png") });
          throw error;
        });
        await page.waitForTimeout(600);
        const count = await page
          .locator(".v-titlebar-notice > .v-callout")
          .count();
        assert.equal(count, name === "los-dos" ? 2 : 1, name);
        // Se ve uno solo y su título entero.
        const shown = await page
          .locator(".v-titlebar-notice .v-callout")
          .evaluateAll((nodes) =>
            nodes
              .filter((node) => node.getClientRects().length)
              .map((node) => {
                const title = node.querySelector("strong") as HTMLElement;
                return title.scrollHeight <= title.clientHeight + 1;
              }),
          );
        assert.deepEqual(shown, [true], `${width} ${name}`);
        const file = `${width}x${height}-${scheme === "dark" ? "oscuro" : "claro"}-${name}.png`;
        await mkdir(output, { recursive: true });
        await page.screenshot({ path: resolve(output, file) });
        console.log(file);
        await context.close();
      }
} finally {
  await browser.close();
  await server.close();
}
