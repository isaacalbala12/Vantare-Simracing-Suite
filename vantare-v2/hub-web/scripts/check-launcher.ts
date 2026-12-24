/**
 * Solo las comprobaciones de Chromium del Lanzador (las mismas que web-a11y).
 *   bun scripts/check-launcher.ts <carpeta> [--solo=Texto]
 */
import { mkdir } from "node:fs/promises";
import { resolve } from "node:path";
import { chromium } from "playwright-core";
import {
  checkLauncherDensity,
  checkLauncherOrigin,
} from "./check-launcher-density.ts";
import { checkResidentAnswer } from "./check-resident-answer.ts";
import { checkResidentControls } from "./check-resident-control.ts";
import { checkResidentRemoval } from "./check-resident-removal.ts";
import { checkResidentResults } from "./check-resident-results.ts";
import { checkResidentReview } from "./check-resident-review.ts";
import { checkSidebarProfiles } from "./check-sidebar-profiles.ts";
import { webQaPreview } from "./web-qa";

const evidence = resolve(process.argv[2] ?? "test-results/check-launcher");
const only = process.argv.find((a) => a.startsWith("--solo="))?.slice(7) ?? "";
await mkdir(evidence, { recursive: true });
const server = await webQaPreview();
const base = server.resolvedUrls?.local[0] ?? "";
const browser = await chromium.launch();
const checks = {
  checkLauncherDensity,
  checkLauncherOrigin,
  checkSidebarProfiles,
  checkResidentControls,
  checkResidentRemoval,
  checkResidentResults,
  checkResidentAnswer,
  checkResidentReview,
};
for (const [name, check] of Object.entries(checks)) {
  if (!name.includes(only)) continue;
  const context = await browser.newContext({
    viewport: { width: 1440, height: 1000 },
  });
  const page = await context.newPage();
  page.setDefaultTimeout(8000);
  try {
    await check(page, base, evidence);
    console.log(`OK ${name}`);
  } catch (error) {
    console.log(`FALLA ${name}: ${String(error).slice(0, 700)}`);
    process.exitCode = 1;
  } finally {
    await context.close();
  }
}
await browser.close();
await new Promise<void>((done) => server.httpServer.close(() => done()));
