// Comprobaciones de Estrategia (maqueta A) en Chromium: accesibilidad, sin
// desbordar, el plan entero a la vista y que lo principal se pueda hacer.
// Los PNG solo se escriben si se pasa `evidence`; no se comparan.
import assert from "node:assert/strict";
import { mkdir } from "node:fs/promises";
import { resolve } from "node:path";
import type { Locator, Page } from "playwright-core";
import type { HostToUi, UiToHost } from "../src/contract/generated/contract";
import { axeClassic } from "./axe-classic";
import { press, pressKey, until, visible } from "./wait-for";

type Scheme = "dark" | "light";
type Shot = (name: string) => Promise<void>;
const button = (page: Page, name: string) =>
  page.getByRole("button", { name, exact: true });
const tab = (page: Page, name: string) =>
  page.getByRole("tab", { name, exact: true });
const heading = (page: Page, name: string | RegExp) =>
  visible(page.getByRole("heading", { name }));
const headline = /(vueltas|vuelta)\.$/;
const PLAN_ORDER = [
  "⋯Más acciones de archivo",
  "Exportar plan",
  "Comparar planes",
  "Calcular de nuevo",
  "Aceptar propuesta",
  "Estrategia",
  "Arrastra la parada",
  "Parada 1, vuelta 43",
  "− 1 vuelta",
  "Vuelta de la parada",
  "+ 1 vuelta",
  "Automático",
  "Automático",
];
const RULES_ORDER = [
  "Salida",
  "Duración",
  "Vueltas que vas a dar",
  "Vuelta de formación",
  "Depósito",
];

