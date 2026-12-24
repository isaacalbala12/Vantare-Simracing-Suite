import { homeScenes as states } from "../../src/mock/home-scenes.ts";
import type { VisualScene } from "./scenes.ts";

/** Todos los estados de Inicio con la maqueta A, a las 19:35 de Madrid. */
export const homeScenes: Record<string, VisualScene> = Object.fromEntries(
  states.map((scene) => [
    scene,
    {
      mock: scene,
      async prepare(page) {
        await page.clock.install({ time: new Date("2026-10-08T17:35:00Z") });
        await page.locator('[data-nav="home"]').click();
        await page.locator(".h-head h1").waitFor();
        await page.locator(".h-loading").waitFor({ state: "detached" });
      },
    } satisfies VisualScene,
  ]),
);
