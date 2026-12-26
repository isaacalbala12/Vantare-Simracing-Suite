import assert from "node:assert/strict";
import { writeFile } from "node:fs/promises";
import { join } from "node:path";
import type { Page } from "playwright-core";
import AxeBuilder from "./axe.ts";
import { openLauncher, openProfilesPanel } from "./nav";

/** CSS must be exercised by Chromium; jsdom does not evaluate these media rules. */
export async function checkLauncherOrigin(
  page: Page,
  base: string,
  evidence: string,
) {
  const viewport = page.viewportSize();
  const results = [];
  const full = "Importado, origen no verificado";
  try {
    for (const [width, height] of [
      [1280, 800],
      [1440, 900],
    ] as const) {
      await page.setViewportSize({ width, height });
      await page.goto(`${base}?escena=visual-light:launcher-importado`);
      await openLauncher(page);
      await openProfilesPanel(page);
      const layout = await page.locator(".v-flyout").evaluate((node) =>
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
      await openLauncher(page);
      await page.locator(".v-launcher-card").waitFor();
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
            const card = node.querySelector<HTMLElement>(".v-launcher-card");
            const main = node.closest<HTMLElement>(".v-shell-main");
            if (!card || !main) throw new Error("Launcher layout missing");
            const page = card.closest<HTMLElement>(".h-page");
            return {
              overflowX: main.scrollWidth - main.clientWidth,
              card: card.getBoundingClientRect().width,
              room: page?.getBoundingClientRect().width ?? 0,
              tall: card.getBoundingClientRect().height,
            };
          });
        assert.ok(layout.overflowX <= 1, `Sideways scroll at ${width}`);
        // La ficha ocupa todo el ancho y no queda aplastada (#2626).
        assert.ok(
          layout.card >= layout.room - 1 && layout.tall > 200,
          `Profile card squashed at ${width}x${height} (expanded=${expanded})`,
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
  await openLauncher(page);
  const names = () =>
    page.locator(".v-launcher-chain li strong").allInnerTexts();
  await page.locator(".v-launcher-grip").first().waitFor();
  const before = await names();
  assert.ok(before.length >= 3, "The fixture profile has three steps");
  // Primero encima: puede desplazar la página y mover las filas.
  await page.locator(".v-launcher-grip").first().hover();
  const third = await page.locator(".v-launcher-chain li").nth(2).boundingBox();
  assert.ok(third, "The third step is on screen");
  await page.mouse.down();
  await page.mouse.move(third.x + 80, third.y + third.height / 2, { steps: 8 });
  // Como una persona: las filas ya se han apartado cuando suelta.
  await page.waitForTimeout(400);
  await page.mouse.up();
  assert.deepEqual(await names(), [before[1], before[2], before[0]]);
  await page.getByRole("button", { name: "Descartar", exact: true }).click();
  assert.deepEqual(await names(), before);
  await page
    .getByRole("button", { name: `Bajar ${before[0]}`, exact: true })
    .focus();
  await page.keyboard.press("Enter");
  assert.deepEqual(await names(), [before[1], before[0], before[2]]);
  await page
    .getByRole("button", { name: "Guardar perfil", exact: true })
    .waitFor();
}

/** Sobre el color de cada perfil el texto se sigue leyendo. */
async function checkTintContrast(page: Page, base: string) {
  for (const scheme of ["dark", "light"]) {
    await page.goto(`${base}?escena=visual-${scheme}:inicio-carrera`);
    await openLauncher(page);
    await openProfilesPanel(page);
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