async function setup(page: Page, scheme: Scheme, zoom: number) {
  await page.addInitScript(
    ({ scheme, zoom }) => {
      const post = MessagePort.prototype.postMessage;
      MessagePort.prototype.postMessage = function (
        message: HostToUi | UiToHost,
        transfer?: StructuredSerializeOptions | Transferable[],
      ) {
        // what the screen asked of the host, for the checks of the accepted plan
        if (message?.kind === "request") {
          const w = window as unknown as { __strategyRequests?: unknown[] };
          w.__strategyRequests = [
            ...(w.__strategyRequests ?? []),
            message.request,
          ];
        }
        if (message?.kind === "hello" && "theme" in message)
          message = { ...message, theme: { ...message.theme, scheme } };
        if (
          message?.kind === "response" &&
          message.result.method === "settings.get"
        ) {
          message.result.value.appearance.scheme = scheme;
          message.result.value.zoom = zoom;
        }
        // The window to save stays open: the answer of the export of a file is
        // kept until the check lets it go (`window.__release()`).
        const held = new URLSearchParams(location.search).get("hold");
        if (
          held === "exportFile" &&
          message?.kind === "response" &&
          message.result.method === "strategy.exportFile"
        ) {
          const answer = message;
          (window as unknown as { __release?: () => void }).__release = () =>
            Reflect.apply(post, this, [answer, transfer]);
          return;
        }
        // Inject one stale save reply through the normal protocol without changing the mock.
        const conflict = new URLSearchParams(location.search).has("conflict");
        if (
          conflict &&
          message?.kind === "response" &&
          message.result.method === "strategy.save"
        ) {
          message = {
            kind: "failure",
            id: message.id,
            error: {
              kind: "strategyConflict",
              current: {
                ...message.result.value,
                file: { name: "carreras-actualizadas.json" },
              },
            },
          };
        }
        Reflect.apply(post, this, [message, transfer]);
      };
    },
    { scheme, zoom },
  );
}
async function navigate(
  page: Page,
  base: string,
  scene: string,
  conflict = false,
) {
  await open(page, base, scene, conflict);
  await press(page.getByRole("button", { name: /^(Estrategia|Strategy)/ }));
}
async function open(page: Page, base: string, scene: string, conflict = false) {
  await page.goto(`${base}?escena=${scene}${conflict ? "&conflict" : ""}`);
  const sidebar = page.locator(".v-sidebar");
  await visible(sidebar);
  if (
    await sidebar.evaluate((node) =>
      node.classList.contains("v-sidebar--collapsed"),
    )
  ) {
    await page.keyboard.press("Control+b");
    await until(
      () =>
        sidebar.evaluate(
          (node) => !node.classList.contains("v-sidebar--collapsed"),
        ),
      5000,
      "strategy sidebar expanded",
    );
  }
}
// «Funciones en pruebas» opens the real screen from a tester's menu; without
// it the entry stays «Próximamente». The scene is the person: it is not a door.
async function checkMenuEntry(
  page: Page,
  base: string,
  scheme: Scheme,
  evidence?: string,
) {
  const shot = async (name: string) => {
    if (evidence)
      await page.screenshot({
        path: resolve(
          evidence,
          `${name}-${scheme === "dark" ? "oscuro" : "claro"}.png`,
        ),
      });
  };
  const entry = page.locator(".v-sidebar [data-nav=strategy]");
  await open(page, base, "strategy-menu");
  await visible(entry);
  assert.equal(await entry.getAttribute("aria-disabled"), null);
  await shot("menu-desbloqueada");
  await press(entry);
  await visible(page.locator(".strategy-screen h1"));
  assert.equal(await entry.getAttribute("aria-current"), "page");
  assert.equal(await page.locator(".v-upcoming").count(), 0);
  await verify(page, "menu", scheme);
  await shot("estrategia-desde-menu");

  await open(page, base, "proximamente-base");
  // La entrada se ve igual: lo que falta lo cuenta la pantalla.
  await visible(entry);
  await shot("menu-sin-beta");
  await press(entry);
  await visible(page.locator(".v-upcoming"));
  assert.equal(await page.locator(".strategy-screen").count(), 0);

  if (!evidence) return;
  await open(page, base, "privacidad-beta-nightly");
  await press(page.getByRole("button", { name: "Ajustes", exact: true }));
  await press(page.getByRole("tab", { name: "Privacidad" }));
  const beta = page.getByRole("switch", {
    name: "Análisis y Estrategia (beta)",
  });
  await visible(beta);
  await beta.scrollIntoViewIfNeeded();
  await shot("ajustes-funciones-en-pruebas");
}
async function verify(page: Page, scene: string, scheme: Scheme) {
  await uncut(page, scene);
  const scope = page.locator(".strategy-screen");
  assert.equal(await scope.getByRole("status").count(), 1, scene);
  assert.equal(
    await scope.evaluate((node) =>
      [
        document.documentElement,
        node,
        ...node.querySelectorAll(
          ".strategy-table-card, .strategy-panel, .strategy-data",
        ),
      ].every((panel) => panel.scrollWidth <= panel.clientWidth + 1),
    ),
    true,
    `horizontal overflow: ${scene}`,
  );
  const text = (await scope.textContent()) ?? "";
  assert(
    !/[a-z]:[\\/]|\\\\|(^|\s)\/(?:[^\s]+\/)+/im.test(text),
    `path displayed: ${scene}`,
  );
  const { violations } = await axeClassic(
    page,
    [".strategy-screen", '[role="menu"]'],
    ['[data-base-ui-focus-guard][aria-hidden="true"]'],
  );
  assert.deepEqual(
    violations.map(({ id, nodes }) => ({
      id,
      nodes: nodes.map(({ target }) => target),
    })),
    [],
    `Estrategia/${scene}/${scheme}`,
  );
}

