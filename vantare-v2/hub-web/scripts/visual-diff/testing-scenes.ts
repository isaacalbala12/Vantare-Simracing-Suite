import type { VisualScene } from "./scenes.ts";

export const testingScenes: Record<string, VisualScene> = {
  "testing-center-base": {
    mock: "testing-tester-community-reference",
    async prepare(page) {
      await page
        .getByRole("navigation", { name: "Navegación principal" })
        .getByRole("button", { name: "Pruebas y novedades", exact: true })
        .click();
      await page
        .getByRole("heading", { name: "¿Qué ha pasado?", exact: true })
        .waitFor();
      await page.mouse.move(600, 890);
    },
  },
};
