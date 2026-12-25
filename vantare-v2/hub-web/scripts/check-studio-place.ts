import assert from "node:assert/strict";
import { resolve } from "node:path";
import type { Page } from "playwright-core";
import { canvasText } from "../src/renderer/i18n/studio-canvas.ts";
import { placeText as t } from "../src/renderer/i18n/studio-place.ts";
import { until } from "./wait-for";

/** "Colocar en pantalla" con ratón y teclado de verdad, a escala 1:1. */
export async function checkStudioPlace(
  parent: Page,
  base: string,
  evidence: string,
) {
  const page = await parent.context().newPage();
  try {
    await page.setViewportSize({ width: 1920, height: 1080 });
    await page.goto(`${base}?modo=colocar&escena=studio-canvas`);
    const widget = page.getByRole("button", {
      name: canvasText.move("Standings"),
    });
    await widget.waitFor();
    // Sin aplicación debajo, el puente de mentira apunta lo que se le pide y un
    // fondo oscuro hace de juego.
    await page.evaluate(() => {
      const commands: string[] = [];
      Reflect.set(window, "placeCommands", commands);
      Reflect.set(window, "vantare", {
        place: async (command: string) => {
          commands.push(command);
        },
      });
      document.documentElement.style.background =
        "linear-gradient(160deg, #1b2430, #0b0d10 60%, #202017)";
    });
    const commands = () =>
      page.evaluate(() => Reflect.get(window, "placeCommands") as string[]);
    const box = async () => {
      const value = await widget.boundingBox();
      assert.ok(value);
      return value;
    };
    const settled = async (what: string, check: () => Promise<boolean>) =>
      until(check, 5000, what);
    const start = await box();
    // A 1:1 el primer widget está donde dice el diseño (48,5, 62).
    assert.ok(Math.abs(start.x - 48.5) < 1 && Math.abs(start.y - 62) < 1);

    await page.mouse.move(start.x + 40, start.y + 40);
    await page.mouse.down();
    await page.mouse.move(start.x + 440, start.y + 240, { steps: 8 });
    await page.screenshot({
      path: resolve(evidence, "colocar-arrastrando.png"),
    });
    await page.mouse.up();
    await settled("mouse move saved", async () => (await box()).x > 400);
    const moved = await box();

    // Deshacer solo puede volver si el anfitrión guardó el movimiento.
    const undo = page.getByRole("button", { name: t.undo });
    await settled("undo available", () => undo.isEnabled());
    await undo.click();
    await settled(
      "undo restores",
      async () => Math.abs((await box()).x - start.x) < 1,
    );
    await page.keyboard.press("Control+y");
    await settled(
      "redo moves again",
      async () => Math.abs((await box()).x - moved.x) < 1,
    );

    await widget.focus();
    await page.keyboard.press("ArrowRight");
    await settled("arrow moves", async () => (await box()).x >= moved.x + 1);
    const handle = page.locator(
      '[data-canvas-selected="true"] [data-canvas-handle="4"]',
    );
    const corner = await handle.boundingBox();
    assert.ok(corner);
    const before = await box();
    await page.mouse.move(
      corner.x + corner.width / 2,
      corner.y + corner.height / 2,
    );
    await page.mouse.down();
    await page.mouse.move(corner.x + 90, corner.y + 90, { steps: 6 });
    await page.mouse.up();
    await settled(
      "mouse resize saved",
      async () => (await box()).width > before.width + 20,
    );
    const resized = await box();
    await widget.focus();
    await page.keyboard.press("Alt+ArrowRight");
    await settled(
      "keyboard resize saved",
      async () => (await box()).width > resized.width,
    );

    // La barra se aparta arrastrándola.
    const title = page.getByRole("heading", { name: t.title });
    const from = await title.boundingBox();
    assert.ok(from);
    await page.mouse.move(from.x + 5, from.y + 5);
    await page.mouse.down();
    await page.mouse.move(from.x + 5, from.y + 605, { steps: 5 });
    await page.mouse.up();
    const to = await title.boundingBox();
    assert.ok(to && to.y > from.y + 500, "the bar is draggable");
    await page.mouse.move(to.x + 5, to.y + 5);
    await page.mouse.down();
    await page.mouse.move(from.x + 5, from.y + 5, { steps: 5 });
    await page.mouse.up();
    await page.screenshot({ path: resolve(evidence, "colocar.png") });

    // Esc a medias cancela el gesto; el siguiente cierra.
    const still = await box();
    await page.mouse.move(still.x + 40, still.y + 40);
    await page.mouse.down();
    await page.mouse.move(still.x + 200, still.y + 200, { steps: 4 });
    await page.keyboard.press("Escape");
    await page.mouse.up();
    assert.ok(Math.abs((await box()).x - still.x) < 1);
    assert.equal((await commands()).includes("close"), false);
    await page.keyboard.press("Escape");
    assert.equal((await commands()).includes("close"), true);
    await settled("heartbeat", async () => (await commands()).includes("beat"));
    await checkWhilePlacing(page, base, evidence);
  } finally {
    await page.close();
  }
}

/** En el Hub, mientras se coloca: el lienzo solo mira y ofrece «Terminar». */
async function checkWhilePlacing(page: Page, base: string, evidence: string) {
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.goto(`${base}?escena=studio-canvas`);
  await page
    .getByRole("button", { name: /^(Studio|Overlays Studio)$/ })
    .click();
  await page.locator(".v-focus-row-name small").first().waitFor();
  await page.evaluate(() => {
    const commands: string[] = [];
    Reflect.set(window, "placeCommands", commands);
    Reflect.set(window, "vantare", {
      place: async (command: string) => {
        commands.push(command);
      },
      onPlace: (receive: unknown) => {
        Reflect.set(window, "tellPlace", receive);
        return () => {};
      },
    });
  });
  await page
    .getByRole("button", { name: canvasText.open, exact: true })
    .click();
  const widget = page.getByRole("button", {
    name: canvasText.move("Standings"),
  });
  await widget.waitFor();
  await page.evaluate(() =>
    (Reflect.get(window, "tellPlace") as (state: unknown) => void)({
      open: true,
    }),
  );
  await page.getByText(t.placing).waitFor();
  assert.equal(await widget.getAttribute("aria-disabled"), "true");
  await page.screenshot({ path: resolve(evidence, "colocar-en-el-hub.png") });
  await page.getByRole("button", { name: t.finish, exact: true }).click();
  assert.deepEqual(
    await page.evaluate(() => Reflect.get(window, "placeCommands")),
    ["close"],
  );
}
