import assert from "node:assert/strict";
import { mkdir } from "node:fs/promises";
import { resolve } from "node:path";
import { chromium } from "playwright-core";
import AxeBuilder from "./axe.ts";
import { openRoadmap } from "./nav.ts";
import { webQaPreview } from "./web-qa";

// Capturas y axe de Novedades, en cada estado, tema y tamaño.
const evidence = resolve(
  process.env.VANTARE_HUB_EVIDENCE ?? "test-results/roadmap",
);
await mkdir(evidence, { recursive: true });
const server = await webQaPreview();
const browser = await chromium.launch({
  executablePath: process.env.VANTARE_HUB_BROWSER,
});
const older = "v0.1.0.7-testers.1";
const latest = "v0.1.0.7-testers.2";
/** Estado, escena y las versiones que ya se habían visto. */
const states: [string, string, string[]][] = [
  ["cambios", "roadmap-published", [older]],
  ["uno", "roadmap-published", [latest]],
  ["aldia", "roadmap-published", [older, latest]],
  ["lista", "roadmap-lista", [older]],
  ["vacia", "roadmap-vacia", []],
  ["sinconexion", "roadmap-error", [older]],
  ["error", "roadmap-caido", []],
];
try {
  const origin = server.resolvedUrls?.local[0];
  assert.ok(origin);
  for (const [width, height] of [
    [1440, 900],
    [1280, 720],
  ])
    for (const scheme of ["dark", "light"] as const)
      for (const [name, scene, tags] of states) {
        const context = await browser.newContext({
          viewport: { width, height },
          reducedMotion: "reduce",
          colorScheme: scheme,
        });
        await context.addInitScript(
          (value) => localStorage.setItem("vantare.newsSeen", value),
          JSON.stringify({ at: Date.parse("2026-12-16T19:30:00"), tags }),
        );
        const page = await context.newPage();
        const errors: string[] = [];
        page.on("pageerror", (error) => errors.push(error.message));
        await page.goto(`${origin}?escena=visual-${scheme}:${scene}`);
        await openRoadmap(page);
        await page.locator(".h-news h1").waitFor();
        await page.evaluate(() => document.fonts.ready);
        await page.waitForTimeout(400);
        await page.screenshot({
          path: resolve(
            evidence,
            `novedades-${name}-${width}x${height}-${scheme === "dark" ? "oscuro" : "claro"}.png`,
          ),
        });
        const audit = await new AxeBuilder({ page })
          .include(".h-news")
          .analyze();
        assert.deepEqual(
          audit.violations
            .filter((v) => v.impact === "serious" || v.impact === "critical")
            .map((v) => `${v.id} ${v.nodes.map((n) => n.target).join()}`),
          [],
          `${name} ${scheme}`,
        );
        assert.deepEqual(errors, []);
        await context.close();
      }
} finally {
  await browser.close();
  await new Promise<void>((done) => server.httpServer.close(() => done()));
}
