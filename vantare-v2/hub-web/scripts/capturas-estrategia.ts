/**
 * Capturas de Estrategia en todos sus estados, a tres tamaños y en oscuro y claro.
 *   bun scripts/capturas-estrategia.ts <carpeta> [--solo=texto] [--url=…]
 * 2560×1440 se hace como en Electron: ventana de 1600×900 ampliada.
 */
import { mkdir } from "node:fs/promises";
import { resolve } from "node:path";
import { chromium, type Page } from "playwright-core";
import type { HostToUi, UiToHost } from "../src/contract/generated/contract";
import { collectPageFailures } from "./page-failures";
import { webQaPreview } from "./web-qa";

const flag = (name: string) =>
  process.argv.find((item) => item.startsWith(`--${name}=`))?.split("=")[1];
const output = resolve(process.argv[2] ?? "test-results/capturas-estrategia");
const only = flag("solo") ?? "";
const sizes = [
  { name: "1280x720", width: 1280, height: 720, scale: 1 },
  { name: "1280x800", width: 1280, height: 800, scale: 1 },
  { name: "1440x900", width: 1440, height: 900, scale: 1 },
  { name: "2560x1440", width: 1600, height: 900, scale: 1.6 },
];

const click = (page: Page, name: string) =>
  page.getByRole("button", { name, exact: true }).click();
const tab = (page: Page, name: string) =>
  page.getByRole("tab", { name, exact: true }).click();
const heading = (page: Page, name: string | RegExp) =>
  page.getByRole("heading", { name }).waitFor();

// la comparación ya contestada, con el titular que la resume
const compare = (title: RegExp) => async (page: Page) => {
  await click(page, "Comparar planes");
  await heading(page, title);
};

// escena del mock y lo que hay que pulsar para llegar al estado
const states: Record<string, [string, ((page: Page) => Promise<void>)?]> = {
  "plan-calculado": ["plannedFuji"],
  "plan-aceptado": ["acceptedFuji"],
  // sin «Llego o no llego» en ningún diseño (se quita de la respuesta)
  "plan-aceptado-sin-overlay": ["acceptedFuji"],
  "plan-desactualizado": ["acceptedFujiStale"],
  "plan-no-llega": ["acceptedFujiUnreachable"],
  "plan-distinto": ["acceptedFujiNew"],
  "plan-parcial": ["plannedFujiPartial"],
  "plan-sin-calcular": ["ready"],
  "comparar-tu-plan-gana": ["plannedFuji", compare(/Tu plan es/)],
  "comparar-ganas": ["plannedFujiCompareFaster", compare(/ganas/)],
  "comparar-sin-garantia": [
    "plannedFujiCompareUnproven",
    compare(/Tu plan es/),
  ],
  "comparar-reglas": ["plannedFujiCompareRules", compare(/No hay otro plan/)],
  "comparar-calculando": ["plannedFujiCompareHold", compare(/Comparando/)],
  "comparar-fallo": ["plannedFujiCompareFail", compare(/No se pudo comparar/)],
  "comparar-usado": [
    "plannedFuji",
    async (page) => {
      await compare(/Tu plan es/)(page);
      await click(page, "Cambiar a 6 paradas");
      await heading(page, /Seis paradas/);
    },
  ],
  "plan-calculando": [
    "calculatingHold",
    async (page) => {
      await click(page, "Calcular plan");
    },
  ],
  "plan-modificado": [
    "plannedFuji",
    async (page) => {
      await page.locator(".strategy-pick").nth(1).click();
      await click(page, "+ 1 vuelta");
      await heading(page, "Plan modificado");
    },
  ],
  "plan-fijado": [
    "plannedFuji",
    async (page) => {
      await page.locator(".strategy-pick").nth(1).click();
      await page
        .getByRole("group", {
          name: "Combustible de la parada 2: cómo se decide",
        })
        .getByText("A mano")
        .click();
    },
  ],
  "menu-estrategias": [
    "acceptedFujiList",
    async (page) => {
      await page.locator(".strategy-menu-name").click();
      await page.getByRole("menu").waitFor();
    },
  ],
  datos: ["plannedFuji", (page) => tab(page, "Datos")],
  "datos-editando": [
    "plannedFuji",
    async (page) => {
      await tab(page, "Datos");
      await page.getByRole("textbox", { name: "Consumo por vuelta" }).fill("2");
    },
  ],
  "datos-con-errores": [
    "plannedFuji",
    async (page) => {
      await tab(page, "Datos");
      await page.getByRole("textbox", { name: "Depósito" }).fill("");
      await click(page, "Confirmar datos");
    },
  ],
  "asistente-carrera": [
    "ready",
    async (page) => {
      await page.locator(".strategy-menu-name").click();
      await page.getByRole("menuitem", { name: "Nueva estrategia" }).click();
      await click(page, "Continuar");
    },
  ],
  "asistente-reglas": [
    "empty",
    async (page) => {
      await click(page, "Nueva estrategia");
      await click(page, "Continuar");
      await page
        .getByRole("combobox", { name: "Circuito" })
        .selectOption("Fuji Speedway");
      await page
        .getByRole("textbox", { name: "Clase o coche" })
        .fill("Hypercar");
      await click(page, "Continuar");
    },
  ],
  vacio: ["empty"],
  protegido: ["protected"],
  danado: ["recovered"],
  importado: ["importedLegacy"],
  "plan-aceptado-recien": [
    "plannedFuji",
    async (page) => {
      await click(page, "Aceptar propuesta");
      await heading(page, /vueltas\.$/);
    },
  ],
};

