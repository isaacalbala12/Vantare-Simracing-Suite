/**
 * Capturas de la pieza Foto en sus estados, en Electron y sin ventana visible,
 * con fotos fabricadas aquí. Antes: `bun run build` (usa su preload).
 *   bun scripts/capturas-fotos.ts <carpeta>
 */
import { mkdir, mkdtemp, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import tailwindcss from "@tailwindcss/vite";
import { _electron, chromium } from "playwright-core";
import { build } from "vite";

const output = resolve(process.argv[2] ?? "test-results/capturas-fotos");
const work = await mkdtemp(join(tmpdir(), "muestra-fotos-"));
const web = join(work, "web");
const shots = join(work, "LMU", "UserData", "ScreenShots");
const other = join(work, "otra");
for (const folder of [output, shots, other])
  await mkdir(folder, { recursive: true });

/** Dibujos con forma de captura: nada de fotos reales. */
async function fabricate() {
  const browser = await chromium.launch();
  const page = await browser.newPage();
  const files: [string, string, number, number, number][] = [
    ["uno.png", "image/png", 3840, 2160, 20],
    ["dos.jpg", "image/jpeg", 7680, 2160, 200],
    ["tres.webp", "image/webp", 2560, 1440, 110],
    ["cuatro.jpg", "image/jpeg", 1920, 1080, 320],
    ["cinco.png", "image/png", 1920, 1080, 55],
  ];
  for (const [name, type, width, height, hue] of files) {
    const data = await page.evaluate(
      async ({ type, width, height, hue, name }) => {
        const canvas = new OffscreenCanvas(width, height);
        const c = canvas.getContext("2d") as OffscreenCanvasRenderingContext2D;
        c.fillStyle = `hsl(${hue} 55% 75%)`;
        c.fillRect(0, 0, width, height);
        c.fillStyle = `hsl(${hue} 25% 40%)`;
        c.fillRect(0, height * 0.6, width, height * 0.4);
        c.fillStyle = `hsl(${(hue + 180) % 360} 80% 48%)`;
        c.beginPath();
        c.roundRect(width * 0.2, height * 0.45, width * 0.6, height * 0.24, 80);
        c.fill();
        c.fillStyle = "white";
        c.font = `${height * 0.12}px sans-serif`;
        c.fillText(`inventada ${name}`, width * 0.05, height * 0.16);
        const blob = await canvas.convertToBlob({ type, quality: 0.9 });
        return Array.from(new Uint8Array(await blob.arrayBuffer()));
      },
      { type, width, height, hue, name },
    );
    await writeFile(join(shots, name), Buffer.from(data));
  }
  await writeFile(join(shots, "rota.png"), "esto no es una imagen");
  await browser.close();
}

async function compile() {
  await build({
    configFile: false,
    logLevel: "warn",
    plugins: [tailwindcss()],
    root: resolve("scripts/fotos-muestra"),
    base: "./",
    define: { __VANTARE_RENDERER_MOCK__: "true" },
    build: { outDir: web, emptyOutDir: true },
  });
  await build({
    configFile: false,
    logLevel: "warn",
    define: { __VANTARE_QA_DRIVER__: "false" },
    build: {
      outDir: join(work, "main"),
      ssr: resolve("scripts/fotos-muestra/main.ts"),
      rollupOptions: {
        external: ["electron", /^node:/],
        output: { entryFileNames: "main.mjs" },
      },
    },
  });
}

await fabricate();
await compile();
const launch = (lmu: string, data: string) =>
  _electron.launch({
    args: [join(work, "main", "main.mjs")],
    env: {
      ...(process.env as Record<string, string>),
      MUESTRA_WEB: web,
      MUESTRA_PRELOAD: resolve("out/preload/index.cjs"),
      MUESTRA_LMU: lmu,
      MUESTRA_OTRA: other,
      MUESTRA_DATOS: data,
    },
  });
async function loaded(page: import("playwright-core").Page, count: number) {
  await page.waitForFunction(
    (count) => {
      const images = [...document.images];
      return (
        images.length >= count &&
        images.every((i) => i.complete && i.naturalWidth > 0)
      );
    },
    count,
    { timeout: 60_000 },
  );
}
const failures: string[] = [];
try {
  // Sin elegir nada para las series «sin-»: se marcan «Sin foto».
  const data = join(work, "datos");
  await mkdir(join(data, "hub-ui"), { recursive: true });
  await writeFile(
    join(data, "hub-ui", "fotos.json"),
    JSON.stringify({
      version: 1,
      folder: null,
      chosen: {
        "serie:sin-le-mans": null,
        "serie:sin-imola": null,
        "serie:sin-color": null,
        "perfil:pro": null,
      },
      auto: {},
    }),
  );
  let electron = await launch(join(work, "LMU"), data);
  let page = await electron.firstWindow();
  page.on("pageerror", (error) => failures.push(error.message));
  page.on("console", (message) => {
    if (message.type() === "error") failures.push(message.text());
  });
  await loaded(page, 2);
  await page.screenshot({ path: join(output, "1-estados.png") });
  console.log(
    await page.evaluate(() =>
      [...document.images].map(
        (i) => `${i.getAttribute("src")?.slice(-6)} ${i.naturalWidth}px`,
      ),
    ),
  );
  await page.getByRole("button", { name: "Elegir foto" }).click();
  await loaded(page, 7);
  await page.screenshot({ path: join(output, "2-elegir.png") });
  await page.getByRole("button", { name: "Captura 2" }).click();
  await page.getByRole("dialog").waitFor({ state: "detached" });
  await loaded(page, 2);
  await page.screenshot({ path: join(output, "3-elegida.png") });
  await page.getByRole("button", { name: "Elegir foto" }).click();
  await page.getByRole("button", { name: "Otra carpeta" }).click();
  await page.getByText("No hay capturas").waitFor();
  await page.screenshot({ path: join(output, "4-carpeta-vacia.png") });
  await electron.close();
  // Sin instalación a la que ir: la carpeta no existe.
  electron = await launch(join(work, "no-hay"), join(work, "datos2"));
  page = await electron.firstWindow();
  await page.getByRole("button", { name: "Elegir foto" }).click();
  await page.getByText("No se encuentra").waitFor();
  await page.screenshot({ path: join(output, "5-sin-carpeta.png") });
  await electron.close();
} finally {
  await rm(work, { recursive: true, force: true });
}
if (failures.length) {
  console.error(failures);
  process.exitCode = 1;
}
