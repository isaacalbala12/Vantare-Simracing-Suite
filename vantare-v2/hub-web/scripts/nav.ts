import type { Page } from "playwright-core";
import { until } from "./wait-for.ts";

/** Abre una pantalla desde el menú, como la persona. */
export async function openRoadmap(page: Page) {
  const home = page.locator('[data-nav="home"]');
  await home.click();
  const news = page.locator('[data-menu="roadmap"]');
  // Con el menú plegado, el icono de la sección abierta lo enseña.
  if (!(await news.isVisible())) await home.click();
  await news.click();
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
/** Un apartado de la sección abierta; plegado, antes se abre el menú flotante. */
export async function sectionTab(page: Page, name: string) {
  const tab = page.getByRole("tab", {
    name,
    exact: true,
    includeHidden: true,
  });
  await tab.waitFor({ state: "attached" });
  await openSectionMenu(page);
  await tab.click();
  // Elegido el apartado, el menú flotante no se queda tapando la pantalla.
  await page
    .locator(".v-sidebar[data-floating]")
    .waitFor({ state: "detached" });
}
/** Con el menú de sección plegado, lo abre flotando. */
export async function openSectionMenu(page: Page) {
  if (!(await page.locator(".v-menu").isVisible()))
    await page.locator(".v-rail [aria-expanded]").click();
}
/** La pantalla está montada: su pestaña existe, aunque el menú esté plegado. */
export async function tabReady(page: Page, name: string) {
  await page
    .getByRole("tab", { name, exact: true, includeHidden: true })
    .waitFor({ state: "attached" });
}
/** El Lanzador entra por el resumen: a la ficha se va al apartado «Perfiles».
 * Con las flechas, que no abren su panel flotante. */
export async function openLauncher(page: Page) {
  await page.getByRole("button", { name: /^Lanzador$/ }).click();
  await tabReady(page, "Resumen");
  await openSectionMenu(page);
  const profiles = page.getByRole("tab", { name: "Perfiles", exact: true });
  // La ventana de una pregunta coge el foco al abrirse y puede llevarse la
  // flecha: se repite hasta que el apartado está elegido.
  await until(
    async () => {
      await page
        .getByRole("tab", { name: "Resumen", exact: true })
        .press("ArrowDown");
      return (await profiles.getAttribute("aria-selected")) === "true";
    },
    10000,
    "apartado «Perfiles» del Lanzador",
  );
}
/** Dentro de un perfil la lista solo está en el panel flotante «Perfiles». */
export async function openProfilesPanel(page: Page) {
  await openSectionMenu(page);
  await page.getByRole("tab", { name: "Perfiles", exact: true }).click();
  await page.locator(".v-flyout .v-launcher-profiles").waitFor();
}
