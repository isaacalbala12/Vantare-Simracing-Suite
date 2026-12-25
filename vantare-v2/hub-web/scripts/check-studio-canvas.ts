import assert from "node:assert/strict";
import { writeFile } from "node:fs/promises";
import { resolve } from "node:path";
import type { Page } from "playwright-core";
import { studioMonitorCases } from "../src/contract/generated/studio.ts";
import { studioText } from "../src/renderer/i18n/studio.ts";
import { canvasText as t } from "../src/renderer/i18n/studio-canvas.ts";
import { studioCanvasScenes } from "./visual-diff/studio-canvas.ts";
import { until } from "./wait-for";

/** Native pointer capture and focus, not jsdom's synthetic layout. */
export async function checkStudioCanvas(
  parent: Page,
  base: string,
  evidence: string,
) {
  const page = await parent.context().newPage();
  const measuredLayout: unknown[] = [];
  try {
    await page.setViewportSize({ width: 1440, height: 900 });
    await page.goto(`${base}?escena=studio-canvas`);
    await page
      .getByRole("button", { name: /^(Studio|Overlays Studio)$/ })
      .click();
    assert.equal(await page.locator(".v-sidebar--collapsed").count(), 0);
    await until(
      async () => (await page.locator(".v-focus-row-name small").count()) > 0,
      5000,
      "Widget keeps its status lines",
    );
    await page.getByRole("button", { name: t.open, exact: true }).click();
    await until(
      async () => (await page.locator(".v-sidebar--collapsed").count()) === 1,
      5000,
      "canvas collapses main navigation",
    );
    await page.keyboard.press("Control+b");
    assert.equal(await page.locator(".v-sidebar--collapsed").count(), 0);
    await page.getByRole("button", { name: t.done, exact: true }).click();
    assert.equal(
      await page.locator(".v-sidebar--collapsed").count(),
      0,
      "Widget restores the previous main navigation",
    );
    for (const scene of [
      "studio-canvas",
      "studio-canvas-conflict",
      "studio-canvas-readonly",
    ]) {
      await page.goto(`${base}?escena=${scene}`);

      await page.evaluate(() => {
        Reflect.set(window, "canvasRequests", []);
        const send = MessagePort.prototype.postMessage;
        MessagePort.prototype.postMessage = function (message, options) {
          if (
            message?.kind === "request" &&
            message.request?.method?.startsWith("studio.") &&
            message.request.method !== "studio.get"
          )
            (Reflect.get(window, "canvasRequests") as unknown[]).push(
              message.request,
            );
          send.call(
            this,
            message,
            Array.isArray(options) ? { transfer: options } : options,
          );
        };
      });
      await studioCanvasScenes[scene].prepare(page);
      assert.equal(
        await page.locator(".v-focus-row-name small").count(),
        0,
        "Canvas rows show names without coordinates",
      );
      const title = page.locator(".v-focus-layout-name strong");
      assert.deepEqual(
        await title.evaluate((node) => ({
          whiteSpace: getComputedStyle(node).whiteSpace,
          overflow: getComputedStyle(node).textOverflow,
        })),
        { whiteSpace: "nowrap", overflow: "ellipsis" },
      );
      assert.equal(
        await title.evaluate((node) => node.scrollWidth <= node.clientWidth),
        true,
        "Layout local fits without truncation",
      );
      const caption = await page
        .locator(".v-focus-layout-name small")
        .boundingBox();
      const titleBox = await title.boundingBox();
      const collapse = await page
        .getByRole("button", { name: t.collapseList, exact: true })
        .boundingBox();
      const info = await page
        .getByRole("button", { name: studioText.localHelp, exact: true })
        .boundingBox();
      assert.ok(caption && titleBox && collapse && info);
      assert.ok(
        titleBox.y >=
          Math.max(collapse.y + collapse.height, info.y + info.height) - 1,
        "name has its own full-width row",
      );
      assert.ok(
        collapse.x > caption.x && info.x > collapse.x,
        "controls follow LAYOUT",
      );
      assert.equal(await page.getByText(t.note, { exact: true }).count(), 0);
      if (scene === "studio-canvas") {
        await title.evaluate((node) => {
          node.style.maxInlineSize = "40px";
        });
        await title.hover();
        const fullName = page
          .locator(".v-tooltip[aria-hidden='true']")
          .filter({ hasText: studioText.local });
        await fullName.waitFor({ timeout: 5000 });
        await page.mouse.move(0, 0);
        await fullName.waitFor({ state: "hidden", timeout: 5000 });
        await title.evaluate((node) => {
          node.style.maxInlineSize = "";
        });
        await page.getByRole("button", { name: t.note, exact: true }).hover();
        const tooltip = page.getByRole("tooltip").filter({ hasText: t.note });
        await tooltip.waitFor({ timeout: 5000 });
        assert.equal(await tooltip.locator(".v-keycap").count(), 4);
        const colors = await tooltip.evaluate((node) => ({
          background: getComputedStyle(node).backgroundColor,
          color: getComputedStyle(node).color,
          shadow: getComputedStyle(node).boxShadow,
          keys: [...node.querySelectorAll("kbd")].map(
            (key) => getComputedStyle(key).color,
          ),
        }));
        assert.match(
          colors.background,
          /^rgb\(/,
          "tooltip background is opaque",
        );
        assert.notEqual(colors.shadow, "none");
        assert.ok(
          colors.keys.every((color) => color === colors.color),
          "keys use readable tooltip foreground",
        );
        for (const text of [t.keyMove, t.keySize, t.keyStep, t.keyCancel])
          assert.ok((await tooltip.textContent())?.includes(text));
        await page.mouse.move(0, 0);
        await tooltip.waitFor({ state: "hidden", timeout: 5000 });
      }
      const count = () =>
        page.evaluate(
          () => (Reflect.get(window, "canvasRequests") as unknown[]).length,
        );
      const move = page.getByRole("button", {
        name: t.move("Standings"),
        exact: true,
      });
      await move.focus();
      if (scene.endsWith("readonly")) {
        assert.equal(
          await page
            .getByRole("button", { name: studioText.add, exact: true })
            .isDisabled(),
          true,
        );
        const anchors = page.getByRole("button", {
          name: t.anchors,
          exact: true,
        });
        assert.equal(await anchors.getAttribute("aria-disabled"), "true");
        // aria-disabled preserves focusability; exercise the actual event guard
        // instead of Playwright's enabled-state refusal before sending a click.
        await anchors.click({ force: true });
        assert.equal(
          await page
            .getByRole("toolbar", { name: t.anchors, exact: true })
            .count(),
          0,
        );
        await move.focus();
        await page.keyboard.press("ArrowRight");
        assert.equal(await count(), 0);
        assert.equal(await move.getAttribute("aria-disabled"), "true");
        continue;
      }
      if (scene.endsWith("conflict")) {
        // prepare already provoked the only conflicting request; subsequent read
        // and settling cannot replay it. The response is visible and authoritative.
        await page.getByRole("alert").filter({ hasText: t.changed }).waitFor();
        assert.equal(await count(), 1);
        continue;
      }
      const box = await move.boundingBox();
      assert.ok(box);
      const x = box.x + box.width / 2,
        y = box.y + box.height / 2;
      await page.mouse.move(x, y);
      await page.mouse.down();
      await page.mouse.move(x + 55, y + 30, { steps: 8 });
      assert.equal(await count(), 0, "preview cannot write");
      await page.mouse.up();
      await until(
        async () => (await count()) === 1,
        5000,
        "one pointer gesture",
      );
      await page.getByRole("status").filter({ hasText: t.saved }).waitFor();
      await move.focus();
      await page.keyboard.down("ArrowLeft");
      await page.keyboard.press("Escape");

      await page.keyboard.up("ArrowLeft");
      assert.equal(await count(), 1, "Escape cancels");
      await page.keyboard.down("ArrowRight");
      assert.equal(await count(), 1, "held key stays local");
      await page.keyboard.up("ArrowRight");
      await until(
        async () => (await count()) === 2,
        5000,
        "one keyboard gesture",
      );
      await page.getByRole("status").filter({ hasText: t.saved }).waitFor();
      const handle = page.locator('[data-canvas-handle="4"]');
      // Seis flechas seguidas, seis movimientos: ninguna se pierde por el camino.
      for (let step = 1; step <= 6; step++) {
        await page.keyboard.press("ArrowRight");
        await until(
          async () => (await count()) === 2 + step,
          5000,
          `arrow ${step} is not lost`,
        );
        await until(
          async () => (await move.getAttribute("aria-disabled")) !== "true",
          5000,
          "gesture settled",
        );
      }
      await page.evaluate(() =>
        (Reflect.get(window, "canvasRequests") as unknown[]).splice(2),
      );
      await handle.focus();
      await page.keyboard.press("ArrowRight");
      await until(
        async () => (await count()) === 3,
        5000,
        "resize handle is keyboard operable",
      );
      await page.getByRole("status").filter({ hasText: t.saved }).waitFor();
      await page.getByRole("button", { name: t.zoomMore, exact: true }).click();
      await page.getByRole("button", { name: t.fit, exact: true }).click();
      assert.equal(await count(), 3, "zoom and fit never persist");
      await page.getByRole("button", { name: t.anchors, exact: true }).click();
      await page
        .getByRole("button", {
          name: t.anchor(t.rows[2], t.columns[2]),
          exact: true,
        })
        .click();
      await until(
        async () => (await count()) === 4,
        5000,
        "anchor writes once",
      );
      await page.keyboard.press("Escape");
      const layout = [];
      for (const width of [1440, 1280]) {
        await page.setViewportSize({
          width,
          height: width === 1440 ? 900 : 800,
        });
        for (const sidebar of ["closed", "open"]) {
          const nav = page.locator(".v-sidebar");
          if (
            (await nav.evaluate((node) =>
              node.classList.contains("v-sidebar--collapsed"),
            )) !==
            (sidebar === "closed")
          )
            await page.keyboard.press("Control+b");
          for (const scheme of ["dark", "light"]) {
            await page.evaluate((value) => {
              document.documentElement.dataset.scheme = value;
            }, scheme);
            const stage = page.locator(".v-studio-canvas-stage");
            await page.waitForFunction(
              () => {
                const plane = document.querySelector<HTMLElement>(
                  ".v-studio-canvas-plane",
                );
                const viewport = document.querySelector<HTMLElement>(
                  ".v-studio-canvas-viewport",
                );
                if (!plane || !viewport) return false;
                const width = Number(plane.dataset.canvasWidth),
                  height = Number(plane.dataset.canvasHeight);
                return (
                  Math.abs(
                    plane.getBoundingClientRect().width / width -
                      Math.min(
                        viewport.clientWidth / width,
                        viewport.clientHeight / height,
                      ),
                  ) < 0.001
                );
              },
              null,
              { timeout: 5000 },
            );
            const viewport = await stage
              .locator(".v-studio-canvas-viewport")
              .boundingBox();
            const footer = await stage.locator(":scope > footer").boundingBox();
            const header = await page.locator(".v-focus-header").boundingBox();
            const plane = await stage
              .locator(".v-studio-canvas-plane")
              .boundingBox();
            assert.ok(viewport && footer && header && plane);
            assert.ok(
              header.y + header.height <= viewport.y,
              "header precedes full-height canvas",
            );
            assert.ok(
              viewport.y + viewport.height <= footer.y + 1,
              "toolbar does not cover canvas",
            );
            assert.ok(
              viewport.height >= (width === 1440 ? 500 : 400),
              "canvas uses column height",
            );
            assert.ok(
              Math.round((plane.width / 1920) * 10000) / 100 >=
                (sidebar === "closed" ? (width === 1440 ? 60.42 : 52.08) : 40),
              `fit stays legible ${width} ${sidebar} ${(plane.width / 19.2).toFixed(2)} vw=${viewport.width}x${viewport.height}`,
            );
            assert.ok(
              Math.abs(
                plane.width / 1920 -
                  Math.min(viewport.width / 1920, viewport.height / 1080),
              ) < 0.001,
              "fit uses the real viewport without lost margins",
            );
            assert.equal(
              await stage
                .locator(".v-studio-canvas-viewport")
                .evaluate((node) => getComputedStyle(node).backgroundImage),
              "none",
            );
            assert.equal(
              await page.locator(".v-studio-temporary[hidden][inert]").count(),
              1,
            );
            assert.equal(
              await page.locator(".v-studio-temporary").isVisible(),
              false,
            );
            assert.equal(
              await stage
                .locator('.v-studio-canvas-viewport button[tabindex="0"]')
                .count(),
              1,
            );
            const measurement = {
              width,
              sidebar,
              scheme,
              viewport,
              plane,
              fitPercent: (plane.width / 1920) * 100,
            };
            layout.push(measurement);
            measuredLayout.push(measurement);
          }
        }
      }
      assert.equal(layout.length, 8);
      const beforeCollapse = await page
        .locator(".v-studio-canvas-plane")
        .boundingBox();
      assert.ok(beforeCollapse);
      await page
        .getByRole("button", { name: t.collapseList, exact: true })
        .click();
      await until(
        async () =>
          ((await page.locator(".v-studio-canvas-plane").boundingBox())
            ?.width ?? 0) > beforeCollapse.width,
        5000,
        "collapsed widget list increases canvas fit",
      );
      await page
        .getByRole("button", { name: t.expandList, exact: true })
        .click();
    }
    await page.setViewportSize({ width: 1440, height: 900 });
    for (const scene of [
      "studio-canvas-monitor",
      "studio-canvas-monitor-missing",
      "studio-canvas-monitor-unreadable",
    ]) {
      await page.goto(`${base}?escena=${scene}`);
      await page.evaluate(() => {
        Reflect.set(window, "canvasRequests", []);
        const send = MessagePort.prototype.postMessage;
        MessagePort.prototype.postMessage = function (message, options) {
          if (
            message?.kind === "request" &&
            message.request?.method?.startsWith("studio.") &&
            message.request.method !== "studio.get"
          )
            (Reflect.get(window, "canvasRequests") as unknown[]).push(
              message.request,
            );
          send.call(
            this,
            message,
            Array.isArray(options) ? { transfer: options } : options,
          );
        };
      });
      await studioCanvasScenes[scene].prepare(page);
      if (scene !== "studio-canvas-monitor") {
        await page
          .getByRole("heading", {
            name: scene.endsWith("-missing")
              ? t.monitorUnavailableTitle
              : t.noCanvasTitle,
            exact: true,
          })
          .waitFor();
        assert.equal(
          await page
            .getByText(
              scene.endsWith("-missing")
                ? t.monitorUnavailableHelp
                : t.noCanvasHelp,
              { exact: true },
            )
            .count(),
          1,
        );
        assert.equal(await page.getByRole("radiogroup").count(), 0);
        assert.equal(
          await page
            .getByRole("button", { name: t.resolution, exact: true })
            .count(),
          0,
        );
        assert.equal(await page.locator(".v-studio-state-feedback").count(), 0);
        assert.equal(
          await page
            .locator(".v-studio-canvas-plane, .v-canvas-empty-plane")
            .count(),
          0,
        );
      } else {
        const monitor = studioMonitorCases.find(
          (sample) => sample.name === "native",
        )?.value.monitor;
        assert.ok(monitor);
        const first = page.getByRole("radio").first();
        assert.match((await first.textContent()) ?? "", /Tu monitor/);
        assert.ok(
          (await first.textContent())?.includes(
            `${monitor.width} × ${monitor.height}`,
          ),
        );
        assert.equal(await first.getAttribute("aria-checked"), "true");
        const rows = page.getByRole("radio");
        assert.equal(
          await rows.count(),
          4,
          "matching preset is not duplicated",
        );
        for (const row of await rows.all()) {
          const box = await row.boundingBox();
          assert.ok(
            box && Math.abs(box.height - 36) <= 1,
            "compact option is one 36px row",
          );
        }
        const trigger = await page
          .getByRole("button", { name: t.resolution, exact: true })
          .boundingBox();
        const panel = await page.locator(".v-canvas-resolutions").boundingBox();
        assert.ok(trigger && panel);
        assert.ok(panel.y + panel.height <= trigger.y, "panel opens upwards");
        assert.ok(
          Math.abs(panel.x - trigger.x) <= 1,
          "panel aligns to its button",
        );
        assert.ok(
          panel.height <= 230,
          "panel does not cover the canvas centre",
        );
      }
      assert.equal(
        await page.evaluate(
          () => (Reflect.get(window, "canvasRequests") as unknown[]).length,
        ),
        0,
        "opening or explaining the selector never writes",
      );
    }
    await writeFile(
      resolve(evidence, "studio-canvas.json"),
      JSON.stringify(
        {
          pointerCapture: true,
          oneWriteOnRelease: true,
          escapeCancels: true,
          keyboardResize: true,
          zoomDoesNotWrite: true,
          anchor: true,
          readonly: true,
          conflictNotRetried: true,
          responsiveLayout: true,
          monitorSelector: true,
          missingMonitorReadonly: true,
          selectorDoesNotWrite: true,
          layout: measuredLayout,
        },
        null,
        2,
      ),
    );
  } finally {
    await page.close();
  }
}