await mkdir(output, { recursive: true });
const server = flag("url") ? undefined : await webQaPreview();
const base = flag("url") ?? server?.resolvedUrls?.local[0] ?? "";
const browser = await chromium.launch();
const problems: string[] = [];

async function shoot(
  size: (typeof sizes)[number],
  scheme: "dark" | "light",
  state: string,
) {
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
  page.setDefaultTimeout(15000);
  const failures = collectPageFailures(page);
  await page.addInitScript(
    ({ scheme, noOverlay }) => {
      const post = MessagePort.prototype.postMessage;
      MessagePort.prototype.postMessage = function (
        message: HostToUi | UiToHost,
        transfer?: StructuredSerializeOptions | Transferable[],
      ) {
        if (message?.kind === "hello" && "theme" in message)
          message = { ...message, theme: { ...message.theme, scheme } };
        if (
          message?.kind === "response" &&
          message.result.method === "settings.get"
        )
          message.result.value.appearance.scheme = scheme;
        if (
          noOverlay &&
          message?.kind === "response" &&
          message.result.method === "studio.get"
        )
          message.result.value.instances =
            message.result.value.instances.filter(
              (item) => item.kind !== "fuel-strategy",
            );
        Reflect.apply(post, this, [message, transfer]);
      };
    },
    { scheme, noOverlay: state.endsWith("sin-overlay") },
  );
  try {
    const [scene, act] = states[state];
    await page.goto(`${base}?escena=strategy-${scene}`);
    await page.locator('[data-nav="strategy"]').click();
    await page.locator(".strategy-screen h1").first().waitFor();
    await act?.(page);
    await page.evaluate(() => document.fonts.ready.then(() => undefined));
    await page.mouse.move(0, 0);
    await page.waitForTimeout(250);
    await page.screenshot({ path: resolve(output, file) });
    // lo que se desliza o se corta, para mirarlo
    const over = await page.evaluate(() =>
      [".strategy-screen", ".strategy-table-card", ".strategy-panel"].flatMap(
        (selector) => {
          const node = document.querySelector<HTMLElement>(selector);
          if (!node) return [];
          const y = node.scrollHeight - node.clientHeight;
          const x = node.scrollWidth - node.clientWidth;
          return y > 1 || x > 1 ? [`${selector} y=${y} x=${x}`] : [];
        },
      ),
    );
    if (over.length) console.log(file, over.join("; "));
  } catch (error) {
    problems.push(`${file}: ${String(error).split("\n")[0]}`);
  }
  problems.push(...failures.map((failure) => `${file}: ${failure}`));
  await context.close();
}

for (const size of sizes) {
  for (const scheme of ["dark", "light"] as const) {
    await mkdir(
      resolve(output, size.name, scheme === "dark" ? "oscuro" : "claro"),
      { recursive: true },
    );
    await Promise.all(
      Object.keys(states).map((state) => shoot(size, scheme, state)),
    );
  }
}
await browser.close();
server?.httpServer.close();
console.log(problems.length ? problems.join("\n") : "Sin problemas");
