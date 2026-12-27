import assert from "node:assert/strict";
import type { Page } from "playwright-core";
import { homeScenes } from "./visual-diff/home";

/**
 * Inicio en cada estado y tamaño: nada se sale ni se corta y al botón
 * principal se llega con pocos tabuladores.
 */
export async function checkHomeDensity(original: Page, base: string) {
  const chromium = original.context().browser();
  assert.ok(chromium, "Chromium browser is available for the isolated check");
  const browser = chromium;
  const jobs = Object.entries(homeScenes).flatMap(([scene, adapter]) =>
    (
      [
        [1440, 900],
        [1280, 800],
        [1280, 720],
      ] as const
    ).map((size) => ({ scene, adapter, size })),
  );
  async function run({ scene, adapter, size }: (typeof jobs)[number]) {
    const [width, height] = size;
    const at = `${scene} ${width}×${height}`;
    // Un contexto por pantalla: el reloj es del contexto entero, y ponerlo
    // mientras otra pantalla se cierra hacía fallar a las dos.
    const context = await browser.newContext({
      timezoneId: "Europe/Madrid",
      locale: "es-ES",
      reducedMotion: "reduce",
    });
    const page = await context.newPage();
    page.setDefaultTimeout(15000);
    try {
      await page.setViewportSize({ width, height });
      await page.goto(`${base}?escena=visual-dark:${adapter.mock}`);
      await adapter.prepare(page);
      await page.evaluate(() => document.fonts.ready.then(() => undefined));
      const found = await page.evaluate(() => {
        const home = document.querySelector<HTMLElement>(".h-page");
        if (!home) throw new Error("Inicio no se ha pintado");
        const box = (node: Element) => node.getBoundingClientRect();
        const bounds = box(home);
        const outside = [...home.querySelectorAll("button, h1, h2, small, b")]
          .filter((node) => {
            const { left, right, bottom, width } = box(node);
            return (
              width > 0 &&
              (left < bounds.left - 1 ||
                right > bounds.right + 1 ||
                bottom > bounds.bottom + 1)
            );
          })
          .map((node) => node.textContent?.slice(0, 40));
        const cut = [...home.querySelectorAll("button, h1, h2")]
          .filter((node) => node.scrollWidth > node.clientWidth + 1)
          .map((node) => node.textContent?.slice(0, 40));
        return { outside, cut };
      });
      assert.deepEqual(found, { outside: [], cut: [] }, at);
      if (scene === "inicio-carrera") {
        // El contenido va antes que el menú: revisión, «13 tabuladores».
        await page.locator(".v-shell-main").focus();
        let steps = 0;
        do {
          await page.keyboard.press("Tab");
          steps++;
        } while (
          steps < 10 &&
          !(await page.evaluate(() =>
            document.activeElement?.classList.contains("v-button--primary"),
          ))
        );
        assert.ok(steps <= 3, `${at}: ${steps} tabuladores hasta Lanzar`);
      }
    } finally {
      await context.close();
    }
  }
  const queue = [...jobs];
  // Todos los fallos, no el primero: al cerrar antes, los demás lo tapaban.
  const failures: unknown[] = [];
  await Promise.all(
    Array.from({ length: 3 }, async () => {
      for (let job = queue.shift(); job; job = queue.shift())
        await run(job).catch((error: unknown) => failures.push(error));
    }),
  );
  if (failures.length > 0) {
    for (const failure of failures) console.error(failure);
    throw failures[0];
  }
}
