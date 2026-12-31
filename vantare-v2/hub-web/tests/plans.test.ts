import { describe, expect, it } from "vitest";
import type { AccessView } from "../src/contract/generated/contract";
import {
  closed,
  holdsTesting,
  inTesting,
  lock,
  navigation,
  opens,
  railMenu,
  visible,
} from "../src/renderer/app/navigation";

// La tabla de planes (Isaac, 26 y 27-dic-2026) en lo que enseña el Hub. Los
// derechos llegan del núcleo: rights/plans_windows_test.go prueba quién los da.
const none: AccessView = {
  verified: false,
  blocked: false,
  tester: false,
  calendar: false,
  engineer: false,
  strategy: false,
  analysis: false,
};
const free = { ...none, verified: true, calendar: true };
const all = { ...free, engineer: true, strategy: true, analysis: true };
const modules = ["analysis", "engineer", "strategy"] as const;

/** Lo que manda el núcleo a cada plan, según los módulos estén en pruebas o no. */
const accounts: [string, (testing: boolean) => AccessView][] = [
  ["Gratis", () => free],
  ["Pro", (testing) => (testing ? free : all)],
  ["Founders", () => all],
  ["Tester", () => ({ ...all, tester: true })],
  ["caducada, que queda en Gratis", () => free],
  ["bloqueada", () => ({ ...none, blocked: true })],
  ["sin verificar", () => none],
];

describe.each(accounts)("%s", (name, access) => {
  it.each([
    [true, true],
    [true, false],
    [false, true],
    [false, false],
  ])("en pruebas %s, interruptor %s", (testing, toggle) => {
    const view = access(testing);
    const list = testing ? inTesting : [];
    const entitled = ["Founders", "Tester"].includes(name);
    for (const module of ["analysis", "strategy"] as const)
      expect(opens(module, view, toggle, list)).toBe(
        testing ? entitled && toggle : entitled || name === "Pro",
      );
    // El Ingeniero va con su permiso: el interruptor no lo toca.
    expect(opens("engineer", view, toggle, list)).toBe(view.engineer);
    // El interruptor solo se ofrece a quien le sirve.
    expect(holdsTesting(view, list)).toBe(testing && entitled);
  });
  it("Calendario se abre con la cuenta comprobada, sin interruptor", () => {
    const view = access(true);
    const open = view.verified && !view.blocked;
    expect(visible("calendar", view, false)).toBe(open);
    expect(closed("calendar", view)).toBe(open ? undefined : "blocked");
    expect(
      navigation(view, false).some(
        (item) => item.id === "calendar" && !item.locked,
      ),
    ).toBe(open);
  });
});

it("un derecho de una cuenta bloqueada o sin verificar no enseña nada", () => {
  for (const view of [
    { ...all, tester: true, blocked: true },
    { ...all, tester: true, verified: false },
  ]) {
    for (const module of modules) {
      expect(opens(module, view, true)).toBe(false);
      expect(opens(module, view, true, [])).toBe(false);
    }
    expect(holdsTesting(view)).toBe(false);
    expect(visible("calendar", view)).toBe(false);
    expect(lock("calendar", view)).toBeTruthy();
  }
});

// «Análisis y Estrategia» y el Ingeniero, en los dos sentidos (issue 3049).
describe("el interruptor «Análisis y Estrategia»", () => {
  const rail = (view: AccessView, toggle: boolean) =>
    railMenu(view, toggle).map((item) => item.id);

  it("no abre el Ingeniero a quien no tiene su permiso", () => {
    const view = { ...all, engineer: false };
    expect(opens("analysis", view, true)).toBe(true);
    expect(opens("strategy", view, true)).toBe(true);
    expect(opens("engineer", view, true)).toBe(false);
    expect(visible("engineer", view, true)).toBe(false);
    expect(rail(view, true)).not.toContain("engineer");
  });

  it("apagado no cierra el Ingeniero a quien sí lo tiene", () => {
    const view = { ...free, engineer: true };
    for (const toggle of [false, true]) {
      expect(visible("engineer", view, toggle)).toBe(true);
      expect(rail(view, toggle)).toContain("engineer");
      expect(lock("engineer", view, toggle)).toBeUndefined();
    }
    expect(opens("analysis", view, true)).toBe(false);
    expect(opens("strategy", view, true)).toBe(false);
    // Sin nada que abrir, el interruptor no se ofrece.
    expect(holdsTesting(view)).toBe(false);
  });
});
