import assert from "node:assert/strict";
import type { Page } from "playwright-core";
import { calendarTime, openCalendar } from "./calendar-steps.ts";

/** A 1440 y 1280, con el menú abierto y plegado: nada pisado, cortado ni pequeño. */
export async function checkCalendarDensity(page: Page, base: string) {
  const original = page.viewportSize();
  try {
    for (const [width, height] of [
      [1440, 900],
      [1280, 800],
    ] as const) {
      await page.setViewportSize({ width, height });
      await calendarTime(page);
      await page.goto(`${base}?escena=visual-dark:calendar-live-reference`);
      await openCalendar(page);
      await page.evaluate(() => document.fonts.ready.then(() => undefined));
      for (const scheme of ["dark", "light"]) {
        await page.evaluate((value) => {
          document.documentElement.dataset.scheme = value;
        }, scheme);
        for (const folded of [false, true]) {
          await page.keyboard.press("Control+b");
          const at = `${width} ${scheme} ${folded}`;
          assert.ok(
            (await page.locator(".v-cal-line .v-cal-hour").count()) > 0,
            "Positive control: departures are rendered",
          );
          const problems = await page.evaluate(() => {
            const found: string[] = [];
            for (const line of document.querySelectorAll(".v-cal-line")) {
              const boxes = [...line.querySelectorAll(".v-cal-hour, time")].map(
                (node) => node.getBoundingClientRect(),
              );
              for (let i = 1; i < boxes.length; i++)
                if ((boxes[i]?.left ?? 0) < (boxes[i - 1]?.right ?? 0) - 0.5)
                  found.push(`horas pisadas: ${line.textContent}`);
            }
            for (const node of document.querySelectorAll(
              ".v-cal-row, .v-cal-when, .v-cal-panel, .h-head",
            ))
              if (node.scrollWidth > node.clientWidth + 1)
                found.push(`cortado: ${node.className}`);
            for (const node of document.querySelectorAll(".v-shell-main *"))
              if (
                node.getClientRects().length > 0 &&
                !node.closest(".v-sr-only") &&
                [...node.childNodes].some(
                  (child) => child.nodeType === 3 && child.textContent?.trim(),
                ) &&
                Number.parseFloat(getComputedStyle(node).fontSize) < 11
              )
                found.push(`letra pequeña: ${node.textContent}`);
            const table = document.querySelector(".v-cal-table");
            const panel = document.querySelector(".v-cal-panel");
            if (
              !table ||
              !panel ||
              panel.getBoundingClientRect().left <
                table.getBoundingClientRect().right
            )
              found.push("la ficha no está a la derecha de la tabla");
            return found.slice(0, 5);
          });
          assert.deepEqual(problems, [], at);
          assert.ok(await page.locator(".v-window-controls").isVisible(), at);
        }
      }
    }
  } finally {
    if (original) await page.setViewportSize(original);
  }
}
