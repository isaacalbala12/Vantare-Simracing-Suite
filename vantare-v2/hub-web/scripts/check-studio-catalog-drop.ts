import assert from "node:assert/strict";
import { writeFile } from "node:fs/promises";
import { resolve } from "node:path";
import AxeBuilder from "@axe-core/playwright";
import type { Page } from "playwright-core";
import { studioText } from "../src/renderer/i18n/studio.ts";
import { canvasText } from "../src/renderer/i18n/studio-canvas.ts";
import { until } from "./wait-for";

/** Actual pointer capture, clipping/hit testing and focus; jsdom cannot prove these. */
export async function checkStudioCatalogDrop(
  parent: Page,
  base: string,
  evidence: string,
) {
  const page = await parent.context().newPage();
  try {
    await page.setViewportSize({ width: 1440, height: 900 });
    await page.addInitScript(() => {
      Reflect.set(window, "catalogAdds", []);
      const send = MessagePort.prototype.postMessage;
      MessagePort.prototype.postMessage = function (message, options) {
        if (
          message?.kind === "request" &&
          message.request?.method === "studio.add"
        )
          (Reflect.get(window, "catalogAdds") as unknown[]).push(
            message.request,
          );
        send.call(
          this,
          message,
          Array.isArray(options) ? { transfer: options } : options,
        );
      };
    });
    const adds = () =>
      page.evaluate(
        () =>
          Reflect.get(window, "catalogAdds") as {
            at?: { x: number; y: number };
          }[],
      );
    const setup = async (scene = "studio-canvas", ultrawide = false) => {
      await page.goto(`${base}?escena=${scene}`);
      await page
        .getByRole("button", { name: /^(Studio|Overlays Studio)$/ })
        .click();
      await page
        .getByRole("button", { name: canvasText.open, exact: true })
        .click();
      if (ultrawide) {
        await page
          .getByRole("button", { name: canvasText.resolution, exact: true })
          .click();
        await page.getByRole("radio", { name: /^3440 × 1440/ }).click();
        await until(
          async () =>
            (await page
              .locator(".v-studio-canvas-plane")
              .getAttribute("data-canvas-width")) === "3440",
          10000,
          "ultrawide canvas",
        );
        await page.keyboard.press("Escape");
      }
      await page
        .getByRole("button", { name: studioText.add, exact: true })
        .first()
        .click();
      await page
        .getByRole("complementary", { name: studioText.catalog, exact: true })
        .waitFor();
      await page.evaluate(() => document.fonts.ready);
    };
    const start = async () => {
      const handle = page
        .getByRole("button", { name: "Añadir Delta", exact: true })
        .locator("..")
        .locator(".v-canvas-catalog-grip");
      await handle.scrollIntoViewIfNeeded();
      const source = await handle.boundingBox();
      const plane = await page.locator(".v-studio-canvas-plane").boundingBox();
      assert.ok(source && plane);
      await page.mouse.move(
        source.x + source.width / 2,
        source.y + source.height / 2,
      );
      await page.mouse.down();
      await page.mouse.move(
        plane.x + plane.width / 2,
        plane.y + plane.height / 2,
        { steps: 8 },
      );
      return plane;
    };
    for (const scheme of ["dark", "light"]) {
      await setup(`visual-${scheme}:studio-canvas`);
      const cards = page.locator(".v-canvas-catalog-card");
      assert.ok((await cards.count()) > 1);
      await page.getByRole("searchbox", { name: studioText.search }).focus();
      for (const card of await cards.all()) {
        const button = card.getByRole("button");
        assert.equal(await button.count(), 1);
        await page.keyboard.press("Tab");
        assert.equal(
          await button.evaluate((node) => document.activeElement === node),
          true,
        );
        assert.equal(
          await card
            .locator(".v-canvas-catalog-grip")
            .evaluate(
              (node) =>
                !node.matches(
                  "button,input,select,textarea,a[href],[contenteditable]",
                ) &&
                !node.hasAttribute("tabindex") &&
                !node.hasAttribute("role"),
            ),
          true,
        );
      }
      // Compare the new pointer surface with the old native button's geometry.
      const geometry = await cards.first().evaluate((card) => {
        const grip = card.querySelector<HTMLElement>(".v-canvas-catalog-grip");
        if (!grip) throw Error("Missing pointer surface");
        const legacy = document.createElement("button");
        legacy.className = grip.className;
        legacy.innerHTML = grip.innerHTML;
        legacy.style.display = "revert";
        legacy.style.placeItems = "revert";
        legacy.style.visibility = "hidden";
        card.append(legacy);
        try {
          const box = (node: Element) => {
            const r = node.getBoundingClientRect();
            return [r.x, r.y, r.width, r.height];
          };
          const currentSvg = grip.querySelector("svg"),
            legacySvg = legacy.querySelector("svg");
          if (!currentSvg || !legacySvg) throw Error("Missing grip drawing");
          return {
            current: [...box(grip), ...box(currentSvg)],
            legacy: [...box(legacy), ...box(legacySvg)],
          };
        } finally {
          legacy.remove();
        }
      });
      geometry.current.forEach((value, index) => {
        assert.ok(
          Math.abs(value - geometry.legacy[index]) <= 0.1,
          `grip geometry ${scheme} ${index}: ${value} != ${geometry.legacy[index]}`,
        );
      });
      assert.deepEqual(
        (await new AxeBuilder({ page }).include(".v-canvas-catalog").analyze())
          .violations,
        [],
      );
      const add = page.getByRole("button", {
        name: "Añadir Delta",
        exact: true,
      });
      await add.focus();
      await page.keyboard.press("Enter");
      await until(
        () =>
          page
            .getByRole("button", { name: "Delta 2", exact: true })
            .evaluate((node) => document.activeElement === node),
        10000,
        "keyboard Add focuses new row",
      );
      assert.equal((await adds()).length, 1);
    }
    await setup("studio-pro-bloqueado");
    const blocked = page.getByRole("button", {
      name: "Añadir Radar",
      exact: true,
    });
    assert.equal(await blocked.getAttribute("aria-disabled"), "true");
    assert.equal(await blocked.isDisabled(), true);
    assert.equal(
      await blocked.evaluate((node) => node.hasAttribute("disabled")),
      false,
    );
    await blocked.focus();
    await page.keyboard.press("Enter");
    assert.equal((await adds()).length, 0);
    await setup();
    await start();
    assert.equal(await page.locator(".v-canvas-drop-ghost").isVisible(), true);
    assert.equal(await page.locator(".v-studio-canvas-guide").count(), 2);
    assert.equal((await adds()).length, 0);
    await page.mouse.up();
    await until(
      async () => (await adds()).length === 1,
      10000,
      "catalogue add after release",
    );
    assert.deepEqual((await adds())[0].at, { x: 885, y: 522 });
    const addedRow = page.getByRole("button", { name: "Delta 2", exact: true });
    await until(
      () => addedRow.evaluate((row) => document.activeElement === row),
      10000,
      "focus on confirmed dropped widget row",
    );
    assert.equal(
      await page
        .getByRole("status")
        .filter({ hasText: studioText.addedName("Delta") })
        .count(),
      1,
    );
    assert.equal(
      await page
        .getByRole("complementary", { name: studioText.catalog, exact: true })
        .count(),
      0,
    );

    for (const mode of ["outside", "covered", "escape", "blur"] as const) {
      await setup();
      await start();
      if (mode === "outside") await page.mouse.move(10, 100, { steps: 4 });
      if (mode === "covered") {
        const panel = await page.locator(".v-canvas-catalog").boundingBox();
        assert.ok(panel);
        await page.mouse.move(panel.x + 20, panel.y + 20, { steps: 4 });
      }
      if (mode === "escape") await page.keyboard.press("Escape");
      if (mode === "blur")
        await page.getByRole("searchbox", { name: studioText.search }).focus();
      await page.mouse.up();
      assert.equal((await adds()).length, 0, `${mode} must not add`);
      assert.equal(await page.locator(".v-canvas-drop-ghost").count(), 0);
      assert.equal(
        await page
          .getByRole("button", { name: canvasText.close, exact: true })
          .isVisible(),
        true,
      );
      if (mode === "escape") {
        assert.equal(await page.locator(".v-canvas-catalog").isVisible(), true);
        await page.keyboard.press("Escape");
        assert.equal(await page.locator(".v-canvas-catalog").count(), 0);
      }
    }
    await setup();
    await page
      .getByRole("button", { name: "Añadir Delta", exact: true })
      .click();
    await until(
      () => addedRow.evaluate((row) => document.activeElement === row),
      10000,
      "focus on confirmed button-added widget row",
    );
    assert.equal((await adds()).length, 1);
    assert.equal((await adds())[0].at, undefined);
    assert.equal(
      await page
        .getByRole("status")
        .filter({ hasText: studioText.addedName("Delta") })
        .count(),
      1,
    );
    await setup();
    const edgePlane = await start();
    await page.mouse.move(edgePlane.x + 1, edgePlane.y + edgePlane.height / 2, {
      steps: 4,
    });
    assert.equal((await adds()).length, 0);
    await page.mouse.up();
    await until(
      async () => (await adds()).length === 1,
      10000,
      "edge snapped catalogue add",
    );
    assert.deepEqual((await adds())[0].at, { x: 0, y: 522 });
    await setup("studio-vacio");
    await start();
    await page.mouse.up();
    await until(
      async () => (await adds()).length === 1,
      10000,
      "first catalogue widget",
    );
    assert.ok((await adds())[0].at);
    await page.getByRole("button", { name: "Delta", exact: true }).waitFor();
    await setup("studio-canvas", true);
    await start();
    await page.mouse.up();
    await until(
      async () => (await adds()).length === 1,
      10000,
      "ultrawide catalogue add",
    );
    assert.deepEqual((await adds())[0].at, { x: 1645, y: 702 });

    await setup();
    const handle = page.getByRole("button", {
      name: "Añadir Delta",
      exact: true,
    });
    await handle.focus();
    await page.keyboard.press("Enter");
    await until(
      async () => (await adds()).length === 1,
      10000,
      "keyboard catalogue add",
    );
    assert.equal((await adds())[0].at, undefined);
    await writeFile(
      resolve(evidence, "studio-catalog-drop.json"),
      JSON.stringify(
        {
          pointerCapture: true,
          localSilhouette: true,
          snapGuides: true,
          oneAddAt: true,
          outsideDoesNotAdd: true,
          coveredDoesNotAdd: true,
          edgeSnapsInside: true,
          escapeCancels: true,
          emptyCanvas: true,
          keyboardAlternative: true,
          roundedUltrawideSurface: true,
        },
        null,
        2,
      ),
    );
  } finally {
    await page.close();
  }
}
