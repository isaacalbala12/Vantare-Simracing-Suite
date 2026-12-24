import assert from "node:assert/strict";
import { mkdir, writeFile } from "node:fs/promises";
import { resolve } from "node:path";
import AxeBuilder from "@axe-core/playwright";
import type { Locator, Page } from "playwright-core";
import { analysisQaNow } from "../src/mock/analysis-scenes.ts";
import { analysisText as t } from "../src/renderer/i18n/analysis.es.ts";
import { comparisonText } from "../src/renderer/i18n/comparison.es.ts";
import { assertFits, openAnalysis, toRecordings } from "./analysis-open.ts";
import { press, visible } from "./wait-for.ts";

async function assertSessionColumns(table: Locator) {
  const headings = table.locator("thead th:visible");
  const groups = table.locator('th[scope="rowgroup"]:visible');
  const columns = await headings.count();
  assert.deepEqual(
    await groups.evaluateAll((cells) =>
      cells.map((cell) => (cell as HTMLTableCellElement).colSpan),
    ),
    [columns, columns],
  );
  const lastColumn = await headings.last().boundingBox();
  const firstGroup = await groups.first().boundingBox();
  assert.ok(lastColumn && firstGroup);
  assert.ok(
    Math.abs(
      firstGroup.x + firstGroup.width - lastColumn.x - lastColumn.width,
    ) < 1,
    "session heading reaches the last visible column",
  );
}

export async function checkAnalysisSessions(
  page: Page,
  base: string,
  output: string,
) {
  await mkdir(output, { recursive: true });
  await page.clock.setFixedTime(analysisQaNow);
  const results = [];
  for (const width of [1280, 900])
    for (const theme of ["dark", "light"] as const)
      for (const scene of ["catalog", "sessions", "legacy", "cross-session"]) {
        const name = `${scene}-${theme}-${width}`;
        console.log(name);
        await openAnalysis(
          page,
          base,
          `sessions${scene === "cross-session" ? "-cross" : ""}`,
          { width, theme, height: scene === "catalog" ? 800 : 1400 },
        );
        await toRecordings(page);
        const real = page.getByRole("button", {
          name: /^Ver Spa, Porsche.*GT3, \+1 sesión/,
        });
        await visible(real);
        const legacy = page
          .locator(".h-an-table tbody tr")
          .filter({ hasText: "15:20" })
          .getByRole("button", { name: /Circuito sin identificar/ });
        await visible(legacy);
        if (scene === "catalog") {
          const best = await real
            .locator("xpath=ancestor::tr")
            .getByText("1:51.625", { exact: true })
            .getAttribute("aria-description");
          assert.equal(best, t.recordingBest);
        } else {
          await press(scene === "legacy" ? legacy : real);
          await visible(page.locator(".h-an-laps"));
          if (scene === "cross-session") {
            await press(
              page.getByRole("button", {
                name: comparisonText.select("A", 1),
                exact: true,
              }),
            );
            await press(
              page.getByRole("button", {
                name: comparisonText.select("B", 2),
                exact: true,
              }),
            );
            await visible(
              page.getByText(/Spa.*Warm-up \(A\) \/ Clasificación \(B\)/),
            );
            await visible(page.locator(".h-an-plot").first());
          } else {
            await press(
              page.getByRole("button", { name: t.data, exact: true }),
            );
            const table = page.locator(".h-an-dialog .v-an-laps");
            await visible(table);
            if (scene === "sessions") {
              await visible(
                page.getByRole("heading", {
                  name: "Spa, Porsche 911 GT3 R, GT3",
                }),
              );
              await assertSessionColumns(table);
              await table
                .locator('th[scope="rowgroup"]:visible')
                .getByText("Warm-up", { exact: false })
                .first()
                .waitFor();
              await table.getByText("1:51.625", { exact: true }).waitFor();
              await table.getByText("≈1:52.4", { exact: true }).waitFor();
            } else {
              await visible(
                page.getByRole("heading", { name: `${t.track}, ${t.car}` }),
              );
              assert.equal(
                await table.locator('th[scope="rowgroup"]').count(),
                0,
              );
              await table.getByText("≈1:51.6", { exact: true }).waitFor();
              await page
                .locator(".h-an-dialog")
                .getByText(t.approximate, { exact: true })
                .waitFor();
            }
          }
        }
        await assertFits(page, name);
        const report = await new AxeBuilder({ page })
          .include(".v-shell")
          .analyze();
        results.push({ name, violations: report.violations });
        assert.deepEqual(report.violations, [], name);
      }
  await writeFile(
    resolve(output, "axe-summary.json"),
    JSON.stringify(results, null, 2),
  );
}