// Nada se sale de la pantalla ni queda cortado. Los puntos suspensivos son a
// propósito; lo que se desliza en vertical no está cortado.
async function uncut(page: Page, scene: string) {
  const cut = await page.evaluate(() => {
    const screen = document.querySelector(".strategy-screen") as HTMLElement;
    const area = screen.getBoundingClientRect();
    const found: string[] = [];
    const name = (node: Element) =>
      `${node.tagName.toLowerCase()}.${String(node.className)} «${node.textContent?.trim().slice(0, 30)}»`;
    for (const node of screen.querySelectorAll<HTMLElement>("*")) {
      const box = node.getBoundingClientRect();
      // lo de 1 px y lo aria-hidden con caja mínima son entradas ocultas
      if (box.width <= 2 || box.height <= 2 || node.closest(".v-sr-only"))
        continue;
      const style = getComputedStyle(node);
      // fuera: lo oculto a propósito (solo para lector o radios transparentes)
      if (
        style.textOverflow === "ellipsis" ||
        style.visibility === "hidden" ||
        style.opacity === "0" ||
        node.closest(
          '.strategy-file-state:is([data-state="saved"], [data-state="empty"])',
        )
      )
        continue;
      if (box.left < area.left - 1 || box.right > area.right + 1)
        found.push(`fuera: ${name(node)}`);
      const clips = /hidden|clip/.test(style.overflowX + style.overflowY);
      if (
        clips &&
        (node.scrollWidth > node.clientWidth + 1 ||
          (/hidden|clip/.test(style.overflowY) &&
            node.scrollHeight > node.clientHeight + 1))
      )
        found.push(`cortado: ${name(node)}`);
      // texto que no cabe en su botón, etiqueta o celda
      if (
        node.matches("button, label, th, td, summary, h1, h2") &&
        node.scrollWidth > node.clientWidth + 1 &&
        node.clientWidth > 0
      )
        found.push(`no cabe: ${name(node)}`);
    }
    return found;
  });
  assert.deepEqual(cut, [], `${scene}: se sale o se corta`);
}

// Recorre la pantalla con Tab: devuelve los nombres en orden y exige que cada
// parada del foco se vea (el control o su etiqueta cambian al tenerlo).
async function tabThrough(page: Page, from: Locator, stops: number) {
  await from.focus();
  const seen: string[] = [];
  for (let i = 0; i < stops; i++) {
    await page.keyboard.press("Tab");
    const stop = await page.evaluate(() => {
      const node = document.activeElement as HTMLElement;
      const look = () =>
        [node, node.parentElement, node.closest("label")]
          .map((element) => {
            if (!element) return "";
            const s = getComputedStyle(element);
            return [s.outlineStyle, s.outlineWidth, s.boxShadow, s.borderColor];
          })
          .join("|");
      const focused = look();
      node.blur();
      const blurred = look();
      node.focus({ focusVisible: true } as FocusOptions);
      const label =
        node.getAttribute("aria-label") ??
        (node as HTMLInputElement).labels?.[0]?.textContent ??
        node.textContent;
      return { name: label?.trim() ?? "", visible: focused !== blurred };
    });
    assert(stop.visible, `sin foco visible: «${stop.name}»`);
    seen.push(stop.name);
  }
  return seen;
}

async function openPlan(page: Page, base: string, scene: string) {
  await navigate(page, base, `strategy-${scene}`);
  await visible(page.locator(".strategy-screen h1"));
}

// Con las paradas normales, el plan entero se ve sin deslizar a 1440×900.
async function fits(page: Page) {
  const over = await page.evaluate(() =>
    [".strategy-screen", ".strategy-table-card"].map((selector) => {
      const node = document.querySelector(selector) as HTMLElement;
      return node.scrollHeight - node.clientHeight;
    }),
  );
  assert.deepEqual(over, [0, 0], "el plan no cabe sin deslizar a 1440×900");
}

