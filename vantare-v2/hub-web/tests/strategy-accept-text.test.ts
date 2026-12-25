import { describe, expect, it } from "vitest";
import type {
  StrategyAcceptedView,
  StrategyChange,
  StrategyPlanView,
} from "../src/contract/generated/strategy";
import { strategy } from "../src/renderer/i18n/strategy";
import {
  acceptedDay,
  acceptedOn,
  acceptedTag,
  canAccept,
  changeLabel,
  changeLine,
  changeValue,
  differenceText,
  differsFromAccepted,
  durationNote,
  isAcceptedOnly,
  isAcceptedOnView,
  isOutdatedSame,
  secondsText,
  unreachableText,
} from "../src/renderer/screens/strategy/planText";

// The words of the acceptance of a plan, written from what the host sends:
// nothing here recalculates a plan.

const metrics = {
  totalSeconds: 21664,
  laps: 236,
  pitCount: 5,
  fuelReserveRealLaps: 1.14,
  fuelReserveRequiredLaps: 0.8,
};
const timeline = {
  pilot: "Marco Vidal",
  basePaceSeconds: 90.472,
  fuelStartLiters: 82,
  fuelFinishLiters: 2.1,
  veStartPercent: 100,
  veFinishPercent: 4,
  stints: [{ fromLap: 1, toLap: 236 }],
  pits: [],
};
const result = (patch: Partial<StrategyPlanView["result"] & object> = {}) => ({
  certificate: "proven" as const,
  steps: { fuelLiters: 1, vePercent: 1 },
  degraded: false,
  reason: null,
  metrics,
  timeline,
  ...patch,
});
const accepted = (
  patch: Partial<StrategyAcceptedView> = {},
): StrategyAcceptedView => ({
  state: "accepted",
  acceptedAt: "2026-11-19T18:42:00Z",
  saved: true,
  result: result(),
  changes: [],
  unreachable: null,
  compare: null,
  ...patch,
});
const plan = (patch: Partial<StrategyPlanView> = {}): StrategyPlanView => ({
  state: "calculated",
  computeId: 1,
  result: result(),
  error: null,
  errorField: null,
  edit: null,
  accepted: null,
  ...patch,
});

describe("the difference with the accepted plan", () => {
  it("is the proposal minus the accepted plan: positive is slower", () => {
    expect(differenceText({ same: false, deltaSeconds: 2 })).toBe(
      "2,0 s más lenta",
    );
    expect(differenceText({ same: false, deltaSeconds: -1.5 })).toBe(
      "1,5 s más rápida",
    );
    expect(differenceText({ same: false, deltaSeconds: 0 })).toBe(
      "misma duración",
    );
    expect(differenceText(null)).toBe("");
  });

  it("says a minute and its seconds, never a decimal of them", () => {
    expect(secondsText(59.96)).toBe("1 min");
    expect(secondsText(75)).toBe("1 min 15 s");
    expect(secondsText(120)).toBe("2 min");
    expect(secondsText(-3)).toBe("3,0 s");
  });

  it("goes to the note of the Duración figure, and says nothing when equal", () => {
    expect(durationNote({ same: false, deltaSeconds: 2 })).toBe(
      "2,0 s más que tu plan aceptado",
    );
    expect(durationNote({ same: false, deltaSeconds: -2 })).toBe(
      "2,0 s menos que tu plan aceptado",
    );
    expect(durationNote({ same: true, deltaSeconds: 0 })).toBeUndefined();
    expect(durationNote(null)).toBeUndefined();
  });
});

describe("when the plan was accepted", () => {
  it("is written in the time zone given, as the host sends it in UTC", () => {
    expect(acceptedDay("2026-11-19T18:42:00Z", "Europe/Madrid")).toBe(
      "19 nov 2026",
    );
    expect(acceptedOn("2026-11-19T18:42:00Z", "Europe/Madrid")).toBe(
      "Aceptado el 19 nov 2026 a las 19:42.",
    );
    // near midnight the day follows the zone
    expect(acceptedOn("2026-11-19T23:30:00Z", "Europe/Madrid")).toBe(
      "Aceptado el 20 nov 2026 a las 00:30.",
    );
  });
});

