import assert from "node:assert/strict";
import { mkdir, writeFile } from "node:fs/promises";
import { resolve } from "node:path";
import { chromium, type Page } from "playwright-core";
import { analysisQaNow } from "../src/mock/analysis-scenes.ts";
import { analysisText as at } from "../src/renderer/i18n/analysis.es.ts";
import { comparisonText as t } from "../src/renderer/i18n/comparison.es.ts";
import { assertFits, openAnalysis } from "./analysis-open.ts";
import { axeClassic } from "./axe-classic.ts";
import { press, visible } from "./wait-for.ts";
import { webQaPreview } from "./web-qa.ts";

const scenes = [
  "normal",
  "time",
  "zoom",
  "cursor",
  "keyboard",
  "table",
  "gaps",
  "gaps-b",
  "no-delta",
  "loading",
  "initial-loading",
  "error",
  "timeout",
  "cancelled",
  "changed",
  "large",
] as const;
const errorTitles = {
  error: t.incomparable,
  timeout: t.timeout,
  cancelled: t.cancelled,
  changed: at.changedTitle,
  large: at.largeTitle,
};

export async function checkAnalysisComparison(
  page: Page,
  base: string,
  output: string,
) {
  await mkdir(output, { recursive: true });
  await page.emulateMedia({ reducedMotion: "reduce" });
  await page.clock.setFixedTime(analysisQaNow);
  const results: { name: string; violations: unknown[] }[] = [];
  for (const width of [1280, 900])
    for (const theme of ["dark", "light"] as const)
      for (const scene of scenes) {
        const name = `${scene}-${theme}-${width}`;
        console.log(`Comparar: ${name}`);
        const fixture = [
          "normal",
          "time",
          "zoom",
          "cursor",
          "keyboard",
          "table",
          "gaps",
          "gaps-b",
        ].includes(scene)
          ? "compare"
          : `compare-${scene}`;
        await openAnalysis(page, base, fixture, {
          width,
          theme,
          height: 800,
        });
        await check(page, scene, name);
        await assertFits(page, name);
        await page.mouse.move(0, 0);
        const report = await axeClassic(page, [".v-shell"]);
        results.push({ name, violations: report.violations });
        if (process.env.ANALYSIS_SHOTS === "1")
          await page.screenshot({ path: resolve(output, `${name}.png`) });
        assert.deepEqual(report.violations, [], `${name}: axe violations`);
      }
  await writeFile(
    resolve(output, "axe-summary.json"),
    JSON.stringify(results, null, 2),
  );
  await page.emulateMedia({ reducedMotion: null });
}

