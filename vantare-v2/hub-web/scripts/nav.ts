import type { Page } from "playwright-core";

/** Abre una pantalla desde el menú, como la persona. */
export async function openRoadmap(page: Page) {
  await page.getByRole("button", { name: "Pruebas y novedades" }).click();
  const news = page.getByRole("button", { name: "Novedades", exact: true });
  // Sin acceso a Pruebas, la entrada del menú ya es la de Novedades.
  if (await news.count()) await news.click();
}
export const foldName = /^(Plegar|Desplegar) el menú/;
