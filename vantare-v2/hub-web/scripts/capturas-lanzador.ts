/**
 * Capturas del Lanzador en sus estados.
 *   bun scripts/capturas-lanzador.ts <carpeta> [--solo=texto]
 * El tamaño 2560×1440 se hace como en Electron: ventana de 1600×900 ampliada.
 */
import { mkdir } from "node:fs/promises";
import { resolve } from "node:path";
import { chromium, type Page } from "playwright-core";
import { openLauncher, sectionTab } from "./nav";
import { collectPageFailures } from "./page-failures";
import { webQaPreview } from "./web-qa";

const only = process.argv.find((a) => a.startsWith("--solo="))?.slice(7) ?? "";
const output = resolve(process.argv[2] ?? "test-results/capturas-lanzador");
const apartado = (name: string) => (page: Page) => sectionTab(page, name);
const states: [string, string, ((page: Page) => Promise<void>)?][] = [
  ["resumen", "launcher-base", apartado("Resumen")],
  ["resumen-falta", "inicio-falta-programa", apartado("Resumen")],
  ["ultimos", "launcher-base", apartado("Últimos arranques")],
  ["ultimos-fallo", "inicio-fallo", apartado("Últimos arranques")],
  ["normal", "inicio-carrera"],
  ["abriendo", "inicio-abriendo"],
  ["pregunta", "inicio-pregunta"],
  ["fallo", "inicio-fallo"],
  ["falta-programa", "inicio-falta-programa"],
  ["sin-perfiles", "inicio-primera"],
  ["importado", "launcher-importado"],
  [
    "editando",
    "launcher-base",
    async (page) => {
      await page.getByRole("button", { name: "Editar perfil" }).click();
      await page.getByRole("textbox", { name: "Nombre" }).waitFor();
    },
  ],
  [
    "aplicaciones",
    "launcher-aplicaciones",
    async (page) => {
      await page.getByRole("tab", { name: "Programas" }).click();
      await page.locator(".v-launcher-table tbody tr").first().waitFor();
    },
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
        timezoneId: "Europe/Madrid",
        locale: "es-ES",
        reducedMotion: "reduce",
      });
      const page = await context.newPage();
      const failures = collectPageFailures(page);
      try {
        await page.clock.install({ time: new Date("2026-10-08T17:35:00Z") });
        await page.goto(`${base}?escena=visual-${scheme}:${scene}`);
        await openLauncher(page);
        await page.locator(".h-head h1").waitFor();
        await page.clock.runFor(1500);
        await act?.(page);
        await page.clock.runFor(900);
        await page.mouse.move(0, 0);
        await page.evaluate(() =>
          (document.activeElement as HTMLElement)?.blur(),
        );
        // Lo que se sale de la ventana o queda cortado por una caja sin scroll.
        const bad = await page.evaluate(() => {
          const main = document.querySelector<HTMLElement>(".v-shell-main");
          const view = main?.querySelector<HTMLElement>(".h-page");
          const list = main?.querySelector<HTMLElement>(".v-launcher-profiles");
          return [
            (main?.scrollWidth ?? 0) - (main?.clientWidth ?? 0),
            view ? view.scrollHeight - view.clientHeight : 0,
            list ? list.scrollHeight - list.clientHeight : 0,
          ];
        });
        if (bad.some((value) => value > 1))
          problems.push(`${file}: se sale ${bad.join(" / ")} px`);
        await mkdir(resolve(output, file, ".."), { recursive: true });
        await page.screenshot({ path: resolve(output, file) });
      } catch (error) {
        problems.push(`${file}: ${String(error).split("\n")[0]}`);
      } finally {
        problems.push(...failures.map((failure) => `${file}: ${failure}`));
        await context.close();
      }
    }
await browser.close();
await new Promise<void>((done) => server.httpServer.close(() => done()));
console.log(problems.length ? problems.join("\n") : "Sin problemas");
if (problems.length) process.exitCode = 1;
