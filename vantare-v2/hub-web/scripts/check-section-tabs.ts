import assert from "node:assert/strict";
import type { Browser, Page } from "playwright-core";
import { analysisQaNow } from "../src/mock/analysis-scenes";
import { openRoadmap } from "./nav.ts";
import { until } from "./wait-for";

/**
 * Issue 2896: ningún apartado de una sección queda oculto e inalcanzable.
 *
 * Build web + mock + Chromium (layout real; jsdom no lo tiene). Las pestañas van
 * en vertical en el menú de sección; con pantalla estrecha el menú se abre
 * flotando desde el icono. El menú no arrastra la ventana (#2854). Sin esperas
 * fijas: sondeos con plazo.
 */
const AJUSTES = [
  "Cuenta",
  "General",
  "Apariencia",
  "Rendimiento en pista",
  "Atajos",
  "Actualizaciones",
  "Privacidad",
  "Diagnóstico",
] as const;
interface Caso {
  ventana: readonly [number, number];
  /** Zoom automático que aplica el Hub a ese tamaño (window-zoom.ts). */
  zoom: string;
}
const CASOS: readonly Caso[] = [
  { ventana: [1280, 720], zoom: "1" },
  { ventana: [1440, 1000], zoom: "1" },
  // 1366×768 y 1280×800 al 125 % de Windows: el Hub baja solo al 90 %.
  { ventana: [1093, 583], zoom: "0.9" },
  { ventana: [1024, 592], zoom: "0.9" },
];
const nombre = (caso: Caso) => caso.ventana.join("×");

/** Con el menú plegado, el icono de la sección abierta lo enseña. */
async function abrirMenu(page: Page) {
  if (await page.locator(".v-menu").isVisible()) return;
  await page.locator(".v-rail [aria-current=page]").click();
  await page.locator(".v-menu").waitFor();
}

/** Pestañas que se ven enteras y reciben el clic en su centro. */
function alcanzables(page: Page) {
  return page.evaluate(() => {
    const list = document.querySelector(".v-section-tab-list");
    const body = document.querySelector(".v-menu-body");
    if (!list || !body) return [];
    const bounds = body.getBoundingClientRect();
    return [...list.querySelectorAll<HTMLElement>('[role="tab"]')]
      .filter((tab) => {
        const box = tab.getBoundingClientRect();
        const style = getComputedStyle(tab);
        const hit = document.elementFromPoint(
          box.left + box.width / 2,
          box.top + box.height / 2,
        );
        return (
          style.opacity !== "0" &&
          style.visibility !== "hidden" &&
          style.pointerEvents !== "none" &&
          box.top >= bounds.top - 1 &&
          box.bottom <= bounds.bottom + 1 &&
          !!hit &&
          tab.contains(hit)
        );
      })
      .map((tab) => tab.textContent?.trim() ?? "");
  });
}

/** Ninguna pestaña se sale del menú a lo ancho. */
async function sinSolapes(page: Page, label: string) {
  const overlap = await page.evaluate(() => {
    const row = document.querySelector(".v-menu");
    const list = document.querySelector(".v-section-tab-list");
    if (!row || !list) return null;
    return (
      list.getBoundingClientRect().right - row.getBoundingClientRect().right
    );
  });
  assert.ok(overlap !== null, `${label}: falta el menú o la lista`);
  assert.ok(
    overlap <= 0,
    `${label}: las pestañas se salen del menú (${overlap.toFixed(1)} px)`,
  );
}

/** La pestaña se ve entera y recibe el clic, desplazando el menú si hace falta. */
async function alcanzable(page: Page, name: string) {
  await page
    .getByRole("tab", { name, exact: true })
    .scrollIntoViewIfNeeded({ timeout: 5000 });
  return (await alcanzables(page)).includes(name);
}

function region(page: Page, selector: string) {
  return page
    .locator(selector)
    .first()
    .evaluate((start) => {
      for (let node: Element | null = start; node; node = node.parentElement) {
        const value =
          getComputedStyle(node).getPropertyValue("-webkit-app-region");
        if (value === "drag" || value === "no-drag") return value;
      }
      return "none";
    });
}

