import assert from "node:assert/strict";
import type { Locator, Page } from "playwright-core";
import { calendarAlertsText } from "../src/renderer/i18n/calendarAlerts.ts";
import {
  calendarTime,
  openAgendaFull,
  openCalendar,
} from "./calendar-steps.ts";
import { until } from "./wait-for.ts";

async function launchCount(page: Page) {
  return page.evaluate(() => Number(Reflect.get(window, "calendarLaunches")));
}
async function noLaunch(page: Page, popup: Locator) {
  assert.equal(
    await launchCount(page),
    0,
    "isolated scene starts without launches",
  );
  const button = popup.locator("button:not(:disabled)").first();
  assert.ok(
    await button.count(),
    "non-editable popup control exists for the shortcut check",
  );
  await button.focus();
  await page.keyboard.press("Control+l");
  assert.equal(
    await launchCount(page),
    0,
    "no launch, arm or cancel escapes the dialog",
  );
  await page.keyboard.press("Tab");
  assert.equal(
    await launchCount(page),
    0,
    "Tab inside the dialog cannot arm or cancel",
  );
  assert.ok(await popup.isVisible());
}
async function positiveLaunch(page: Page) {
  assert.equal(
    await page.locator(".v-sidebar[inert]").count(),
    0,
    "normal screen is not inert",
  );
  await page.keyboard.press("Control+l");
  await until(
    async () => (await launchCount(page)) === 1,
    5000,
    "positive Ctrl L sends one launch request on the normal screen",
  );
}
async function boundaryCycle(page: Page, popup: Locator) {
  assert.equal(
    await page.locator(".v-sidebar").count(),
    1,
    "sidebar control exists",
  );
  assert.equal(
    await page.locator(".v-sidebar[inert]").count(),
    1,
    "sidebar is inert while the popup is open",
  );
  const first = await popup.evaluate((node) => {
    const target = [
      ...node.querySelectorAll<HTMLElement>(
        "button,input,textarea,select,a[href],[tabindex]",
      ),
    ].find((item) => {
      const saved = item.getAttribute("data-tabindex");
      return (
        !item.matches(":disabled") &&
        !item.closest('[hidden],[aria-hidden="true"],[inert]') &&
        item.getClientRects().length > 0 &&
        (item.tabIndex >= 0 || (saved !== null && Number(saved) >= 0))
      );
    });
    if (!target) return false;
    target.dataset.calendarCycleFirst = "true";
    target.focus();
    return target === document.activeElement;
  });
  assert.ok(first, "first enabled popup control exists and receives focus");
  const origin = popup.locator('[data-calendar-cycle-first="true"]');
  const last = page.locator(".v-window-controls button").last();
  assert.equal(
    await page.locator(".v-window-controls button").count(),
    3,
    "three caption controls exist",
  );
  await page.keyboard.press("Shift+Tab");
  assert.ok(
    await last.evaluate((node) => node === document.activeElement),
    "reverse boundary goes to the final caption control",
  );
  await page.keyboard.press("Tab");
  assert.ok(
    await origin.evaluate((node) => node === document.activeElement),
    "forward boundary returns to the first popup control",
  );
}
const openers: Record<string, (page: Page) => Promise<void>> = {
  proximas: openCalendar,
  avisos: async (page) => {
    await openCalendar(page);
    await page
      .getByRole("button", { name: "Configurar avisos", exact: true })
      .click();
  },
  ics: async (page) => {
    await openCalendar(page);
    await page
      .getByRole("button", { name: "Llevar a mi calendario", exact: true })
      .click();
  },
  "dia-ampliada": (page) => openAgendaFull(page, "Día"),
  "semana-ampliada": (page) => openAgendaFull(page, "Semana"),
  "mes-ampliada": (page) => openAgendaFull(page, "Mes"),
};
async function scene(page: Page, base: string, name: string) {
  await calendarTime(page);
  await page.goto(`${base}?escena=visual-dark:calendar-launch-reference`);
  await until(
    async () => (await page.locator(".v-sidebar").count()) === 1,
    5000,
    "normal shell is present",
  );
  assert.equal(
    await page.locator(".v-sidebar[inert]").count(),
    0,
    "sidebar is interactive before opening",
  );
  await openers[name]?.(page);
}

