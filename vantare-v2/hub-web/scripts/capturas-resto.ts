/**
 * Capturas de Ajustes, Cuenta, Avisos, buscador, ventanas, Pruebas y novedades,
 * Primera vez, Estrategia y Análisis.
 *   bun scripts/capturas-resto.ts <carpeta> [--solo=texto]
 * Oscuro a 1280×800 y 1440×900; claro a 1440×900.
 */
import { mkdir } from "node:fs/promises";
import { resolve } from "node:path";
import { chromium, type Page } from "playwright-core";
import { openLauncher, openRoadmap, sectionTab } from "./nav";
import { collectPageFailures } from "./page-failures";
import { webQaPreview } from "./web-qa";

type Act = (page: Page) => Promise<unknown>;
const only = process.argv.find((a) => a.startsWith("--solo="))?.slice(7) ?? "";
const output = resolve(process.argv[2] ?? "test-results/capturas-resto");

const tab = (name: string) => (page: Page) => sectionTab(page, name);
const account: Act = (page) =>
  page.locator(".v-sidebar-account, .v-account-link").first().click();
const strategy: Act = (page) => page.locator('[data-nav="strategy"]').click();
const analysis: Act = (page) => page.locator(".h-an-laps").waitFor();
const testing =
  (name?: string): Act =>
  async (page) => {
    await page.locator('[data-nav="home"]').click();
    await page.locator('[data-menu="testing"]').click();
    if (name) await sectionTab(page, name);
  };
const bell: Act = (page) => page.locator(".v-notification-bell").click();

/** Pulsa «Empezar» y «Continuar» hasta el paso pedido. */
const steps =
  (count: number): Act =>
  async (page) => {
    for (let step = 0; step < count; step++) {
      await page.getByRole("button", { name: /^(Empezar|Continuar)/u }).click();
      await page.clock.runFor(900);
    }
  };

