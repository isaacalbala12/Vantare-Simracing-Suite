import type { Page } from "playwright-core";

/** Abre una pantalla desde el menú, como la persona. */
export async function openRoadmap(page: Page) {
  await page.getByRole("button", { name: "Pruebas y novedades" }).click();
  const news = page.getByRole("button", { name: "Novedades", exact: true });
  // Sin acceso a Pruebas, la entrada del menú ya es la de Novedades.
  if (await news.count()) await news.click();
}
export const foldName = /^(Plegar|Desplegar) el menú/;
/** El botón de claro u oscuro ya no está en el menú: se cambia desde Ctrl K. */
export async function toggleTheme(page: Page) {
  await page.keyboard.press("Control+k");
  await page.locator("[data-command-palette]").fill("claro u oscuro");
  const row = page.getByRole("option", {
    name: /^Cambiar tema claro u oscuro/,
  });
  await row.waitFor();
  await page.waitForFunction(
    () =>
      document
        .querySelector('[role="option"][data-highlighted]')
        ?.getAttribute("aria-disabled") !== "true",
  );
  await page.keyboard.press("Enter");
  await page.locator("[data-command-palette]").waitFor({ state: "detached" });
}
/** Por debajo de 1280 (nunca en el Hub real) el menú se pliega para medir. */
export async function foldMenu(page: Page) {
  await page.locator(".v-sidebar").waitFor();
  if (!(await page.locator(".v-sidebar--collapsed").count()))
    await page.keyboard.press("Control+b");
  await page.locator(".v-sidebar--collapsed").waitFor();
}
