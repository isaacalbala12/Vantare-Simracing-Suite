import assert from "node:assert/strict";
import { writeFile } from "node:fs/promises";
import { join } from "node:path";
import AxeBuilder from "@axe-core/playwright";
import type { Page } from "playwright-core";

/** CSS must be exercised by Chromium; jsdom does not evaluate these media rules. */
export async function checkLauncherOrigin(
  page: Page,
  base: string,
  evidence: string,
) {
  const viewport = page.viewportSize();
  const results = [];
  const full = "Importado · origen no verificado";
  try {
    for (const [width, height] of [
      [1280, 800],
      [1440, 900],
    ] as const) {
      await page.setViewportSize({ width, height });
      await page.goto(`${base}?escena=visual-light:launcher-importado`);
      await page.getByRole("button", { name: /^Lanzador$/ }).click();
      await page.locator(".v-launcher-profiles").waitFor();
      const layout = await page.locator(".v-launcher-page").evaluate((node) =>
        [...node.querySelectorAll<HTMLElement>(".v-launcher-profile-row")].map(
          (row) => {
            const bounds = row.getBoundingClientRect();
            const origin = row.querySelector<HTMLElement>(".v-launcher-origin");
            const box = origin?.getBoundingClientRect();
            return {
              name: row.querySelector("strong")?.textContent?.trim() ?? "",
              origin: origin?.textContent?.trim() ?? null,
              inside:
                !box ||
                (box.left >= bounds.left - 1 &&
                  box.right <= bounds.right + 1 &&
                  box.top >= bounds.top - 1 &&
                  box.bottom <= bounds.bottom + 1),
            };
          },
        ),
      );
      assert.equal(layout.length, 2, "The imported scene has two profiles");
      const [imported, own] = layout;
      assert.equal(imported.name.includes("Creador de Contenido"), true);
      assert.equal(imported.origin, full, "The imported row shows its origin");
      assert.equal(imported.inside, true, "The origin stays inside the row");
      assert.equal(own.origin, null, "Own profiles keep no origin label");
      assert.equal(
        await page
          .getByRole("region", { name: `Creador de Contenido, ${full}` })
          .count(),
        1,
        "The card is named with its origin",
      );
      results.push({ width, height, layout });
    }
    await writeFile(
      join(evidence, "launcher-origin.json"),
      JSON.stringify(results, null, 2),
    );
  } finally {
    if (viewport) await page.setViewportSize(viewport);
  }
}

/** CSS must be exercised by Chromium; jsdom does not evaluate these media rules. */
export async function checkLauncherDensity(
  page: Page,
  base: string,
  evidence: string,
) {
  const viewport = page.viewportSize();
  const results = [];
  try {
    for (const [width, height] of [
      [1440, 900],
      [1280, 800],
      [1280, 720],
    ]) {
      await page.setViewportSize({ width, height });
      await page.goto(`${base}?escena=launcher-base`);
      await page.getByRole("button", { name: /^Lanzador$/ }).click();
      await page.locator(".v-launcher-profiles").waitFor();
      for (const expanded of [false, true]) {
        const sidebar = page.locator(".v-sidebar");
        const current = await sidebar.evaluate(
          (node) => !node.classList.contains("v-sidebar--collapsed"),
        );
        if (current !== expanded)
          await page
            .getByRole("button", {
              name: /^(Plegar|Desplegar) el menú/,
              exact: true,
            })
            .first()
            .click();
        const layout = await page
          .locator(".v-launcher-page")
          .evaluate((node) => {
            const list = node.querySelector<HTMLElement>(
              ".v-launcher-profiles",
            );
            const main = node.closest<HTMLElement>(".v-shell-main");
            if (!list || !main) throw new Error("Launcher layout missing");
            const bounds = list.getBoundingClientRect();
            return {
              overflowX: main.scrollWidth - main.clientWidth,
              listHeight: bounds.height,
              listHidden: list.scrollHeight - list.clientHeight,
              rows: [
                ...list.querySelectorAll<HTMLElement>(
                  ".v-launcher-profile-row",
                ),
              ].map((row) => {
                const box = row.getBoundingClientRect();
                return (
                  box.top >= bounds.top - 1 && box.bottom <= bounds.bottom + 1
                );
              }),
            };
          });
        assert.equal(layout.rows.length, 2, "The fixture has two profiles");
        assert.ok(layout.overflowX <= 1, `Sideways scroll at ${width}`);
        // #2626: la lista no puede quedar aplastada ni con perfiles partidos.
        assert.ok(
          layout.listHidden <= 1 && layout.rows.every(Boolean),
          `Profiles clipped at ${width}x${height} (expanded=${expanded})`,
        );
        results.push({ width, height, expanded, ...layout });
      }
    }
    await checkReorder(page, base);
    await checkTintContrast(page, base);
    await writeFile(
      join(evidence, "launcher-density.json"),
      JSON.stringify(results, null, 2),
    );
  } finally {
    if (viewport) await page.setViewportSize(viewport);
  }
}

/** Arrastrar y el teclado, en un navegador de verdad. */
async function checkReorder(page: Page, base: string) {
  await page.goto(`${base}?escena=launcher-base`);
  await page.getByRole("button", { name: /^Lanzador$/ }).click();
  const names = () =>
    page.locator(".v-launcher-chain li strong").allInnerTexts();
  await page.locator(".v-launcher-grip").first().waitFor();
  const before = await names();
  assert.ok(before.length >= 3, "The fixture profile has three steps");
  await page
    .locator(".v-launcher-grip")
    .first()
    .dragTo(page.locator(".v-launcher-chain li").nth(2));
  assert.deepEqual(await names(), [before[1], before[2], before[0]]);
  await page.getByRole("button", { name: "Descartar", exact: true }).click();
  assert.deepEqual(await names(), before);
  await page
    .getByRole("button", { name: `Bajar ${before[0]}`, exact: true })
    .focus();
  await page.keyboard.press("Enter");
  assert.deepEqual(await names(), [before[1], before[0], before[2]]);
  await page.getByRole("button", { name: "Guardar", exact: true }).waitFor();
}

/** Sobre el color de cada perfil el texto se sigue leyendo. */
async function checkTintContrast(page: Page, base: string) {
  for (const scheme of ["dark", "light"]) {
    await page.goto(`${base}?escena=visual-${scheme}:inicio-carrera`);
    await page.getByRole("button", { name: /^Lanzador$/ }).click();
    await page.locator(".v-launcher-profile-row[data-tint]").first().waitFor();
    const { violations } = await new AxeBuilder({ page })
      .setLegacyMode()
      .include(".v-launcher-profiles")
      .include(".v-launcher-card > header")
      .withRules(["color-contrast"])
      .analyze();
    assert.deepEqual(violations, [], `Contrast on profile tint (${scheme})`);
  }
}
