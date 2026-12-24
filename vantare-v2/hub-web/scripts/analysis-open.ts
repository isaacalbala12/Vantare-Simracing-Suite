import assert from "node:assert/strict";
import type { Page } from "playwright-core";
import { analysisText as at } from "../src/renderer/i18n/analysis.es.ts";
import { foldMenu, toggleTheme } from "./nav.ts";
import { press, visible } from "./wait-for.ts";

export type View = { width: number; height?: number; theme: "dark" | "light" };

/** Abre una escena de Análisis; la pantalla entra sola en Vueltas. */
export async function openAnalysis(
  page: Page,
  base: string,
  scene: string,
  { width, height = 900, theme }: View,
) {
  await page.setViewportSize({ width, height });
  await page.goto(`${base}?escena=analysis-qa-${scene}`);
  if (width < 1280) await foldMenu(page);
  await visible(page.getByRole("tab", { name: at.recordings, exact: true }));
  if (theme === "light") {
    await toggleTheme(page);
    await page.waitForFunction(
      () => document.documentElement.dataset.scheme === "light",
    );
  }
}

export const toRecordings = (page: Page) =>
  press(page.getByRole("tab", { name: at.recordings, exact: true }));

/** Nada se sale de lado y ninguna letra baja de 11 px. */
export async function assertFits(page: Page, name: string) {
  const problems = await page.evaluate(() => {
    const found: string[] = [];
    const root = document.querySelector<HTMLElement>(".h-an");
    if (!root) return found;
    if (root.scrollWidth > root.clientWidth + 1) found.push("desborda .h-an");
    for (const panel of root.querySelectorAll<HTMLElement>(
      ".h-panel-title, .h-an-scroll, .h-head",
    ))
      if (panel.scrollWidth > panel.clientWidth + 1)
        found.push(`desborda ${panel.className}`);
    for (const node of root.querySelectorAll<HTMLElement>("*")) {
      const text = [...node.childNodes].some(
        (child) => child.nodeType === 3 && child.textContent?.trim(),
      );
      if (!text || node.closest(".v-sr-only")) continue;
      const size = Number.parseFloat(getComputedStyle(node).fontSize);
      if (size < 11) found.push(`${size}px en ${node.textContent}`);
    }
    return found;
  });
  assert.deepEqual(problems, [], name);
}
