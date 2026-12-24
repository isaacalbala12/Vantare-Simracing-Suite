/**
 * Capturas de Análisis en sus estados.
 *   bun scripts/capturas-analisis.ts <carpeta> [--solo=texto]
 * El tamaño 2560×1440 se hace como en Electron: ventana de 1600×900 ampliada.
 */
import { mkdir } from "node:fs/promises";
import { resolve } from "node:path";
import { chromium, type Page } from "playwright-core";
import { analysisQaNow } from "../src/mock/analysis-scenes.ts";
import { assertFits } from "./analysis-open.ts";
import { toggleTheme } from "./nav.ts";
import { collectPageFailures } from "./page-failures";
import { press, visible } from "./wait-for.ts";
import { webQaPreview } from "./web-qa";

const only = process.argv.find((a) => a.startsWith("--solo="))?.slice(7) ?? "";
const output = resolve(process.argv[2] ?? "test-results/capturas-analisis");
const tab = (page: Page, name: string) =>
  press(page.getByRole("tab", { name, exact: true }));
const list = async (page: Page) => {
  await tab(page, "Grabaciones");
  await visible(page.locator(".h-an-table tbody tr").first());
  await page.waitForTimeout(400);
};
const lap = async (page: Page, side: "A" | "B", n: number) =>
  press(
    page
      .getByRole("button", { name: `Vuelta ${n} como ${side}`, exact: true })
      .first(),
  );
const drawn = (page: Page) => visible(page.locator(".h-an-plot").first());

const states: [string, string, ((page: Page) => Promise<void>)?][] = [
  ["vueltas", "sectors-con", drawn],
  ["vueltas-sin-sectores", "compare", drawn],
  [
    "vueltas-cursor",
    "sectors-con",
    async (page) => {
      await drawn(page);
      const box = await page.locator(".v-an-trace-input").boundingBox();
      if (box)
        await page.mouse.move(box.x + box.width * 0.45, box.y + box.height / 3);
    },
  ],
  [
    "vueltas-zoom",
    "compare",
    async (page) => {
      await drawn(page);
      await press(page.locator(".h-an-changes li button").first());
    },
  ],
  [
    "vueltas-huecos",
    "compare",
    async (page) => {
      await drawn(page);
      await lap(page, "A", 5);
      await visible(page.locator(".v-an-gap-notes"));
    },
  ],
  [
    "vueltas-datos",
    "sectors-con",
    async (page) => {
      await drawn(page);
      await press(page.getByRole("button", { name: "Datos", exact: true }));
      await visible(page.locator(".h-an-dialog .v-an-laps"));
    },
  ],
  [
    "vueltas-menu",
    "sessions",
    async (page) => {
      await drawn(page);
      await press(page.locator(".h-head .v-button").first());
      await visible(page.getByRole("menuitem").first());
    },
  ],
  ["vueltas-incompleta", "lost-both", drawn],
  [
    "vueltas-error",
    "compare-error",
    (page) => visible(page.locator(".v-an-notice").first()),
  ],
  [
    "vueltas-caducada",
    "compare-timeout",
    (page) => visible(page.locator(".v-an-notice").first()),
  ],
  [
    "vueltas-comparando",
    "compare-initial-loading",
    (page) => visible(page.locator(".v-an-notice").first()),
  ],
  [
    "vueltas-leyendo",
    "opening",
    (page) => visible(page.locator(".v-an-notice").first()),
  ],
  [
    "vueltas-no-se-puede-leer",
    "unreadable",
    (page) => visible(page.locator(".v-an-notice").first()),
  ],
  [
    "vueltas-se-esta-grabando",
    "catalog",
    async (page) => {
      await list(page);
      await press(page.getByRole("button", { name: /^Ver / }).first());
      await visible(page.locator(".v-an-notice").first());
    },
  ],
  ["grabaciones", "catalog", list],
  ["grabaciones-con-nombres", "sessions", list],
  ["grabaciones-apagada", "disabled", list],
  ["grabaciones-limite", "status-limit", list],
  [
    "grabaciones-borradas",
    "status-limit",
    async (page) => {
      await list(page);
      await press(page.getByRole("button", { name: "Ver cuáles" }));
    },
  ],
  ["grabaciones-parada", "status-stopped", list],
  ["grabaciones-pendiente", "status-pendingOff", list],
  [
    "grabaciones-carpeta",
    "status-folderUnusable",
    (page) => tab(page, "Grabaciones"),
  ],
  ["vacio", "empty", (page) => visible(page.locator(".v-an-notice").first())],
  [
    "vacio-apagada",
    "disabled-empty",
    (page) => visible(page.locator(".v-an-notice").first()),
  ],
  ["cargando", "loading", (page) => page.waitForTimeout(500)],
  [
    "error-carpeta",
    "catalog-error",
    (page) => visible(page.locator(".h-failure")),
  ],
  [
    "sin-permiso",
    "denied",
    (page) => visible(page.locator(".v-an-notice").first()),
  ],
  [
    "sin-sesion",
    "signin",
    (page) => visible(page.locator(".v-an-notice").first()),
  ],
];
const sizes = [
  { name: "1280x800", width: 1280, height: 800, scale: 1 },
  { name: "1440x900", width: 1440, height: 900, scale: 1 },
  { name: "2560x1440", width: 1600, height: 900, scale: 1.6 },
];
const server = await webQaPreview();
const base = server.resolvedUrls?.local[0] ?? "";
const browser = await chromium.launch();
const problems: string[] = [];
for (const size of sizes)
  for (const scheme of ["dark", "light"])
    for (const [name, scene, act] of states) {
      const file = `${size.name}/${scheme === "dark" ? "oscuro" : "claro"}/${name}.png`;
      if (!file.includes(only)) continue;
      const context = await browser.newContext({
        viewport: { width: size.width, height: size.height },
        deviceScaleFactor: size.scale,
        timezoneId: "UTC",
        locale: "es-ES",
        reducedMotion: "reduce",
      });
      const page = await context.newPage();
      page.setDefaultTimeout(8000);
      const failures = collectPageFailures(page);
      try {
        await page.clock.setFixedTime(analysisQaNow);
        await page.goto(`${base}?escena=analysis-qa-${scene}`);
        await visible(
          page.getByRole("tab", { name: "Grabaciones", exact: true }),
          8000,
        );
        if (scheme === "light") {
          await toggleTheme(page);
          await page.waitForFunction(
            () => document.documentElement.dataset.scheme === "light",
          );
        }
        await act?.(page);
        await page.waitForTimeout(250);
        await mkdir(resolve(output, file, ".."), { recursive: true });
        await page.screenshot({ path: resolve(output, file) });
        await assertFits(page, file);
        const over = await page.evaluate(() => {
          const main = document.querySelector<HTMLElement>(".v-shell-main");
          return main ? main.scrollHeight - main.clientHeight : 0;
        });
        if (over > 1) problems.push(`${file}: se sale ${over} px de alto`);
      } catch (error) {
        problems.push(
          `${file}: ${String(error).split("\n").slice(0, 6).join(" ")}`,
        );
      } finally {
        problems.push(...failures.map((failure) => `${file}: ${failure}`));
        await context.close();
      }
    }
await browser.close();
await new Promise<void>((done) => server.httpServer.close(() => done()));
console.log(problems.length ? problems.join("\n") : "Sin problemas");
if (problems.length) process.exitCode = 1;
