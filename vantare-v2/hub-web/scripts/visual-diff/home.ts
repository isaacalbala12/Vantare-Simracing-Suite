import { homeScenes as states } from "../../src/mock/home-scenes.ts";
import type { VisualScene } from "./scenes.ts";

/** Cuánto adelanta el reloj cada estado una vez el Hub ya enseña la carrera. */
const later: Record<string, string> = {
  "inicio-ultimo": "24:28",
  "inicio-empezado": "27:30",
};

/** Todos los estados de Inicio, a las 19:35 de Madrid. */
export const homeScenes: Record<string, VisualScene> = Object.fromEntries(
  states.map((scene) => [
    scene,
    {
      mock: scene,
      async prepare(page) {
        await page.clock.install({ time: new Date("2026-10-08T17:35:00Z") });
        // Los relojes ya en marcha vuelven a leer la hora, como al despertar.
        await page.evaluate(() =>
          document.dispatchEvent(new Event("visibilitychange")),
        );
        await page.locator('[data-nav="home"]').click();
        await page.locator(".h-home").waitFor();
        const jump = later[scene];
        if (jump) await page.clock.fastForward(jump);
      },
    } satisfies VisualScene,
  ]),
);
