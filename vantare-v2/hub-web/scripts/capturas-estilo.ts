/**
 * Capturas de Inicio, Lanzador y Calendario con el estilo nuevo, con y sin fotos.
 *   bun scripts/capturas-estilo.ts <carpeta> [--solo=texto] [--maqueta=carpeta]
 * Las fotos son dibujos generados aquí: nunca fotos reales. Con `--maqueta`
 * monta además `comparar.png` con la maqueta al lado.
 */
import { mkdir, readFile, writeFile } from "node:fs/promises";
import { resolve } from "node:path";
import { type Browser, chromium, type Page } from "playwright-core";
import { collectPageFailures } from "./page-failures";
import { webQaPreview } from "./web-qa";

const flag = (name: string) =>
  process.argv.find((item) => item.startsWith(`--${name}=`))?.split("=")[1];
const output = resolve(process.argv[2] ?? "test-results/capturas-estilo");
const only = flag("solo") ?? "";

/** Un «coche» de juguete sobre un degradado: distinto en cada número. */
function drawing(n: number) {
  const hue = (n * 67) % 360;
  return `<svg xmlns="http://www.w3.org/2000/svg" width="1600" height="900" viewBox="0 0 1600 900">
<defs><linearGradient id="g" x1="0" y1="0" x2="1" y2="1"><stop offset="0" stop-color="hsl(${hue} 45% 62%)"/><stop offset="1" stop-color="hsl(${(hue + 60) % 360} 40% 26%)"/></linearGradient></defs>
<rect width="1600" height="900" fill="url(#g)"/>
<path d="M0 640 1600 470V900H0Z" fill="#3b3f44"/>
<path d="M260 640q40-110 220-130l180-110q120-40 250 0l170 110q230 20 280 130v70H260Z" fill="hsl(${(hue + 180) % 360} 70% 52%)"/>
<path d="M690 430q90-22 180 0l110 74H560Z" fill="#1d2025"/>
<g fill="#14161a"><circle cx="470" cy="700" r="92"/><circle cx="1140" cy="700" r="92"/></g>
<g fill="#aab0b8"><circle cx="470" cy="700" r="38"/><circle cx="1140" cy="700" r="38"/></g>
</svg>`;
}
const count = 9;
async function drawings(browser: Browser) {
  const page = await browser.newPage({
    viewport: { width: 1600, height: 900 },
  });
  const images: Buffer[] = [];
  for (let n = 0; n < count; n++) {
    await page.setContent(`<body style="margin:0">${drawing(n)}</body>`);
    images.push(await page.screenshot());
  }
  await page.close();
  return images;
}
/** El puente de fotos, con un reparto estable por nombre. */
function installPhotos(total: number) {
  const pick = (key: string) =>
    [...key].reduce((sum, letter) => sum + letter.charCodeAt(0), 0) % total;
  const local = (value: unknown) =>
    String(value).replace(/^app:\/\/hub\/foto\/(\d+).*$/u, "/__foto/$1");
  const set = Element.prototype.setAttribute;
  Element.prototype.setAttribute = function (name, value) {
    set.call(this, name, name === "src" ? local(value) : value);
  };
  const src = Object.getOwnPropertyDescriptor(
    HTMLImageElement.prototype,
    "src",
  );
  Object.defineProperty(HTMLImageElement.prototype, "src", {
    ...src,
    set(value) {
      src?.set?.call(this, local(value));
    },
  });
  Object.assign(window, {
    fakePhotos: async (request: { op: string; key?: string }) =>
      request.op === "show"
        ? { id: String(pick(request.key ?? "")), choice: "auto" }
        : request.op === "list"
          ? {
              state: "ready",
              folder: "lmu",
              photos: Array.from({ length: total }, (_, i) => String(i)),
            }
          : {},
  });
}

const sizes = [
  { name: "1280x800", width: 1280, height: 800, scale: 1 },
  { name: "1440x900", width: 1440, height: 900, scale: 1 },
  { name: "2560x1440", width: 1600, height: 900, scale: 1.6 },
];
const themes = [
  ...sizes.map((size) => ({ size, scheme: "dark" as const })),
  { size: sizes[1], scheme: "light" as const },
];
const states = [
  "carrera",
  "sin-serie",
  "sin-conexion",
  "abriendo",
  "pregunta",
  "fallo",
  "falta-programa",
  "pendientes",
  "abierto",
  "pista",
  "primera",
  "sin-calendario",
];
const tab = (page: Page, name: string) =>
  page.getByRole("tab", { name, exact: true }).click();
const section = (page: Page, id: string) =>
  page.locator(`[data-nav="${id}"]`).click();
const screens: Record<string, (page: Page) => Promise<void>> = {
  inicio: async () => undefined,
  "inicio-proximas": async (page) => {
    await page.locator('[data-menu="upcoming"]').click();
    await page.locator(".v-flyout").waitFor();
  },
  "inicio-menu": async (page) => {
    await page.getByRole("button", { name: "Más sobre esta carrera" }).click();
    await page.getByRole("menu").waitFor();
  },
  "lanzador-resumen": (page) => section(page, "launcher"),
  "lanzador-perfiles": async (page) => {
    await section(page, "launcher");
    await tab(page, "Perfiles");
  },
  "lanzador-perfil": async (page) => {
    await section(page, "launcher");
    await tab(page, "Perfiles");
    await page.locator(".v-flyout").waitFor();
    await page.keyboard.press("Escape");
  },
  "lanzador-programas": async (page) => {
    await section(page, "launcher");
    await tab(page, "Programas");
  },
  "lanzador-arranques": async (page) => {
    await section(page, "launcher");
    await tab(page, "Últimos arranques");
  },
  calendario: (page) => section(page, "calendar"),
};