async function abrirAjustes(browser: Browser, base: string, caso: Caso) {
  const [width, height] = caso.ventana;
  const context = await browser.newContext({
    viewport: { width, height },
    reducedMotion: "reduce",
  });
  const page = await context.newPage();
  await page.goto(`${base}?escena=visual-dark:inicio-base`);
  await page.locator(".v-sidebar").waitFor();
  await page.getByRole("button", { name: "Ajustes", exact: true }).click();
  await page
    .locator(".v-rail [data-nav=settings][aria-current=page]")
    .waitFor();
  await abrirMenu(page);
  await page.getByRole("tablist", { name: "Ajustes" }).waitFor();
  await until(
    async () => (await page.locator(".v-menu [role=tab]").count()) === 8,
    5000,
    "8 pestañas de Ajustes",
  );
  return { context, page };
}

async function casoAjustes(browser: Browser, base: string, caso: Caso) {
  const label = nombre(caso);
  const { context, page } = await abrirAjustes(browser, base, caso);
  try {
    const zoom = await page.evaluate(
      () => getComputedStyle(document.documentElement).zoom,
    );
    assert.equal(zoom, caso.zoom, `${label}: zoom de la interfaz`);
    const tabs = (
      await page.locator(".v-menu [role=tab]").allTextContents()
    ).map((text) => text.trim());
    assert.deepEqual(tabs, AJUSTES, `${label}: pestañas de Ajustes del mock`);
    await sinSolapes(page, label);
    assert.equal(
      await page.getByRole("tab", { selected: true }).textContent(),
      "General",
      `${label}: General elegida al abrir Ajustes`,
    );
    for (const name of AJUSTES)
      assert.ok(await alcanzable(page, name), `${label}: «${name}» no se ve`);
    // La lista solo contiene pestañas.
    assert.equal(
      await page
        .getByRole("tablist", { name: "Ajustes" })
        .evaluate((list) =>
          [...list.querySelectorAll("button")].every(
            (node) => node.getAttribute("role") === "tab",
          ),
        ),
      true,
      `${label}: la tablist solo contiene pestañas`,
    );
    // Ratón: pulsar cada pestaña. Plegado, elegir cierra el menú.
    // «Cuenta» abre su pantalla: se comprueba aparte, al final.
    const quedan = AJUSTES.slice(1);
    for (const name of [...quedan, ...[...quedan].reverse()]) {
      await abrirMenu(page);
      const tab = page.getByRole("tab", { name, exact: true });
      await tab.click({ timeout: 5000 });
      // El menú se ha cerrado con el clic: la elegida está, pero escondida.
      const chosen = page.getByRole("tab", {
        name,
        exact: true,
        includeHidden: true,
      });
      await until(
        async () => (await chosen.getAttribute("aria-selected")) === "true",
        5000,
        `${label}: el clic selecciona «${name}»`,
      );
    }
    // Teclado: Fin y las flechas recorren las pestañas y la enfocada se ve.
    await abrirMenu(page);
    await page.getByRole("tab", { selected: true }).focus();
    const keys = [
      ["End", "Diagnóstico"],
      ...quedan
        .slice(0, -1)
        .reverse()
        .map((tab) => ["ArrowUp", tab] as const),
      ...quedan.slice(1).map((tab) => ["ArrowDown", tab] as const),
    ] as const;
    for (const [key, tab] of keys) {
      await page.keyboard.press(key);
      const target = page.getByRole("tab", { name: tab, exact: true });
      await until(
        () => target.evaluate((node) => node === document.activeElement),
        5000,
        `${label}: ${key} enfoca «${tab}»`,
      );
      assert.ok(
        (await alcanzables(page)).includes(tab),
        `${label}: ${key} deja «${tab}» enfocada pero oculta`,
      );
    }
    // Arrastre (#2854): la barra de arriba sí; el menú no.
    assert.equal(await region(page, ".v-titlebar"), "drag", label);
    assert.notEqual(await region(page, ".v-menu [role=tab]"), "drag", label);
    // Subir desde «General» abre Cuenta y el foco se queda en su menú.
    await abrirMenu(page);
    await page.getByRole("tab", { name: "General", exact: true }).focus();
    await page.keyboard.press("ArrowUp");
    await page.locator(".v-cuenta").waitFor({ state: "attached" });
    if (await page.locator(".v-menu").isVisible())
      await until(
        () =>
          page.evaluate(
            () =>
              document.activeElement?.getAttribute("aria-current") === "page" &&
              document.activeElement.textContent?.trim() === "Cuenta",
          ),
        5000,
        `${label}: el foco sigue en «Cuenta»`,
      );
    return { caso: label, pestanas: tabs.length };
  } finally {
    await context.close();
  }
}

