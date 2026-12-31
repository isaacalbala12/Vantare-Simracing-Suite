import { describe, expect, it } from "vitest";
import type { AccessView } from "../src/contract/generated/contract";
import {
  closed,
  lock,
  menu,
  menuEntry,
  navigation,
  railMenu,
  strategyOpen,
  visible,
} from "../src/renderer/app/navigation";

const anonymous: AccessView = {
  verified: false,
  blocked: false,
  tester: false,
  calendar: false,
  engineer: false,
  strategy: false,
  analysis: false,
};
describe("navigation from core access", () => {
  it("keeps settings usable, hides restricted routes, and locks product sections without a fresh grant", () => {
    expect(lock("settings", anonymous)).toBeUndefined();
    expect(lock("home", anonymous)).toBeUndefined();
    expect(lock("home", { ...anonymous, blocked: true })).toBeUndefined();
    expect(lock("launcher", anonymous)).toBeTruthy();
    expect(visible("testing", anonymous)).toBe(false);
    expect(visible("calendar", anonymous)).toBe(false);
  });
  it("shows reports and calendar to every verified account, tester or not", () => {
    const member = { ...anonymous, verified: true, calendar: true };
    expect(
      navigation(member).find((item) => item.id === "testing")?.label,
    ).toBe("Informes");
    expect(visible("calendar", member)).toBe(true);
    expect(visible("calendar", { ...member, tester: true })).toBe(true);
    expect(
      visible("calendar", { ...member, tester: true, blocked: true }),
    ).toBe(false);
  });
  it("keeps modules in testing locked without the switch even when the core grants them", () => {
    const owner = {
      ...anonymous,
      verified: true,
      strategy: true,
      analysis: true,
      engineer: true,
    };
    expect(lock("strategy", owner)).toBeTruthy();
    // El Ingeniero no depende del interruptor, solo de su permiso.
    expect(lock("engineer", owner)).toBeUndefined();
  });
});

// «Funciones en pruebas»: the module's own signed right and the preference. The update channel plays no part.
const tester: AccessView = {
  verified: true,
  blocked: false,
  tester: true,
  calendar: true,
  engineer: true,
  strategy: true,
  analysis: true,
};
it.each([
  ["a tester with both rights", tester, true, true],
  [
    "a tester without either right",
    { ...tester, analysis: false, strategy: false },
    false,
    false,
  ],
  [
    "a tester with the Analysis right only",
    { ...tester, strategy: false },
    true,
    false,
  ],
  [
    "a tester with the Strategy right only",
    { ...tester, analysis: false },
    false,
    true,
  ],
  [
    "a Founders account with both rights",
    { ...tester, tester: false },
    true,
    true,
  ],
  ["a blocked account", { ...anonymous, blocked: true }, false, false],
  ["an anonymous account", anonymous, false, false],
])(
  "with the beta on, opens for %s exactly what it holds",
  (_, access, analysis, strategy) => {
    expect(visible("analysis", access, true)).toBe(analysis);
    expect(navigation(access, true).some(({ id }) => id === "analysis")).toBe(
      analysis,
    );
    expect(lock("analysis", access)).toBeUndefined();
    expect(strategyOpen(access, true)).toBe(strategy);
    // the Strategy entry stays visible in every case; only the lock changes
    expect(visible("strategy", access, true)).toBe(true);
    expect(
      navigation(access, true).find(({ id }) => id === "strategy")?.locked,
    ).toBe(strategy ? undefined : "Próximamente");
  },
);
it.each([false, undefined])(
  "keeps Strategy «Próximamente» and Analysis out of a tester's menu with the beta %s",
  (enabled) => {
    expect(strategyOpen(tester, enabled)).toBe(false);
    expect(lock("strategy", tester, enabled)).toBe("Próximamente");
    expect(visible("analysis", tester, enabled)).toBe(false);
    expect(
      navigation(tester, enabled).some(({ id }) => id === "analysis"),
    ).toBe(false);
  },
);
it.each([
  ["a tester with the right and the beta on", tester, true, true],
  ["the beta off, which is not its switch", tester, false, true],
  ["a tester without the right", { ...tester, engineer: false }, true, false],
  ["a Founders account", { ...tester, tester: false }, true, true],
])("opens Engineer only for %s", (_, access, beta, open) => {
  const has = (list: readonly { id: string }[]) =>
    list.some(({ id }) => id === "engineer");
  expect(visible("engineer", access, beta)).toBe(open);
  expect(has(navigation(access, beta))).toBe(open);
  expect(has(railMenu(access, beta))).toBe(open);
  expect(lock("engineer", access, beta)).toBe(
    open ? undefined : "Próximamente",
  );
});
it("names the future modules in Spanish", () => {
  const names = Object.fromEntries(
    navigation(tester, true).map(({ id, label }) => [id, label]),
  );
  expect(names.strategy).toBe("Estrategia");
  expect(names.engineer).toBe("Ingeniero");
});

it("the menu names its sections in order", () => {
  expect(menu.map((item) => item.label)).toEqual([
    "Inicio",
    "Calendario",
    "Lanzador",
    "Studio",
    "Estrategia",
    "Ingeniero",
    "Análisis",
  ]);
  expect(menuEntry("engineer")).toBe("engineer");
  // Novedades y Pruebas son apartados de Inicio.
  expect(menuEntry("roadmap")).toBe("home");
  expect(menuEntry("testing")).toBe("home");
  expect(menuEntry("home")).toBe("home");
});
it("says why a section stays closed, and never opens it without the right", () => {
  for (const section of ["analysis", "strategy"] as const) {
    expect(closed(section, tester, true)).toBeUndefined();
    expect(closed(section, tester, false)).toBe("beta");
    expect(closed(section, { ...tester, [section]: false }, true)).toBe("plan");
    expect(closed(section, { ...tester, tester: false }, false)).toBe("beta");
    expect(closed(section, anonymous, true)).toBe("plan");
  }
  expect(closed("calendar", tester)).toBeUndefined();
  expect(closed("calendar", { ...tester, calendar: false })).toBe("blocked");
  expect(closed("calendar", { ...tester, tester: false })).toBeUndefined();
  expect(closed("calendar", { ...tester, blocked: true })).toBe("blocked");
  expect(closed("calendar", anonymous)).toBe("blocked");
  expect(closed("home", anonymous)).toBeUndefined();
});