describe("the data that changed", () => {
  it.each([
    ["basePaceSeconds", "90.472", "1:30,472"],
    ["fuelPerLapLiters", "1.83", "1,83 L"],
    ["fuelPerLapLiters", "1.850", "1,85 L"],
    ["raceLaps", "236", "236 vueltas"],
    ["reserveLaps", "0.8", "0,8 v"],
    ["refuelRate", "4", "4 L/s"],
    ["veRate", "2.5", "2,5 %/s"],
    ["serviceMode", "parallel", "todo a la vez"],
    ["track", "Fuji Speedway", "Fuji Speedway"],
    ["driverName", "", "—"],
  ] as const)("writes %s «%s» as «%s»", (field, text, spelled) => {
    expect(changeValue(field, text).toLowerCase()).toBe(spelled.toLowerCase());
  });

  it("names every field with the words of the form", () => {
    expect(changeLabel("basePaceSeconds")).toBe("Ritmo por vuelta");
    expect(changeLabel("fuelPerLapLiters")).toBe("Consumo por vuelta");
    expect(changeLabel("team")).toBe("Equipo");
    expect(changeLabel("variantMode")).toBe("Tipo de estrategia");
  });

  it("is one line per change, with the old value and the new one", () => {
    const change: StrategyChange = {
      field: "basePaceSeconds",
      before: "90.472",
      after: "90.9",
    };
    expect(changeLine(change)).toBe("Ritmo por vuelta: 1:30,472 → 1:30,900");
    // a text over the limit comes without its value: it is said, not guessed
    expect(changeLine({ field: "track", before: null, after: null })).toBe(
      "Circuito: ha cambiado (texto largo)",
    );
    expect(changeLine({ field: "track", before: "A", after: null })).toBe(
      "Circuito: ha cambiado (texto largo)",
    );
  });
});

describe("why a plan does not reach the finish", () => {
  it("says the cause in plain words, and no lap while the host sends none", () => {
    expect(unreachableText({ cause: "resourceExhausted", failLap: null })).toBe(
      "Se quedaría sin combustible, energía o neumáticos antes de llegar a meta.",
    );
    expect(unreachableText({ cause: "reserveNotMet", failLap: null })).toBe(
      "Llegaría a meta sin la reserva que pides.",
    );
    expect(unreachableText({ cause: "scheduleMismatch", failLap: null })).toBe(
      "El plan ya no cubre las vueltas de la carrera.",
    );
    expect(unreachableText({ cause: "other", failLap: null })).toBe(
      "No hemos podido comprobar si llega a meta con los datos nuevos.",
    );
  });

  it("is ready to say the lap when the solver reports it, and never invents one", () => {
    expect(unreachableText({ cause: "resourceExhausted", failLap: 170 })).toBe(
      "Se quedaría sin combustible, energía o neumáticos en la vuelta 170.",
    );
    for (const cause of ["reserveNotMet", "scheduleMismatch", "other"] as const)
      expect(unreachableText({ cause, failLap: 170 })).not.toMatch(/170/);
    for (const cause of [
      "resourceExhausted",
      "reserveNotMet",
      "scheduleMismatch",
      "other",
    ] as const)
      expect(unreachableText({ cause, failLap: null })).not.toMatch(/\d/);
  });
});

describe("the tag of the state", () => {
  it("is green when accepted, amber when outdated and red when it does not arrive", () => {
    expect(acceptedTag(accepted())).toEqual({ tone: "ok", text: "Aceptado" });
    expect(acceptedTag(accepted({ state: "stale" }))).toEqual({
      tone: "warn",
      text: "Desactualizado",
    });
    for (const cause of ["resourceExhausted", "scheduleMismatch"] as const)
      expect(
        acceptedTag(
          accepted({
            state: "staleUnreachable",
            unreachable: { cause, failLap: null },
          }),
        ),
        cause,
      ).toEqual({ tone: "error", text: "No llega a meta" });
    // the reserve and an unknown cause do not say the plan fails to arrive
    for (const cause of ["reserveNotMet", "other"] as const)
      expect(
        acceptedTag(
          accepted({
            state: "staleUnreachable",
            unreachable: { cause, failLap: null },
          }),
        ),
        cause,
      ).toEqual({ tone: "warn", text: "Desactualizado" });
  });
});

