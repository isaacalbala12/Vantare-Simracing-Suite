import assert from "node:assert/strict";
import { mkdir, writeFile } from "node:fs/promises";
import { resolve } from "node:path";
import { chromium, type Page } from "playwright-core";
import { analysisQaNow } from "../src/mock/analysis-scenes";
import { analysisText as a } from "../src/renderer/i18n/analysis.es";
import { recordingStatusText as t } from "../src/renderer/i18n/recording-status.es";
import { openAnalysis, toRecordings } from "./analysis-open.ts";
import { axeClassic } from "./axe-classic";
import { press, visible } from "./wait-for";
import { webQaPreview } from "./web-qa";

const scenes = [
  "idle",
  "recording",
  "recordingPreviousDay",
  "quotaUnmet",
  "degraded",
  "stopped",
  "folderUnusable",
  "limit",
  "disabled",
  "unavailable",
  "pendingOff",
  "pendingOn",
] as const;

export async function checkRecordingStatus(
  page: Page,
  base: string,
  output: string,
) {
  await mkdir(output, { recursive: true });
  await page.clock.setFixedTime(analysisQaNow);
  const results = [];
  for (const width of [1280, 900]) {
    for (const scheme of ["dark", "light"] as const) {
      for (const scene of scenes) {
        const name = `${scene}-${scheme}-${width}`;
        console.log(name);
        await openAnalysis(page, base, `status-${scene}`, {
          width,
          theme: scheme,
          height: 800,
        });
        await toRecordings(page);
        // El estado va bajo la cabecera de Grabaciones; sin nada raro, solo se oye.
        const indicator = page.locator(".h-an-status[data-kind], [data-kind]");
        const kind = scene === "recordingPreviousDay" ? "recording" : scene;
        if (kind === "idle")
          assert.equal(await indicator.getByText(t.idle).count(), 1);
        else await visible(indicator.getByText(t[kind], { exact: true }));
        if (scene === "recordingPreviousDay")
          await visible(indicator.getByText(/^Empezó el 16 nov/));
        if (scene === "folderUnusable") {
          // Se dice una vez, donde irían las grabaciones.
          await visible(
            page.getByRole("heading", { name: t.folderUnusable, exact: true }),
          );
          assert.equal(
            await page.getByText(t.folderUnusableHelp, { exact: true }).count(),
            1,
          );
        }
        if (scene === "quotaUnmet")
          await visible(indicator.getByText(t.quotaUnmetHelp, { exact: true }));
        if (scene === "pendingOff" || scene === "pendingOn") {
          await visible(indicator.getByRole("button", { name: a.undo }));
          assert.equal(await page.getByText(a.off, { exact: true }).count(), 0);
        }
        if (scene === "limit") {
          await visible(page.getByText(t.pruneTitle(3), { exact: true }));
          await visible(indicator.getByText(t.limitHelp, { exact: true }));
        }
        // Axe clásico (ver axe-classic.ts): falla si el contexto tiene iframes.
        const report = await axeClassic(page, [".v-shell"]);
        results.push({ name, violations: report.violations });
        assert.deepEqual(report.violations, [], name);
        if (process.env.ANALYSIS_SHOTS === "1")
          await page.screenshot({ path: resolve(output, `${name}.png`) });
        if (scene === "limit") {
          const see = page.getByRole("button", { name: t.seePrune });
          await see.focus();
          await page.keyboard.press("Enter");
          await page.waitForFunction(() =>
            document.activeElement?.parentElement?.querySelector(
              ".v-an-prune-list",
            ),
          );
          assert.equal(
            await page.locator(".v-an-prune-list li:visible").count(),
            3,
          );
          // La cuota va escrita una vez, en la cabecera.
          await visible(page.getByText(t.quota(200, 5_000_000_000)));
          await press(page.getByRole("button", { name: t.acknowledge }));
          await page
            .getByText(t.pruneTitle(3), { exact: true })
            .waitFor({ state: "hidden" });
          await press(page.locator(".v-notification-bell"));
          await visible(page.getByText(t.notification, { exact: true }));
          await visible(page.getByText(t.notice(3), { exact: true }));
          await page.keyboard.press("Escape");
        }
      }
    }
  }
  // Los tres momentos sin vueltas que enseñar también pasan por axe.
  for (const scheme of ["dark", "light"] as const) {
    for (const [scene, title] of [
      ["opening", a.opening],
      ["locked", a.lockedTitle],
      ["unreadable", a.unreadableTitle],
    ] as const) {
      const name = `${scene}-${scheme}`;
      console.log(name);
      await openAnalysis(page, base, scene, {
        width: 1280,
        theme: scheme,
        height: 800,
      });
      await visible(page.getByRole("heading", { level: 1, name: title }));
      const report = await axeClassic(page, [".v-shell"]);
      results.push({ name, violations: report.violations });
      assert.deepEqual(report.violations, [], name);
      if (process.env.ANALYSIS_SHOTS === "1")
        await page.screenshot({ path: resolve(output, `${name}.png`) });
    }
  }
  await writeFile(
    resolve(output, "axe-summary.json"),
    JSON.stringify(results, null, 2),
  );
}

if (import.meta.main) {
  const server = await webQaPreview();
  try {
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
      await checkRecordingStatus(
        await context.newPage(),
        base,
        resolve("test-results/web/analysis-recording-status"),
      );
    } finally {
      await browser.close();
    }
  } finally {
    await server.close();
  }
}