async function planFlow(
  page: Page,
  base: string,
  scheme: Scheme,
  width: number,
  shot: Shot,
) {
  await openPlan(page, base, "plannedFuji");
  await heading(page, "Cinco paradas y 236 vueltas.");
  await verify(page, "plan", scheme);
  if (width === 1440) await fits(page);
  await shot("plan");

  // el orden del teclado: acciones, línea de paradas, tabla y panel
  const order = await tabThrough(
    page,
    page.locator(".strategy-menu-name").locator("xpath=ancestor::button"),
    13,
  );
  assert.deepEqual(order, PLAN_ORDER, "orden del teclado en el plan");

  // la parada se arrastra sobre la línea, también con el teclado
  const drag = page.getByRole("slider", { name: "Arrastra la parada" });
  assert.equal(await drag.inputValue(), "43");
  await pressKey(drag, "ArrowRight");
  await heading(page, "Plan modificado");
  await until(async () => (await drag.inputValue()) === "44", 10000, "flecha");
  const box = await drag.boundingBox();
  assert(box, "sin caja del deslizador");
  // con el ratón, hasta el final de su tramo
  await page.mouse.move(box.x + 4, box.y + box.height / 2);
  await page.mouse.down();
  await page.mouse.move(box.x + box.width - 1, box.y + box.height / 2, {
    steps: 6,
  });
  await page.mouse.up();
  await until(
    async () => (await drag.inputValue()) === "84",
    10000,
    "arrastre",
  );
  await verify(page, "plan-modificado", scheme);
  await shot("plan-modificado");
  await press(button(page, "Restablecer plan"));
  await heading(page, headline);

  // cuánto cargar, a mano
  await page
    .getByRole("group", { name: /Combustible de la parada 1/ })
    .getByText("A mano")
    .click();
  await visible(
    page.getByRole("textbox", { name: /Combustible de la parada 1/ }),
  );
  await verify(page, "a-mano", scheme);
  await shot("a-mano");
  await press(button(page, "Recalcular"));
  await heading(page, headline);
  await press(button(page, "Aceptar propuesta"));
  await visible(
    page.locator(".strategy-plan .strategy-state", {
      hasText: "Aceptado",
    }),
  );
  await press(button(page, "Exportar plan"));
  await visible(page.getByRole("menu", { name: "Exportar el plan" }));
  await verify(page, "exportar", scheme);
  await page.keyboard.press("Escape");
  await press(button(page, "Más acciones de archivo"));
  await visible(page.getByRole("menu", { name: "Más acciones de archivo" }));
  await verify(page, "menu-archivo", scheme);
  await page.keyboard.press("Escape");
}

// Comparar dos planes: cada respuesta, con axe, y el foco de vuelta al botón.
async function compareScenes(
  page: Page,
  base: string,
  scheme: Scheme,
  shot: Shot,
) {
  for (const [scene, name, title] of [
    ["plannedFuji", "comparar", "Tu plan es 0:23 más rápido"],
    ["plannedFujiCompareRules", "comparar-reglas", /No hay otro plan/],
    ["plannedFujiCompareHold", "comparar-calculando", "Comparando…"],
    ["plannedFujiCompareFail", "comparar-fallo", "No se pudo comparar"],
  ] as const) {
    await openPlan(page, base, scene);
    await press(button(page, "Comparar planes"));
    await heading(page, title);
    await verify(page, name, scheme);
    await shot(name);
    await press(
      button(
        page,
        name === "comparar-calculando"
          ? "Cancelar cálculo"
          : "Volver a mi plan",
      ),
    );
    await heading(page, "Cinco paradas y 236 vueltas.");
    await until(
      () =>
        button(page, "Comparar planes").evaluate(
          (node) => node === document.activeElement,
        ),
      10000,
      "foco al volver de comparar",
    );
  }
}

async function stateScenes(
  page: Page,
  base: string,
  scheme: Scheme,
  shot: Shot,
) {
  for (const [scene, name] of [
    ["ready", "sin-calcular"],
    ["acceptedFujiStale", "desactualizado"],
    ["acceptedFujiUnreachable", "no-llega"],
    ["acceptedFujiNew", "distinto"],
    ["empty", "vacio"],
    ["protected", "protegido"],
    ["recovered", "danado"],
    ["importedLegacy", "importado"],
  ]) {
    await openPlan(page, base, scene);
    await verify(page, name, scheme);
    await shot(name);
    const alert = page.locator(".strategy-alert summary");
    if (await alert.count()) {
      await pressKey(alert, "Enter");
      await verify(page, `${name}-aviso`, scheme);
      await pressKey(alert, "Enter");
    }
  }
  await openPlan(page, base, "acceptedFujiList");
  await page.locator(".strategy-menu-name").click();
  await visible(page.getByRole("menuitem", { name: /Le Mans/ }));
  await verify(page, "guardadas", scheme);
  await shot("guardadas");
  await page.keyboard.press("Escape");
  await press(tab(page, "En directo e Ingeniero"));
  await verify(page, "en-directo", scheme);
  await shot("en-directo");
}