/** Chromium exercises actual inert, all launch methods and both focus-cycle boundaries. */
export async function checkCalendarDialogSafety(owner: Page, base: string) {
  const page = await owner.context().newPage();
  try {
    await page.addInitScript(() => {
      const original = MessagePort.prototype.postMessage;
      Reflect.set(window, "calendarLaunches", 0);
      MessagePort.prototype.postMessage = function (message, options) {
        if (
          message?.kind === "request" &&
          [
            "launcher.launch",
            "launcher.launchChecked",
            "launcher.resident.answer",
            "launcher.resident.cancel",
            "launcher.resident.rehearse",
            "launcher.resident.retry",
            "launcher.resident.retry",
            "launcher.profile.removeChecked",
            "calendar.launchArm",
            "calendar.launchCancel",
            "launcher.favorite",
          ].includes(message.request?.method)
        )
          Reflect.set(
            window,
            "calendarLaunches",
            Number(Reflect.get(window, "calendarLaunches")) + 1,
          );
        original.call(
          this,
          message,
          Array.isArray(options) ? { transfer: options } : options,
        );
      };
    });
    for (const name of [
      "avisos",
      "ics",
      "dia-ampliada",
      "semana-ampliada",
      "mes-ampliada",
    ]) {
      await scene(page, base, name);
      const popup = page.locator('[data-window-dialog="screen"]');
      await popup.waitFor();
      assert.equal(await popup.count(), 1);
      if (name === "avisos") {
        const cdp = await page.context().newCDPSession(page);
        try {
          const tree = await cdp.send("Accessibility.getFullAXTree");
          const test = tree.nodes.find(
            (node) =>
              !node.ignored &&
              node.role?.value === "button" &&
              node.name?.value === calendarAlertsText.test,
          );
          assert.equal(
            test?.description?.value,
            calendarAlertsText.testHint,
            "The calendar test button retains its computed accessible description inside the dialog",
          );
        } finally {
          await cdp.detach();
        }
      }
      await boundaryCycle(page, popup);
      await noLaunch(page, popup);
      await page.keyboard.press("Escape");
      await until(
        async () => (await popup.count()) === 0,
        5000,
        `${name}: Escape closes`,
      );
      await positiveLaunch(page);
    }

    // A physical click reaches the backdrop, never the inert timing button.
    // Pointer dismissal is allowed: the invariant is that it cannot arm.
    await scene(page, base, "avisos");
    assert.equal(await page.locator(".v-sidebar[inert]").count(), 1);
    const timing = page.getByRole("button", {
      name: /^Abrir a las /u,
      includeHidden: true,
    });
    const timingBox = await timing.boundingBox();
    assert.ok(timingBox, "the actual background timing button exists");
    await page.mouse.click(
      timingBox.x + timingBox.width / 2,
      timingBox.y + timingBox.height / 2,
    );
    await page.keyboard.press("Tab");
    assert.equal(
      await launchCount(page),
      0,
      "inert timing button cannot arm through the backdrop or Tab",
    );

    // Positive arm/cancel verifies that both new methods are really counted.
    await scene(page, base, "proximas");
    await page.getByRole("button", { name: /^Abrir a las /u }).click();
    await until(
      async () => (await launchCount(page)) === 1,
      5000,
      "positive calendar.launchArm",
    );
    await page
      .getByRole("button", {
        name: "Cancelar lanzamiento puntual",
        exact: true,
      })
      .click();
    await until(
      async () => (await launchCount(page)) === 2,
      5000,
      "positive calendar.launchCancel",
    );
    await page.getByRole("button", { name: /^Abrir a las /u }).focus();
    await page.keyboard.press("Tab");
    assert.equal(await launchCount(page), 2, "Tab does not arm again");

    // Desde el día ampliado, una hora lleva a la ficha fija: no queda nada
    // encima ni el armazón bloqueado.
    await scene(page, base, "dia-ampliada");
    const chip = page.locator(".v-cal-full .v-cal-hour").first();
    assert.ok(await chip.count(), "expanded calendar has a departure chip");
    await chip.click();
    await page.locator(".v-cal-panel").waitFor();
    await until(
      async () =>
        (await page.locator('[data-window-dialog="screen"]').count()) === 0 &&
        (await page.locator(".v-sidebar[inert]").count()) === 0,
      5000,
      "leaving the expanded day releases the shell",
    );
    await positiveLaunch(page);

    await page.goto(`${base}?escena=launcher-aplicaciones`);
    await page.getByRole("button", { name: /^Lanzador$/ }).click();
    await page.getByRole("tab", { name: "Programas", exact: true }).click();
    const origin = page.getByRole("button", {
      name: /^Editar OBS Studio/,
      exact: true,
    });
    await origin.click();
    const editor = page.locator(".v-launcher-app-drawer");
    await editor.waitFor();
    await boundaryCycle(page, editor);
    await noLaunch(page, editor);
    await page.keyboard.press("Escape");
    await until(
      async () => (await editor.count()) === 0,
      5000,
      "application editor closes",
    );
    await until(
      () => origin.evaluate((node) => node === document.activeElement),
      5000,
      "application editor restores origin",
    );
    await positiveLaunch(page);
  } finally {
    await page.close();
  }
}