interface Job {
  theme: (typeof themes)[number];
  photos: boolean;
  state: string;
  screen: string;
}
const jobs: Job[] = [
  ...themes.flatMap((theme) =>
    [true, false].flatMap((photos) =>
      Object.keys(screens).map((screen) => ({
        theme,
        photos,
        state: "carrera",
        screen,
      })),
    ),
  ),
  ...[themes[0], themes[1]].flatMap((theme) =>
    [true, false].flatMap((photos) =>
      states
        .slice(1)
        .map((state) => ({ theme, photos, state, screen: "inicio" })),
    ),
  ),
];

const server = await webQaPreview();
const base = server.resolvedUrls?.local[0] ?? "";
const browser = await chromium.launch();
const images = await drawings(browser);
const problems: string[] = [];

async function shoot({ theme, photos, state, screen }: Job) {
  const { size, scheme } = theme;
  const name = state === "carrera" ? screen : `inicio-${state}`;
  const file = `${size.name}/${scheme === "dark" ? "oscuro" : "claro"}/${photos ? "fotos" : "sin-fotos"}/${name}.png`;
  if (!file.includes(only)) return;
  const context = await browser.newContext({
    viewport: { width: size.width, height: size.height },
    deviceScaleFactor: size.scale,
    timezoneId: "Europe/Madrid",
    locale: "es-ES",
    reducedMotion: "reduce",
  });
  if (photos) {
    await context.addInitScript(installPhotos, count);
    await context.route("**/__foto/*", (route) =>
      route.fulfill({
        contentType: "image/png",
        body: images[Number(route.request().url().split("/").pop())],
      }),
    );
  }
  const page = await context.newPage();
  const failures = collectPageFailures(page);
  try {
    await page.clock.install({ time: new Date("2026-10-08T17:35:00Z") });
    await page.goto(`${base}?escena=visual-${scheme}:inicio-${state}`);
    await page.locator('[data-nav="home"]').waitFor();
    // El puente se pone con la app ya conectada al anfitrión de prueba.
    if (photos)
      await page.evaluate(() =>
        Object.assign(window, {
          vantare: {
            photos: (window as unknown as { fakePhotos: unknown }).fakePhotos,
          },
        }),
      );
    await page.locator('[data-nav="home"]').click();
    await page.locator(".h-head h1").waitFor();
    await page.clock.runFor(600);
    await screens[screen]?.(page);
    await page
      .locator(".v-shell-main .v-skeleton, .v-shell-main .h-loading")
      .first()
      .waitFor({ state: "detached" })
      .catch(() => undefined);
    await page.evaluate(() => document.fonts.ready.then(() => undefined));
    await page.clock.runFor(900);
    await page.mouse.move(0, 0);
    if (
      !["inicio-menu", "inicio-proximas", "lanzador-perfiles"].includes(screen)
    )
      await page.evaluate(() =>
        (document.activeElement as HTMLElement)?.blur(),
      );
    if (photos)
      await page.evaluate(() =>
        Promise.all(
          [...document.images].map((image) => {
            image.loading = "eager";
            return image.decode().catch(() => undefined);
          }),
        ),
      );
    const overflow = await page.evaluate(() => {
      const main = document.querySelector<HTMLElement>(".v-shell-main");
      const inner = main?.querySelector<HTMLElement>(".h-page");
      return {
        x: main ? main.scrollWidth - main.clientWidth : 0,
        y: inner ? inner.scrollHeight - inner.clientHeight : 0,
      };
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
  Array.from({ length: 3 }, async () => {
    for (let job = queue.shift(); job; job = queue.shift()) await shoot(job);
  }),
);

const mock = flag("maqueta");
if (mock) {
  const data = async (path: string) =>
    `data:image/png;base64,${(await readFile(path)).toString("base64")}`;
  const rows = await Promise.all(
    [
      ["v2-inicio.png", "inicio"],
      ["v2-panel.png", "inicio-proximas"],
      ["v2-lanzador.png", "lanzador-resumen"],
      ["v2-calendario.png", "calendario"],
    ].map(
      async ([left, right]) =>
        `<div><img src="${await data(resolve(mock, left))}"><img src="${await data(resolve(output, `1440x900/oscuro/fotos/${right}.png`))}"></div>`,
    ),
  );
  const html = `<style>body{margin:0;background:#3a3c3f}div{display:flex;gap:12px;padding:6px}img{width:1440px;height:900px}</style>${rows.join("")}`;
  const page = await browser.newPage({
    viewport: { width: 2904, height: 912 * rows.length },
  });
  await page.setContent(html);
  await writeFile(resolve(output, "comparar.png"), await page.screenshot());
  await page.close();
}
await browser.close();
await new Promise<void>((done) => server.httpServer.close(() => done()));
console.log(problems.length ? problems.join("\n") : "Sin problemas");
if (problems.length) process.exitCode = 1;