async function dataAndWizard(
  page: Page,
  base: string,
  scheme: Scheme,
  shot: Shot,
) {
  await openPlan(page, base, "plannedFuji");
  await press(tab(page, "Datos"));
  await verify(page, "datos", scheme);
  await shot("datos");
  await page.getByRole("textbox", { name: "Depósito" }).fill("");
  await press(button(page, "Confirmar datos"));
  await visible(page.getByRole("alert"));
  await verify(page, "datos-con-errores", scheme);
  await page.getByRole("textbox", { name: "Depósito" }).fill("90");
  await press(button(page, "Confirmar y calcular"));
  await heading(page, headline);

  await openPlan(page, base, "empty");
  await press(button(page, "Nueva estrategia"));
  await press(button(page, "Continuar"));
  // el circuito se elige de la lista, con el teclado también
  const track = page.getByRole("combobox", { name: "Circuito" });
  await visible(track);
  assert.deepEqual(
    await tabThrough(page, track, 3),
    ["Clase o coche", "Atrás", "Continuar"],
    "orden del teclado en el asistente",
  );
  await track.selectOption("Fuji Speedway");
  await page.getByRole("textbox", { name: "Clase o coche" }).fill("Hypercar");
  await verify(page, "asistente", scheme);
  await press(button(page, "Continuar"));
  await verify(page, "asistente-reglas", scheme);
  const rules = await tabThrough(
    page,
    page.getByRole("textbox", { name: "Nombre de la carrera" }),
    5,
  );
  assert.deepEqual(rules, RULES_ORDER, "orden del teclado en las reglas");
  await shot("asistente-reglas");
}

export async function checkStrategyScreen(
  parent: Page,
  base: string,
  evidence?: string,
) {
  if (evidence) await mkdir(evidence, { recursive: true });
  const browser = parent.context().browser();
  const context = browser
    ? await browser.newContext({ timezoneId: "Europe/Madrid" })
    : parent.context();
  const shots =
    (page: Page, scheme: Scheme, width: number): Shot =>
    async (name) => {
      if (evidence)
        await page.screenshot({
          path: resolve(evidence, `${name}-${scheme}-${width}.png`),
        });
    };
  const on = async (
    scheme: Scheme,
    width: number,
    height: number,
    zoom: number,
    run: (page: Page) => Promise<void>,
  ) => {
    const page = await context.newPage();
    try {
      await page.setViewportSize({ width, height });
      await setup(page, scheme, zoom);
      await run(page);
    } finally {
      await page.close();
    }
  };
  try {
    for (const scheme of ["dark", "light"] as const) {
      for (const [width, height] of [
        [1440, 900],
        [1280, 800],
      ])
        await on(scheme, width, height, 100, async (page) => {
          const shot = shots(page, scheme, width);
          await planFlow(page, base, scheme, width, shot);
          await stateScenes(page, base, scheme, shot);
          await compareScenes(page, base, scheme, shot);
          await dataAndWizard(page, base, scheme, shot);
        });
      await on(scheme, 1440, 900, 100, (page) =>
        checkMenuEntry(page, base, scheme, evidence),
      );
      // ampliada como en Electron
      await on(scheme, 1600, 900, 125, async (page) => {
        await openPlan(page, base, "plannedFuji");
        await until(
          () =>
            page.evaluate(() => document.documentElement.style.zoom === "1.25"),
          10000,
          "zoom 125 %",
        );
        await verify(page, "zoom", scheme);
      });
    }
  } finally {
    if (browser) await context.close();
  }
}
