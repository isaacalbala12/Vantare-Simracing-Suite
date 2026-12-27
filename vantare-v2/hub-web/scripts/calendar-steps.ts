import type { Page } from "playwright-core";

/** Pasos del Calendario que comparten los guiones de Chromium. */
/**
 * La hora del horario de las escenas; con la de hoy saldría caducado. Va antes
 * de abrir la página: el Hub solo vuelve a mirar la hora al cambiar de minuto.
 */
export async function calendarTime(page: Page) {
  await page.clock.setFixedTime(new Date("2026-10-08T17:47:13Z"));
}
export async function openCalendar(page: Page) {
  await calendarTime(page);
  await page
    .getByRole("navigation", { name: "Navegación principal" })
    .getByRole("button", { name: "Calendario", exact: true })
    .click();
  await page.locator(".v-cal-panel").waitFor();
}
export async function openAgendaFull(
  page: Page,
  span: "Día" | "Semana" | "Mes",
) {
  await openCalendar(page);
  await page.getByRole("tab", { name: "Semana y mes", exact: true }).click();
  await page.getByRole("button", { name: span, exact: true }).click();
  await page
    .getByRole("button", { name: "Pantalla completa", exact: true })
    .click();
  await page.locator(".v-cal-full").waitFor();
}
