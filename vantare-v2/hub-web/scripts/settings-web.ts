import assert from "node:assert/strict";
import { mkdir, writeFile } from "node:fs/promises";
import { resolve } from "node:path";
import { chromium } from "playwright-core";
import { t } from "../src/renderer/i18n/es";
import AxeBuilder from "./axe.ts";
import { toggleTheme } from "./nav.ts";
import { until } from "./wait-for.ts";
import { webQaPreview } from "./web-qa";

const evidence = resolve(
  process.env.VANTARE_HUB_EVIDENCE ?? "test-results/settings",
);
await mkdir(evidence, { recursive: true });
const server = await webQaPreview();
const browser = await chromium.launch();
try {
  const context = await browser.newContext({
    viewport: { width: 1440, height: 900 },
    reducedMotion: "reduce",
  });
  const page = await context.newPage();
  page.setDefaultTimeout(15000);
  const errors: string[] = [];
  page.on("pageerror", (error) => errors.push(error.message));
  async function open(scene: string) {
    await page.goto(`${server.resolvedUrls?.local[0]}?escena=${scene}`);
    await page
      .getByRole("switch", { name: "Empezar minimizado", exact: true })
      .waitFor();
    await page.evaluate(() => document.fonts.ready);
  }
  await open("ajustes-base");
  const help = page.getByRole("tab", {
    name: t("settings.help"),
    exact: true,
  });
  await help.click();
  assert.equal(await help.getAttribute("aria-selected"), "true");
  await page.getByText("Informe para soporte", { exact: true }).waitFor();
  await page
    .getByRole("tab", { name: t("settings.general"), exact: true })
    .click();
  await page
    .getByRole("switch", { name: "Empezar minimizado", exact: true })
    .waitFor();
  const minimized = page.getByRole("switch", {
    name: "Empezar minimizado",
    exact: true,
  });
  await minimized.click();
  await until(
    async () => (await minimized.getAttribute("aria-checked")) === "true",
    5000,
    "confirmed minimized setting",
  );
  await page.getByRole("heading", { name: "General", exact: true }).focus();
  await page.keyboard.press("Control+=");
  const zoom = () => page.evaluate(() => document.documentElement.style.zoom);
  await until(async () => (await zoom()) === "1.1", 5000, "zoom confirmation");
  await page.keyboard.press("Control+0");
  await until(async () => (await zoom()) === "1", 5000, "zoom reset");
  await page.keyboard.press("Control+Alt+b");
  await page.keyboard.press("Control+k");
  await page
    .getByRole("combobox", { name: "Buscar o ejecutar un comando" })
    .fill("Cambiar tema");
  await page.keyboard.press("ArrowDown");
  await page.keyboard.press("Enter");
  await page.getByRole("dialog").waitFor({ state: "hidden" });
  await until(
    async () =>
      (await page.evaluate(() => document.documentElement.dataset.scheme)) ===
      "light",
    5000,
    "command works with rail collapsed",
  );
  await page.keyboard.press("Control+Alt+b");
  const reports = [];
  for (const scheme of ["light", "dark"]) {
    if (
      (await page.evaluate(() => document.documentElement.dataset.scheme)) !==
      scheme
    )
      await toggleTheme(page);
    await until(
      async () =>
        (await page.evaluate(() => document.documentElement.dataset.scheme)) ===
        scheme,
      5000,
      "scheme confirmed",
    );
    await page.evaluate(() => document.fonts.ready);
    const report = await new AxeBuilder({ page })
      .withTags(["wcag2a", "wcag2aa", "wcag21aa"])
      .analyze();
    reports.push({ screen: "general", scheme, violations: report.violations });
    await page.screenshot({ path: resolve(evidence, `general-${scheme}.png`) });
    assert.deepEqual(report.violations, [], `General/${scheme}`);
  }
  await page.getByRole("tab", { name: "Apariencia", exact: true }).click();
  await page.getByRole("radio", { name: "Lirio", exact: true }).click();
  await until(
    async () =>
      (await page.evaluate(() => document.documentElement.dataset.palette)) ===
      "iris",
    5000,
    "palette confirmation",
  );
  await page.getByRole("button", { name: "Claro", exact: true }).click();
  await until(
    async () =>
      (await page.evaluate(() => document.documentElement.dataset.scheme)) ===
      "light",
    5000,
    "light confirmation",
  );
  const slider = page.getByRole("slider", { name: "Contraste", exact: true });
  await slider.focus();
  await page.keyboard.press("ArrowRight");
  await until(
    async () => (await slider.getAttribute("aria-valuenow")) === "101",
    5000,
    "slider commit",
  );
  await page
    .getByRole("group", { name: "Letra", exact: true })
    .getByRole("button", { name: "Arial", exact: true })
    .click();
  await until(
    async () =>
      await page.evaluate(() =>
        document.documentElement.style
          .getPropertyValue("--font-sans")
          .startsWith("Arial"),
      ),
    5000,
    "font confirmation",
  );
  await page.screenshot({ path: resolve(evidence, "appearance-light.png") });
  const appearance = await new AxeBuilder({ page })
    .withTags(["wcag2a", "wcag2aa", "wcag21aa"])
    .analyze();
  reports.push({
    screen: "appearance",
    scheme: "light",
    violations: appearance.violations,
  });
  await writeFile(
    resolve(evidence, "axe.json"),
    JSON.stringify(reports, null, 2),
  );
  assert.deepEqual(appearance.violations, [], "Appearance");
  await open("ajustes-con-diseno");
  await page.getByRole("tab", { name: "En pista", exact: true }).click();
  await page.getByRole("radio", { name: "Ahorro", exact: true }).click();
  await until(
    async () =>
      (await page
        .getByRole("radio", { name: "Ahorro", exact: true })
        .getAttribute("aria-checked")) === "true",
    5000,
    "performance saved",
  );
  for (const scheme of ["light", "dark"]) {
    if (
      (await page.evaluate(() => document.documentElement.dataset.scheme)) !==
      scheme
    )
      await toggleTheme(page);
    await until(
      async () =>
        (await page.evaluate(() => document.documentElement.dataset.scheme)) ===
        scheme,
      5000,
      "scheme saved",
    );
    const report = await new AxeBuilder({ page })
      .withTags(["wcag2a", "wcag2aa", "wcag21aa"])
      .analyze();
    reports.push({
      screen: "performance",
      scheme,
      violations: report.violations,
    });
    assert.deepEqual(report.violations, []);
    await page.screenshot({
      path: resolve(evidence, `performance-${scheme}.png`),
    });
  }
  await page.getByRole("tab", { name: "Atajos", exact: true }).click();
  await page.getByText("Ctrl Alt F8", { exact: true }).waitFor();
  for (const scheme of ["dark", "light"]) {
    if (
      (await page.evaluate(() => document.documentElement.dataset.scheme)) !==
      scheme
    )
      await toggleTheme(page);
    await until(
      async () =>
        (await page.evaluate(() => document.documentElement.dataset.scheme)) ===
        scheme,
      5000,
      "scheme saved",
    );
    const report = await new AxeBuilder({ page })
      .withTags(["wcag2a", "wcag2aa", "wcag21aa"])
      .analyze();
    reports.push({
      screen: "shortcuts",
      scheme,
      violations: report.violations,
    });
    assert.deepEqual(report.violations, []);
    await page.screenshot({
      path: resolve(evidence, `shortcuts-${scheme}.png`),
    });
  }
  await writeFile(
    resolve(evidence, "axe.json"),
    JSON.stringify(reports, null, 2),
  );
  // La copia sin instalar.
  await open("ajustes-conflicto");
  await page.getByRole("tab", { name: "Versión y ayuda", exact: true }).click();
  await page
    .getByText("Esta copia no se actualiza sola", { exact: true })
    .waitFor();
  const restart = () =>
    page.getByRole("button", { name: "Reiniciar e instalar", exact: true });
  assert.equal(await restart().count(), 0);
  await page.screenshot({ path: resolve(evidence, "updates-development.png") });
  await open("actualizacion-lista");
  await page.getByRole("tab", { name: "Versión y ayuda", exact: true }).click();
  await restart().waitFor();
  const updateReport = await new AxeBuilder({ page })
    .withTags(["wcag2a", "wcag2aa", "wcag21aa"])
    .analyze();
  assert.deepEqual(updateReport.violations, []);
  reports.push({
    screen: "updates",
    scheme: "dark",
    violations: updateReport.violations,
  });
  await page.screenshot({ path: resolve(evidence, "updates-ready.png") });
  await restart().click();
  await writeFile(
    resolve(evidence, "axe.json"),
    JSON.stringify(reports, null, 2),
  );
  for (const scene of ["ajustes-conflicto", "ajustes-error"]) {
    await open(scene);
    await minimized.click();
    await page
      .getByRole("alert")
      .filter({ hasText: "No se ha podido guardar. Se queda como estaba." })
      .waitFor();
    await until(
      async () => (await minimized.getAttribute("aria-checked")) === "false",
      5000,
      `${scene}: vuelve a lo guardado`,
    );
  }
  await open("ajustes-protegidos");
  await page
    .getByText("Tus ajustes no se pueden cambiar ahora", { exact: true })
    .waitFor();
  assert.equal(await minimized.isDisabled(), true);
  await page.screenshot({ path: resolve(evidence, "protected.png") });
  await page.goto(
    `${server.resolvedUrls?.local[0]}?escena=componentes-incompatibles`,
  );
  await page
    .getByRole("alert")
    .filter({ hasText: "Componentes incompatibles" })
    .waitFor();
  assert.equal(await page.getByRole("switch").count(), 0);
  assert.deepEqual(errors, []);
  await writeFile(
    resolve(evidence, "settings.json"),
    JSON.stringify(
      {
        passed: true,
        save: true,
        zoom: true,
        theme: true,
        commandWithCollapsedRail: true,
        updates: true,
        performance: true,
        shortcuts: true,
        revertsOnFailure: true,
        protected: true,
        errors,
      },
      null,
      2,
    ),
  );
} finally {
  await browser.close();
  await new Promise<void>((done, reject) =>
    server.httpServer.close((error) => (error ? reject(error) : done())),
  );
}
