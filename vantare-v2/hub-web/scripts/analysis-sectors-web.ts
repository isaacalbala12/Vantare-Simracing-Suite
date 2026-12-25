import assert from "node:assert/strict";
import AxeBuilder from "@axe-core/playwright";
import type { Page } from "playwright-core";
import { analysisQaNow } from "../src/mock/analysis-scenes.ts";
import { analysisText as t } from "../src/renderer/i18n/analysis.es.ts";
import { comparisonText as c } from "../src/renderer/i18n/comparison.es.ts";
import { assertFits, openAnalysis } from "./analysis-open.ts";
import { press, visible } from "./wait-for.ts";

type Scene = "con" | "mezcla" | "v1";
type Case = { scene: Scene; width: number; theme: "dark" | "light" };
/** Pares A/B por escena: números de vuelta de la lista. */
const pairs = { con: [6, 3], mezcla: [6, 3], v1: [6, 2] } as const;

async function checkList(page: Page, test: Case) {
  const [a, b] = pairs[test.scene];
  // En «mezcla» hay dos vueltas con el mismo número: la de la última sesión es la última.
  await press(
    page.getByRole("button", { name: c.select("A", a), exact: true }).last(),
  );
  await press(
    page.getByRole("button", { name: c.select("B", b), exact: true }).last(),
  );
  const table = page.locator(".h-an-sectors");
  if (test.scene === "v1") {
    await visible(page.getByText(c.recordingWithoutSectors));
    assert.equal(await table.count(), 0);
    return;
  }
  // Hasta que llega la comparación nueva, la pantalla mantiene la anterior.
  const legend = page.locator(".h-an-legend");
  await visible(legend.locator(".v-an-series-a", { hasText: c.lapLine(a) }));
  await visible(legend.locator(".v-an-series-b", { hasText: c.lapLine(b) }));
  await visible(table);
  const rows = await table.locator("tbody tr").allTextContents();
  assert.equal(rows.length, 3);
  if (test.scene === "con") {
    for (const word of [c.sectorLoses, c.sectorWins])
      assert.ok(rows.join("|").includes(word), word);
    await table.locator(".v-an-compare-gain").first().waitFor();
  } else {
    assert.ok(rows.every((row) => row.endsWith(t.dash)));
    await visible(page.getByText(c.sectorsWhy("A", 6, "approximate")));
  }
}

/** La tabla de todos los datos, con sus columnas de sector. */
async function checkData(page: Page, test: Case) {
  await press(page.getByRole("button", { name: t.data, exact: true }));
  const table = page.locator(".h-an-dialog .v-an-laps");
  await visible(table);
  const headings = await table.locator("thead th:visible").allTextContents();
  const sectors = test.scene !== "v1";
  assert.deepEqual(
    headings.slice(0, sectors ? 6 : 3),
    sectors
      ? [t.lap, t.time, "S1", "S2", "S3", t.delta]
      : [t.lap, t.time, t.delta],
  );
  assert.equal(headings.at(-1), t.dataColumn);
  assert.equal(
    await table.evaluate(
      (el) => el.scrollWidth <= (el.parentElement?.clientWidth ?? 0) + 1,
    ),
    true,
    "la tabla cabe en su contenedor",
  );
  const boxes = table.locator(".v-an-sector-best");
  assert.equal(await boxes.count(), sectors ? 3 : 0);
  // El recuadro es una forma, no solo color: su borde computado es visible.
  if (sectors) {
    const [style, width] = await boxes
      .first()
      .evaluate((el) => [
        getComputedStyle(el).borderTopStyle,
        getComputedStyle(el).borderTopWidth,
      ]);
    assert.equal(style, "solid");
    assert.ok(Number.parseFloat(width) >= 1, `borde del recuadro ${width}`);
  }
  if (test.scene === "con") {
    for (const n of [1, 2, 3])
      assert.equal(await table.getByText(t.bestSectorHidden(n)).count(), 1);
    await table.getByText("41.096", { exact: true }).waitFor();
    await table.getByText("1:02.091", { exact: true }).waitFor();
  }
  const dialog = page.locator(".h-an-dialog");
  if (test.scene === "mezcla") {
    await table.getByText(t.noSectorsGiven).waitFor();
    await dialog.getByText(t.approximateNoSectors).waitFor();
  }
  if (test.scene === "v1")
    await dialog
      .getByText(t.recordingWithoutSectors, { exact: true })
      .waitFor();
  else await dialog.getByText(t.sectorLegend(false)).waitFor();
}

const ci: Case[] = [
  { scene: "con", width: 1280, theme: "dark" },
  { scene: "con", width: 900, theme: "dark" },
  { scene: "mezcla", width: 1280, theme: "light" },
  { scene: "v1", width: 900, theme: "dark" },
  { scene: "con", width: 1280, theme: "light" },
];
/** Sectores: en Vueltas (A, B y A−B) y en la tabla de datos. */
export async function checkAnalysisSectors(page: Page, base: string) {
  await page.clock.setFixedTime(analysisQaNow);
  for (const test of ci) {
    const name = [test.scene, test.theme, test.width].join("-");
    console.log(name);
    await openAnalysis(page, base, `sectors-${test.scene}`, {
      width: test.width,
      theme: test.theme,
      height: 800,
    });
    await checkList(page, test);
    await assertFits(page, name);
    let report = await new AxeBuilder({ page }).include(".v-shell").analyze();
    assert.deepEqual(report.violations, [], name);
    await checkData(page, test);
    report = await new AxeBuilder({ page }).include(".v-shell").analyze();
    assert.deepEqual(report.violations, [], `${name} datos`);
  }
}
