/**
 * Capturas de Studio, lienzo, añadir widget y Taller con sus estados.
 *   bun scripts/capturas-studio.ts <carpeta> [--solo=texto]
 * Falla si alguna pantalla se desliza en horizontal o da errores de página.
 */
import { mkdir } from "node:fs/promises";
import { resolve } from "node:path";
import { chromium, type Page } from "playwright-core";
import { studioText as t } from "../src/renderer/i18n/studio";
import { canvasText } from "../src/renderer/i18n/studio-canvas";
import { workshopText } from "../src/renderer/i18n/workshop";
import { collectPageFailures } from "./page-failures";
import { webQaPreview } from "./web-qa";

const flag = (name: string) =>
  process.argv.find((item) => item.startsWith(`--${name}=`))?.split("=")[1];
const output = resolve(process.argv[2] ?? "test-results/capturas-studio");
const only = flag("solo") ?? "";

const sizes = [
  { name: "1280x800", width: 1280, height: 800, scale: 1 },
  { name: "1440x900", width: 1440, height: 900, scale: 1 },
  { name: "2560x1440", width: 1600, height: 900, scale: 1.6 },
];
const themes = [
  ...sizes.map((size) => ({ size, scheme: "dark" as const })),
  { size: sizes[1], scheme: "light" as const },
];

const add = async (page: Page) => {
  await page.locator("[data-add-widget]").click();
  await page.getByRole("dialog", { name: t.catalog, exact: true }).waitFor();
};
const canvas = async (page: Page) => {
  await page
    .getByRole("button", { name: canvasText.open, exact: true })
    .click();
};
const screens: Record<
  string,
  { mock: string; prepare?: (page: Page) => Promise<void> }
> = {
  studio: { mock: "studio-base" },
  "studio-vacio": { mock: "studio-a-vacio" },
  "studio-bloqueado": { mock: "studio-bloqueado" },
  "studio-free": { mock: "studio-pro-bloqueado" },
  "studio-sin-verificar": { mock: "studio-a-no-verificado" },
  "studio-oculto": { mock: "studio-oculto" },
  "studio-muchos": { mock: "studio-muchos" },
  "studio-error": {
    mock: "studio-a-error",
    prepare: async (page) => {
      await page
        .getByRole("button", { name: t.hideWidget, exact: true })
        .first()
        .click();
      await page.getByRole("alert").waitFor();
    },
  },
  "studio-protegido": { mock: "studio-a-protegido" },
  "studio-ilegible": { mock: "studio-a-ilegible" },
  "studio-conservados": { mock: "studio-conservados" },
  "studio-en-pista": {
    mock: "studio-base",
    prepare: (page) =>
      page.getByRole("tab", { name: t.track, exact: true }).click(),
  },
  "studio-contenido": {
    mock: "studio-base",
    prepare: (page) =>
      page.getByRole("tab", { name: t.content, exact: true }).click(),
  },
  lienzo: { mock: "studio-canvas", prepare: canvas },
  "lienzo-conflicto": {
    mock: "studio-canvas-conflict",
    prepare: async (page) => {
      await canvas(page);
      await page.locator("[data-canvas-move]").first().focus();
      await page.keyboard.press("ArrowRight");
      await page.getByText(canvasText.changed).waitFor();
    },
  },
  "lienzo-solo-lectura": { mock: "studio-canvas-readonly", prepare: canvas },
  "lienzo-sin-monitor": {
    mock: "studio-canvas-monitor-missing",
    prepare: canvas,
  },
  anadir: { mock: "studio-base", prepare: add },
  "anadir-free": { mock: "studio-pro-bloqueado", prepare: add },
  taller: {
    mock: "studio-base",
    prepare: async (page) => {
      const tab = page.getByRole("tab", {
        name: workshopText.title,
        exact: true,
      });
      // A 1280 Studio pliega el menú: hay que abrirlo.
      if (!(await tab.isVisible())) await page.keyboard.press("Control+b");
      await tab.click();
      await page.locator(".v-workshop").waitFor();
    },
  },
};

const server = await webQaPreview();
const base = server.resolvedUrls?.local[0] ?? "";
const browser = await chromium.launch();
const problems: string[] = [];

for (const { size, scheme } of themes)
  for (const [name, screen] of Object.entries(screens)) {
    const file = `${size.name}/${scheme === "dark" ? "oscuro" : "claro"}/${name}.png`;
    if (!file.includes(only)) continue;
    const context = await browser.newContext({
      viewport: { width: size.width, height: size.height },
      deviceScaleFactor: size.scale,
      timezoneId: "Europe/Madrid",
      locale: "es-ES",
      reducedMotion: "reduce",
    });
    const page = await context.newPage();
    page.setDefaultTimeout(6000);
    const failures = collectPageFailures(page);
    try {
      await page.goto(`${base}?escena=visual-${scheme}:${screen.mock}`);
      await page.locator('[data-nav="studio"]').click();
      await page.locator(".v-studio-focus").waitFor();
      await page.waitForTimeout(500);
      await screen.prepare?.(page);
      await page.evaluate(() => document.fonts.ready.then(() => undefined));
      await page.waitForTimeout(500);
      await page.mouse.move(0, 0);
      const overflow = await page.evaluate(() =>
        [
          ".v-shell-main",
          ".v-studio-focus",
          ".v-focus-column",
          ".v-workshop",
        ].flatMap((selector) => {
          const node = document.querySelector<HTMLElement>(selector);
          const extra = node ? node.scrollWidth - node.clientWidth : 0;
          return extra > 1 ? [`${selector} +${extra} px`] : [];
        }),
      );
      if (overflow.length)
        problems.push(`${file}: se sale en horizontal: ${overflow.join(", ")}`);
    } catch (error) {
      problems.push(`${file}: ${String(error).split("\n")[0]}`);
    } finally {
      await mkdir(resolve(output, file, ".."), { recursive: true });
      await page.screenshot({ path: resolve(output, file) });
      problems.push(...failures.map((failure) => `${file}: ${failure}`));
      await context.close();
    }
  }
await browser.close();
await new Promise<void>((done) => server.httpServer.close(() => done()));
console.log(problems.length ? problems.join("\n") : "Sin problemas");
if (problems.length) process.exitCode = 1;