describe("what can be accepted", () => {
  it("is a calculated or unproven plan with a calendar, and nothing else", () => {
    expect(canAccept(plan())).toBe(true);
    expect(
      canAccept(
        plan({
          state: "partial",
          result: result({ certificate: "not_proven" }),
        }),
      ),
    ).toBe(true);
    for (const state of ["edited", "calculating", "pendingChanges"] as const)
      expect(canAccept(plan({ state })), state).toBe(false);
    expect(canAccept(plan({ result: null }))).toBe(false);
    expect(canAccept(plan({ result: result({ timeline: null }) }))).toBe(false);
    expect(
      canAccept(
        plan({
          result: result({ certificate: "no_solution", metrics: null }),
        }),
      ),
    ).toBe(false);
  });

  it("is not offered when the proposal is the plan already accepted", () => {
    const same = plan({
      accepted: accepted({ compare: { same: true, deltaSeconds: 0 } }),
    });
    expect(isAcceptedOnView(same)).toBe(true);
    expect(canAccept(same)).toBe(false);
    const other = plan({
      accepted: accepted({ compare: { same: false, deltaSeconds: 2 } }),
    });
    expect(differsFromAccepted(other)).toBe(true);
    expect(canAccept(other)).toBe(true);
  });

  it("knows the accepted plan is the only one on view when there is no proposal", () => {
    expect(
      isAcceptedOnly(
        plan({ state: "uncalculated", result: null, accepted: accepted() }),
      ),
    ).toBe(true);
    expect(
      isAcceptedOnly(
        plan({ state: "pendingChanges", result: null, accepted: accepted() }),
      ),
    ).toBe(true);
    expect(isAcceptedOnly(plan({ accepted: accepted() }))).toBe(false);
    expect(isAcceptedOnly(plan({ state: "uncalculated", result: null }))).toBe(
      false,
    );
  });
});

describe("the proposal with the same calendar as an outdated plan", () => {
  const same = { same: true, deltaSeconds: 101 };
  it("is not the accepted plan on view while the accepted plan is outdated", () => {
    for (const state of ["stale", "staleUnreachable"] as const) {
      const outdated = plan({ accepted: accepted({ state, compare: same }) });
      expect(isAcceptedOnView(outdated), state).toBe(false);
      expect(isOutdatedSame(outdated), state).toBe(true);
      expect(canAccept(outdated), state).toBe(true);
    }
    const current = plan({ accepted: accepted({ compare: same }) });
    expect(isAcceptedOnView(current)).toBe(true);
    expect(isOutdatedSame(current)).toBe(false);
  });
});

describe("the question before something is lost", () => {
  const c = strategy.calc.accept.confirm;
  it("says «Descartar cambios» brings the plan back only when the file holds it", () => {
    expect(c.replaceDetail("6:01:04 · 5 paradas", true)).toBe(
      "El plan aceptado de ahora (6:01:04 · 5 paradas) se pierde cuando guardes el archivo. Hasta entonces, «Descartar cambios» lo recupera.",
    );
    expect(c.replaceDetail("6:01:04 · 5 paradas", false)).toBe(
      "El plan aceptado de ahora (6:01:04 · 5 paradas) se pierde y no se puede recuperar: todavía no está guardado en el archivo.",
    );
    expect(c.removeDetail("6:01:04 · 5 paradas", true)).toContain(
      "«Descartar cambios» lo recupera",
    );
    expect(c.removeDetail("6:01:04 · 5 paradas", false)).toBe(
      "El plan aceptado (6:01:04 · 5 paradas) se pierde y no se puede recuperar: todavía no está guardado en el archivo.",
    );
  });
});

describe("the small words", () => {
  it("says one lap, not «1 vueltas»", () => {
    expect(changeValue("raceLaps", "1")).toBe("1 vuelta");
    expect(changeValue("tyreLifeLaps", "1")).toBe("1 vuelta");
    expect(changeValue("raceLaps", "236")).toBe("236 vueltas");
  });
});