const states: [string, string, Act?][] = [
  ["ajustes-general", "ajustes-con-diseno", tab("General")],
  ["ajustes-apariencia", "ajustes-con-diseno", tab("Apariencia")],
  ["ajustes-rendimiento", "ajustes-con-diseno", tab("Rendimiento en pista")],
  ["ajustes-atajos", "ajustes-con-diseno", tab("Atajos")],
  ["ajustes-actualizaciones", "ajustes-con-diseno", tab("Actualizaciones")],
  [
    "ajustes-actualizacion-lista",
    "actualizacion-lista",
    tab("Actualizaciones"),
  ],
  [
    "ajustes-actualizacion-error",
    "actualizacion-error",
    tab("Actualizaciones"),
  ],
  ["ajustes-privacidad", "ajustes-con-diseno", tab("Privacidad")],
  ["puerta-datos-de-uso", "privacidad-uso"],
  ["ajustes-diagnostico", "diagnostico-observado", tab("Diagnóstico")],
  ["ajustes-cuenta", "ajustes-con-diseno", tab("Cuenta")],
  ["ajustes-protegidos", "ajustes-protegidos", tab("General")],
  ["cuenta-base", "cuenta-base", account],
  ["cuenta-founders", "cuenta-founders", account],
  ["cuenta-tester", "cuenta-tester", account],
  ["cuenta-sesion", "cuenta-sesion", account],
  ["cuenta-desconectada", "cuenta-desconectada", account],
  ["cuenta-error", "cuenta-error", account],
  ["cuenta-limite", "cuenta-limite-dispositivos", account],
  ["puerta-acceso", "acceso-sin-servicios"],
  ["avisos-panel", "notificaciones-base", bell],
  [
    "avisos-todos",
    "notificaciones-base",
    async (page) => {
      await page.keyboard.press("Control+k");
      await page.locator("[data-command-palette]").fill("Avisos");
      await page.keyboard.press("Enter");
    },
  ],
  ["estrategia", "strategy-base", strategy],
  ["analisis-vueltas", "analysis-qa-sessions", analysis],
  [
    "analisis-datos",
    "analysis-qa-sessions",
    async (page) => {
      await analysis(page);
      await page
        .getByRole("button", { name: "Ver datos", exact: true })
        .click();
    },
  ],
  ["analisis-bloqueada", "analysis-qa-locked"],
  ["analisis-ilegible", "analysis-qa-unreadable"],
  ["analisis-abriendo", "analysis-qa-opening"],
  ["buscador", "inicio-carrera", (page) => page.keyboard.press("Control+k")],
  [
    "ventana-eliminar",
    "launcher-removal-finished",
    async (page) => {
      await openLauncher(page);
      await page.getByRole("button", { name: /^Más acciones/ }).click();
      await page.getByRole("menuitem", { name: "Eliminar" }).click();
    },
  ],
  [
    "ventana-descartar",
    "launcher-base",
    async (page) => {
      await openLauncher(page);
      await page.getByRole("button", { name: "Editar perfil" }).click();
      await page.getByRole("textbox", { name: "Nombre" }).fill("Otro nombre");
      await page.getByRole("button", { name: "Volver" }).click();
    },
  ],
  ["pruebas-resumen", "testing-tester-reference", testing()],
  [
    "pruebas-cuestionarios",
    "testing-tester-reference",
    testing("Cuestionarios"),
  ],
  ["pruebas-informes", "testing-tester-reference", testing("Informes")],
  [
    "pruebas-comunidad",
    "testing-tester-community-reference",
    testing("Comunidad"),
  ],
  ["pruebas-sin-acceso", "testing-reference", testing()],
  ["hoja-de-ruta", "roadmap-base", openRoadmap],
  ["primera-bienvenida", "onboarding-0"],
  ["primera-simulador", "onboarding-0", steps(1)],
  ["primera-como-corres", "onboarding-0", steps(2)],
  ["primera-paso-privacidad", "onboarding-6"],
  ["primera-fin", "onboarding-7"],
  ["primera-cuenta", "onboarding-cuenta-tester"],
  ["primera-correo", "onboarding-correo-con-permiso"],
];
const sizes = [
  { name: "1280x800", width: 1280, height: 800, schemes: ["dark"] },
  { name: "1440x900", width: 1440, height: 900, schemes: ["dark", "light"] },
];
const server = await webQaPreview();
const base = server.resolvedUrls?.local[0] ?? "";
const browser = await chromium.launch();
const problems: string[] = [];
for (const size of sizes)
  for (const scheme of size.schemes)
    for (const [name, scene, act] of states) {
      const file = `${size.name}/${scheme === "dark" ? "oscuro" : "claro"}/${name}.png`;
      if (!file.includes(only)) continue;
      const context = await browser.newContext({
        viewport: { width: size.width, height: size.height },
        timezoneId: "Europe/Madrid",
        locale: "es-ES",
        reducedMotion: "reduce",
      });
      const page = await context.newPage();
      const failures = collectPageFailures(page);
      page.setDefaultTimeout(8000);
      try {
        await page.clock.install({ time: new Date("2026-10-08T17:35:00Z") });
        // Las puertas y la primera vez no salen con el prefijo de las visuales.
        const bare = /^(primera|puerta|analisis)-/u.test(name);
        if (bare) await page.emulateMedia({ colorScheme: scheme as "dark" });
        await page.goto(
          `${base}?escena=${bare ? "" : `visual-${scheme}:`}${scene}`,
        );
        await page.locator("h1, h2").first().waitFor();
        await page.clock.runFor(1500);
        await act?.(page);
        await page.clock.runFor(1200);
        await page.mouse.move(0, 0);
      } catch (error) {
        problems.push(`${file}: ${String(error).split("\n")[0]}`);
      }
      // Aun con un paso fallido, la imagen dice dónde se quedó.
      await mkdir(resolve(output, file, ".."), { recursive: true });
      await page.screenshot({ path: resolve(output, file) });
      problems.push(...failures.map((failure) => `${file}: ${failure}`));
      await context.close();
    }
await browser.close();
await new Promise<void>((done) => server.httpServer.close(() => done()));
console.log(problems.length ? problems.join("\n") : "Sin problemas");
if (problems.length) process.exitCode = 1;