async function check(page: Page, scene: (typeof scenes)[number], name: string) {
  if (scene === "initial-loading") {
    await visible(page.getByRole("status", { name: t.loading, exact: true }));
    return;
  }
  if (scene in errorTitles) {
    await visible(
      page.getByRole("heading", {
        name: errorTitles[scene as keyof typeof errorTitles],
        exact: true,
      }),
    );
    return;
  }
  const speed = page.getByRole("img", { name: t.speed, exact: true });
  await visible(speed);
  const lap = (side: string, n: number) =>
    page.getByRole("button", { name: t.select(side, n), exact: true });
  if (scene === "gaps" || scene === "gaps-b") {
    await press(lap(t.a, scene === "gaps" ? 5 : 9));
    await press(lap(t.b, scene === "gaps" ? 7 : 5));
    await visible(page.getByText(t.noDelta, { exact: true }).first());
  }
  // A es continua, B discontinua y se pinta después: no solo se distinguen por color.
  const series = await speed
    .locator(".v-an-trace-line")
    .evaluateAll((nodes) =>
      nodes.map((node) => [
        node.classList.contains("v-an-series-a") ? "a" : "b",
        getComputedStyle(node).strokeDasharray === "none",
      ]),
    );
  assert.deepEqual(
    series,
    [
      ["a", true],
      ["b", false],
    ],
    name,
  );
  const slider = page.getByRole("slider", { name: t.cursor });
  if (scene === "time")
    await press(page.getByRole("button", { name: t.time, exact: true }));
  if (scene === "zoom") {
    const changes = page.getByRole("region", { name: t.changes });
    const rows = changes.getByRole("button");
    assert.ok((await rows.count()) >= 3);
    for (const box of await rows.evaluateAll((nodes) =>
      nodes.map((node) => node.getBoundingClientRect().height),
    ))
      assert.ok(box >= 24, "cada tramo es un blanco de 24 px");
    await rows.first().focus();
    await page.keyboard.press("Enter");
    assert.equal(await rows.first().getAttribute("aria-pressed"), "true");
    await visible(page.getByRole("button", { name: t.whole }));
    assert.equal(
      await slider.evaluate(
        (el) => Number(el.getAttribute("max")) - Number(el.getAttribute("min")),
      ),
      250,
    );
    await press(page.getByRole("button", { name: t.whole }));
  }
  if (scene === "cursor") {
    const box = await slider.boundingBox();
    assert.ok(box);
    await page.mouse.move(box.x + box.width * 0.4, box.y + 30);
    await visible(page.locator(".h-an-cursor"));
    assert.equal(await page.locator(".h-an-values").count(), 4);
  }
  if (scene === "keyboard") {
    await slider.focus();
    await slider.press("ArrowRight");
    assert.equal(await slider.inputValue(), "1");
    assert.ok(
      (await slider.getAttribute("aria-valuetext"))?.includes("Freno B"),
    );
    assert.equal(
      await page
        .locator(".h-an-traces")
        .evaluate((el) => getComputedStyle(el).outlineStyle),
      "solid",
    );
    await slider.press("Escape");
    assert.equal(await page.locator(".h-an-cursor").count(), 0);
  }
  if (scene === "table") {
    const summary = page.locator(".v-an-values-table summary");
    await slider.focus();
    await page.keyboard.press("Tab");
    assert.equal(
      await summary.evaluate((el) => document.activeElement === el),
      true,
    );
    await summary.press("Enter");
    await page.keyboard.press("Tab");
    const region = page.getByRole("region", { name: t.table });
    assert.equal(
      await region.evaluate((el) => document.activeElement === el),
      true,
    );
    const table = page.getByRole("table", { name: t.table });
    assert.equal(await table.getByRole("columnheader").count(), 8);
    assert.equal(await table.getByRole("rowheader").count(), 6);
  }
  if (scene === "gaps" || scene === "gaps-b") {
    const side = scene === "gaps" ? "A" : "B";
    const note = page.locator(".v-an-gap-notes");
    assert.ok(
      (await note.textContent())?.includes(
        `Sin datos entre 2 323 m y 2 520 m en ${side}`,
      ),
    );
    assert.equal(await note.evaluate((el) => !el.closest("svg")), true);
  }
  if (scene === "loading") {
    const paths = () =>
      page
        .locator(".v-an-trace-line")
        .evaluateAll((nodes) => nodes.map((node) => node.getAttribute("d")));
    const before = await paths();
    await press(page.getByRole("button", { name: t.swap, exact: true }));
    await visible(page.getByRole("status", { name: t.updating, exact: true }));
    assert.deepEqual(await paths(), before, "se conserva lo ya pintado");
  }
}
if (import.meta.main) {
  const server = await webQaPreview();
  const browser = await chromium.launch({
    executablePath: process.env.VANTARE_HUB_BROWSER,
  });
  try {
    const context = await browser.newContext({
      reducedMotion: "reduce",
      deviceScaleFactor: 1,
      timezoneId: "UTC",
      locale: "es-ES",
    });
    const base = server.resolvedUrls?.local[0];
    assert.ok(base);
    await checkAnalysisComparison(
      await context.newPage(),
      base,
      resolve("test-results/web/analysis-comparison"),
    );
  } finally {
    await browser.close();
    await server.close();
  }
}
