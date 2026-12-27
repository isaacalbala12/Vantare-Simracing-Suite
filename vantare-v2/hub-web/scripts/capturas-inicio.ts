/**
 * Capturas de Inicio en todos sus estados y del armazón con cada sección.
 *   bun scripts/capturas-inicio.ts <carpeta> [--solo=texto] [--url=…]
 * El tamaño 2560×1440 se hace como en Electron: ventana de 1600×900 ampliada.
 */
import { mkdir } from "node:fs/promises";
import { resolve } from "node:path";
import { chromium, type Page } from "playwright-core";
import { homeScenes as homeNames } from "../src/mock/home-scenes.ts";
import { openRoadmap } from "./nav";
import { collectPageFailures } from "./page-failures";
import { homeScenes as homeSteps } from "./visual-diff/home.ts";
import { webQaPreview } from "./web-qa";

const flag = (name: string) =>
  process.argv.find((item) => item.startsWith(`--${name}=`))?.split("=")[1];
const output = resolve(process.argv[2] ?? "test-results/capturas-inicio");
const only = flag("solo") ?? "";
const states = homeNames.map((name) => name.replace(/^inicio-/u, ""));
const sections = [
  "calendar",
  "launcher",
  "studio",
  "strategy",
  "analysis",
  "testing",
  "roadmap",
  "settings",
  "account",
];
/** Lo que se abre desde el armazón. */
const extras: Record<string, (page: Page) => Promise<void>> = {
  buscador: async (page) => {
    await page.keyboard.press("Control+k");
    await page.locator(".v-command-palette").waitFor();
  },
  "menu-perfiles": async (page) => {
    await page.getByRole("button", { name: "Cambiar de perfil" }).click();
    await page.getByRole("menu").waitFor();
  },
  "menu-otra-carrera": async (page) => {
    await page.getByRole("button", { name: "Cambiar de carrera" }).click();
    await page.getByRole("menu").waitFor();
  },
  avisos: async (page) => {
    await page.locator(".v-notification-bell").click();
    await page.getByRole("dialog").waitFor();
  },
  plegado: async (page) => {
    await page.locator('[data-nav="studio"]').click();
    await page.keyboard.press("Control+b");
  },
};
const sizes = [
  { name: "1280x720", width: 1280, height: 720, scale: 1 },
  { name: "1280x800", width: 1280, height: 800, scale: 1 },
  { name: "1440x900", width: 1440, height: 900, scale: 1 },
  { name: "1920x1080", width: 1920, height: 1080, scale: 1 },
  { name: "2560x1440", width: 1600, height: 900, scale: 1.6 },
];
const server = flag("url") ? undefined : await webQaPreview();
const base = flag("url") ?? server?.resolvedUrls?.local[0] ?? "";
const browser = await chromium.launch();
const problems: string[] = [];
interface Job {
  size: (typeof sizes)[number];
  scheme: "dark" | "light";
  state: string;
  section?: string;
  extra?: string;
}
const jobs: Job[] = sizes.flatMap((size) =>
  (["dark", "light"] as const).flatMap((scheme) => [
    ...states.map((state) => ({ size, scheme, state, section: undefined })),
    ...sections.map((section) => ({ size, scheme, state: "carrera", section })),
    ...(size.name === "1440x900" ? Object.keys(extras) : []).map((extra) => ({
      size,
      scheme,
      state: "carrera",
      section: undefined,
      extra,
    })),
  ]),
);
async function shoot({ size, scheme, state, section, extra }: Job) {
  const name = extra
    ? `armazon-${extra}`
    : section
      ? `seccion-${section}`
      : `inicio-${state}`;
  const file = `${size.name}/${scheme === "dark" ? "oscuro" : "claro"}/${name}.png`;
  if (!file.includes(only)) return;
  const context = await browser.newContext({
    viewport: { width: size.width, height: size.height },
    deviceScaleFactor: size.scale,
    timezoneId: "Europe/Madrid",
    locale: "es-ES",
    reducedMotion: "reduce",
  });
  const page = await context.newPage();
  const failures = collectPageFailures(page);
  try {
    await page.goto(`${base}?escena=visual-${scheme}:inicio-${state}`);
    await page.locator('[data-nav="home"]').waitFor();
    await homeSteps[`inicio-${state}`]?.prepare(page);
    if (section === "roadmap") await openRoadmap(page);
    else if (section === "testing")
      await page.locator('[data-menu="testing"]').click();
    else if (section) await page.locator(`[data-nav="${section}"]`).click();
    await page
      .locator(".v-shell-main .v-skeleton")
      .first()
      .waitFor({ state: "detached" })
      .catch(() => undefined);
    await page.evaluate(() => document.fonts.ready.then(() => undefined));
    if (extra) await extras[extra]?.(page);
    await page.clock.runFor(section || extra ? 1500 : 900);
    await page.mouse.move(0, 0);
    if (!extra)
      await page.evaluate(() =>
        (document.activeElement as HTMLElement)?.blur(),
      );
    const overflow = await page.evaluate(() => {
      const main = document.querySelector<HTMLElement>(".v-shell-main");
      const page = main?.querySelector<HTMLElement>(".h-page");
      return main
        ? {
            x: main.scrollWidth - main.clientWidth,
            y: page ? page.scrollHeight - page.clientHeight : 0,
          }
        : { x: 0, y: 0 };
    });
    if (overflow.x > 1 || overflow.y > 1)
      problems.push(`${file}: se sale ${overflow.x}×${overflow.y} px`);
    await mkdir(resolve(output, file, ".."), { recursive: true });
    await page.screenshot({ path: resolve(output, file) });
  } catch (error) {
    problems.push(`${file}: ${String(error).split("\n")[0]}`);
  } finally {
    problems.push(...failures.map((failure) => `${file}: ${failure}`));
    await context.close();
  }
}
const queue = [...jobs];
await Promise.all(
  Array.from({ length: 4 }, async () => {
    for (let job = queue.shift(); job; job = queue.shift()) await shoot(job);
  }),
);
await browser.close();
await new Promise<void>((done) =>
  server ? server.httpServer.close(() => done()) : done(),
);
console.log(problems.length ? problems.join("\n") : "Sin problemas");
if (problems.length) process.exitCode = 1;