/** A1 en las demás pantallas con pestañas: nada oculto ni solapado. */
const PANTALLAS = [
  {
    pantalla: "Studio",
    escena: "visual-dark:inicio-base",
    nav: "studio",
  },
  { pantalla: "Launcher", escena: "visual-dark:inicio-base", nav: "launcher" },
  { pantalla: "Roadmap", escena: "visual-dark:roadmap-base", nav: "home" },
  {
    pantalla: "Calendario",
    escena: "visual-dark:calendar-reference",
    nav: "calendar",
  },
  {
    pantalla: "Testing",
    escena: "visual-dark:testing-reference",
    nav: "home",
  },
  { pantalla: "Análisis", escena: "analysis-qa-lost-part" },
] as const;

async function otrasPantallas(browser: Browser, base: string) {
  const out = [];
  for (const ventana of [
    [1280, 720],
    [1280, 900],
    [1440, 1000],
  ] as const)
    for (const item of PANTALLAS) {
      const label = `${item.pantalla} ${ventana.join("×")}`;
      const context = await browser.newContext({
        viewport: { width: ventana[0], height: ventana[1] },
        reducedMotion: "reduce",
      });
      const page = await context.newPage();
      try {
        if (!("nav" in item)) await page.clock.setFixedTime(analysisQaNow);
        await page.goto(`${base}?escena=${item.escena}`);
        await page.locator(".v-titlebar").waitFor();
        if ("nav" in item) {
          await page.locator(`button[data-nav=${item.nav}]`).click();
          await page
            .locator(`button[data-nav=${item.nav}][aria-current=page]`)
            .waitFor();
          if (item.pantalla === "Roadmap") await openRoadmap(page);
          if (item.pantalla === "Testing")
            await page.locator('[data-menu="testing"]').click();
        }
        // La escena arranca en Ajustes: sus pestañas se van al montar la otra.
        // Análisis llega solo: esperar su pestaña, no la ausencia de las otras,
        // que se cumple también antes de que Ajustes se haya montado.
        if (!("nav" in item))
          await page
            .getByRole("tab", { name: "Vueltas", includeHidden: true })
            .waitFor({ state: "attached" });
        await page
          .locator('.v-menu [data-tab-id="account"]')
          .waitFor({ state: "detached" });
        await page
          .locator(".v-menu [role=tab]")
          .first()
          .waitFor({ state: "attached" });
        // Studio entra con el menú plegado si no hay sitio.
        if (item.pantalla === "Studio")
          await page.locator(".v-studio-focus").waitFor();
        await abrirMenu(page);
        const tabs = (
          await page.locator(".v-menu [role=tab]").allTextContents()
        ).map((text) => text.trim());
        for (const name of tabs)
          assert.ok(
            await alcanzable(page, name),
            `${label}: «${name}» queda oculta`,
          );
        await sinSolapes(page, label);
        out.push({ pantalla: label, pestanas: tabs.length });
      } finally {
        await context.close();
      }
    }
  return out;
}

export async function checkSectionTabs(page: Page, base: string) {
  const browser = page.context().browser();
  assert.ok(browser, "checkSectionTabs necesita el navegador de Playwright");
  const casos = [];
  for (const caso of CASOS) casos.push(await casoAjustes(browser, base, caso));
  return { casos, otras: await otrasPantallas(browser, base) };
}
