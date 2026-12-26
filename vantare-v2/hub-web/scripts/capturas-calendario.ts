/**
 * Capturas del Calendario en todos sus estados, con comprobación de letra
 * mínima, horas pisadas y textos cortados.
 *   bun scripts/capturas-calendario.ts <carpeta> [--solo=texto] [--url=…]
 */
import { mkdir } from "node:fs/promises";
import { resolve } from "node:path";
import { chromium, type Page } from "playwright-core";
import { collectPageFailures } from "./page-failures";
import { webQaPreview } from "./web-qa";

const flag = (name: string) =>
  process.argv.find((item) => item.startsWith(`--${name}=`))?.split("=")[1];
const output = resolve(process.argv[2] ?? "test-results/capturas-calendario");
const only = flag("solo") ?? "";
type Step = (page: Page) => Promise<void>;
const click =
  (...names: (string | RegExp)[]): Step =>
  async (page) => {
    for (const name of names)
      await page
        .getByRole("button", { name, exact: typeof name === "string" })
        .first()
        .click();
  };
const tab =
  (name: string, then?: Step): Step =>
  async (page) => {
    await page.getByRole("tab", { name, exact: true }).click();
    await then?.(page);
  };
const span = (name: string): Step => tab("Semana y mes", click(name));
/** Cada estado: la escena del banco y lo que se pulsa después. */
const states: Record<string, { scene?: string; time?: string; step?: Step }> = {
  proximas: {},
  "proximas-otra-salida": {
    step: (page) => page.locator(".v-cal-row .v-cal-hour").nth(8).click(),
  },
  "proximas-semanal": { step: click(/^WEC Weekly/) },
  "proximas-favoritas": { step: click("Favoritas") },
  "proximas-franja": { step: click("Franja") },
  "proximas-menu": { step: click("Horario y horas") },
  "proximas-programado": { step: click(/^Abrir a las /) },
  avisos: { step: click("Configurar avisos") },
  ics: { step: click("Llevar a mi calendario") },
  semana: { step: tab("Semana y mes") },
  dia: { step: span("Día") },
  "semana-favoritas": { step: tab("Semana y mes", click("Favoritas")) },
  "dia-favoritas": { step: tab("Semana y mes", click("Día", "Favoritas")) },
  mes: { step: span("Mes") },
  "mis-carreras": { step: tab("Mis carreras y avisos") },
  eventos: { step: tab("Eventos") },
  serie: { step: click("Ver toda la semana") },
  "sin-serie": { scene: "inicio-sin-serie" },
  "sin-conexion": { scene: "inicio-sin-conexion" },
  caducado: { time: "2026-10-14T09:00:00Z" },
  "en-pista": { scene: "inicio-pista" },
  "sin-acceso": { scene: "inicio-sin-calendario" },
};
const sizes = [
  { name: "1280x800", width: 1280, height: 800, scale: 1 },
  { name: "1440x900", width: 1440, height: 900, scale: 1 },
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
}
const jobs: Job[] = sizes.flatMap((size) =>
  (["dark", "light"] as const).flatMap((scheme) =>
    Object.keys(states).map((state) => ({ size, scheme, state })),
  ),
);
async function shoot({ size, scheme, state }: Job) {
  const { scene = "inicio-carrera", time, step } = states[state] ?? {};
  const file = `${size.name}/${scheme === "dark" ? "oscuro" : "claro"}/${state}.png`;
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
    await page.clock.install({
      time: new Date(time ?? "2026-10-08T17:35:00Z"),
    });
    await page.goto(`${base}?escena=visual-${scheme}:${scene}`);
    await page.locator('[data-nav="home"]').waitFor();
    await page.locator('[data-nav="calendar"]').click();
    await page.locator(".h-page h1, .h-empty").first().waitFor();
    await page.clock.runFor(900);
    await step?.(page);
    await page.evaluate(() => document.fonts.ready.then(() => undefined));
    await page.clock.runFor(900);
    await page.mouse.move(0, 0);
    // Nada por debajo de 11 px a la vista.
    const small = await page.evaluate(() =>
      [
        ...document.querySelectorAll<HTMLElement>(
          ".v-shell-main *, [role=dialog] *",
        ),
      ]
        .filter(
          (node) =>
            node.getClientRects().length > 0 &&
            [...node.childNodes].some(
              (child) => child.nodeType === 3 && child.textContent?.trim(),
            ) &&
            !node.closest(".v-sr-only") &&
            parseFloat(getComputedStyle(node).fontSize) < 11,
        )
        .map((node) => `${node.className}: ${getComputedStyle(node).fontSize}`)
        .slice(0, 4),
    );
    if (small.length)
      problems.push(`${file}: letra pequeña ${small.join("; ")}`);
    // Las horas de una misma línea no se pisan y ningún texto se corta.
    const overlaps = await page.evaluate(() => {
      const found: string[] = [];
      for (const line of document.querySelectorAll(".v-cal-line")) {
        const boxes = [...line.querySelectorAll(".v-cal-hour, time")].map(
          (node) => node.getBoundingClientRect(),
        );
        for (let i = 1; i < boxes.length; i++)
          if ((boxes[i]?.left ?? 0) < (boxes[i - 1]?.right ?? 0) - 0.5)
            found.push(line.textContent ?? "");
      }
      for (const node of document.querySelectorAll<HTMLElement>(
        ".v-cal-when, .v-cal-row, .v-cal-panel, .v-cal-week-row, .v-cal-month-row, .h-head",
      ))
        if (node.scrollWidth > node.clientWidth + 1)
          found.push(`se corta: ${node.className}`);
      return found.slice(0, 4);
    });
    if (overlaps.length)
      problems.push(`${file}: pisado ${overlaps.join(" | ")}`);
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
    if (overflow.x > 1 || (overflow.y > 1 && state !== "serie"))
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
