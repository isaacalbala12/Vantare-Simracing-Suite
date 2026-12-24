import { describe, expect, it } from "vitest";
import launcherFixture from "../fixtures/launcher-base.json";
import {
  type CalendarAlerts,
  calendarStartsLimit as limit,
} from "../src/contract/generated/calendar";
import type {
  LauncherView,
  ResidentStepState,
  ResidentView,
} from "../src/contract/generated/contract";
import { calendarReference } from "../src/mock/calendar-reference";
import {
  comingStarts,
  describeRace,
  findNext,
  readLaunch,
} from "../src/renderer/app/race-model";
import { circuit, countdown, raceText } from "../src/renderer/i18n/race";
import { nextRace } from "../src/renderer/screens/calendar/rows";
import { timeline } from "../src/renderer/ui/home/timeline";

const schedule = calendarReference().official;
if (!schedule) throw new Error("Falta el horario de ejemplo");
const lmgt3 = "beginner-lmgt3-fixed";
const at = (time: string) => Date.parse(`2026-10-08T${time}:00Z`);
const none: CalendarAlerts = {
  leadMin: 10,
  bands: [],
  slots: [],
  channels: { windows: true, inTrack: true, sound: false },
  autoLaunch: false,
  notifyWeek: true,
};
describe("próxima carrera", () => {
  it("sin aviso, la salida más cercana de tus series a la que da tiempo a llegar", () => {
    expect(findNext(schedule, at("17:35"), [lmgt3], none, limit)?.at).toBe(
      at("17:45"),
    );
    // Faltan 3 minutos: ya no da tiempo, se propone la siguiente.
    expect(findNext(schedule, at("17:42"), [lmgt3], none, limit)?.at).toBe(
      at("18:00"),
    );
  });
  it("la que tiene aviso gana a una más cercana sin él", () => {
    const local = new Date(at("18:00"));
    const from = local.getHours() * 60;
    const alerts: CalendarAlerts = {
      ...none,
      bands: [
        { seriesId: lmgt3, from, to: from + 60, days: "all", mode: "each" },
      ],
    };
    const race = findNext(schedule, at("17:35"), [lmgt3], alerts, limit);
    expect(race?.at).toBe(at("18:00"));
    expect(race?.alertTime).toBe(at("17:50"));
  });
  it("la elegida manda hasta que sale", () => {
    const chosen = { id: lmgt3, at: at("19:00") };
    const race = findNext(schedule, at("17:35"), [], none, limit, chosen);
    expect(race).toMatchObject({ at: at("19:00"), chosen: true });
    expect(
      findNext(schedule, at("19:00"), [], none, limit, chosen),
    ).toBeUndefined();
  });
  it("sin seguir ninguna serie ofrece las de todas, una por serie", () => {
    const coming = comingStarts(schedule, at("17:35"), [], limit, 6);
    expect(coming).toHaveLength(6);
    expect(new Set(coming.map((item) => item.series.id)).size).toBe(6);
  });
  it("el Calendario enseña la misma próxima que el menú", () => {
    const series = schedule.series.find((item) => item.id === lmgt3);
    if (!series) throw new Error("Falta la serie");
    const shown = { series, at: at("18:00") };
    expect(nextRace(schedule, at("17:35"), [lmgt3], limit)?.at).toBe(
      at("17:45"),
    );
    expect(nextRace(schedule, at("17:35"), [lmgt3], limit, shown)?.at).toBe(
      at("18:00"),
    );
  });
});

describe("línea de horas", () => {
  const series = schedule.series.find((item) => item.id === lmgt3);
  if (!series) throw new Error("Falta la serie");
  const race = {
    ...describeRace(schedule, { series, at: at("18:00") }, none, limit),
    alertTime: at("17:50"),
  };
  it("separa los puntos según el tiempo real", () => {
    const { moments, cutStart, cutEnd } = timeline(
      race,
      at("17:35"),
      3,
      at("17:57"),
    );
    expect([cutStart, cutEnd]).toEqual([0, 0]);
    const total = race.endAt - at("17:35");
    for (const moment of moments)
      expect(moment.x).toBeCloseTo(
        ((moment.at - at("17:35")) / total) * 100,
        6,
      );
  });
  it("ningún rótulo pisa a otro y los importantes siempre salen", () => {
    for (let minute = 35; minute < 60; minute++) {
      const { moments } = timeline(race, at(`17:${minute}`), 3, at("17:57"));
      for (const side of ["above", "below"]) {
        const row = moments.filter((item) => item.label === side);
        row.forEach((item, index) => {
          const next = row[index + 1];
          if (next) expect(next.x - item.x).toBeGreaterThanOrEqual(9.2);
        });
      }
      for (const key of ["now", "enter", "race"])
        expect(moments.find((item) => item.key === key)?.label).not.toBe(
          "none",
        );
    }
  });
  it("corta lo que queda lejos en vez de aplastar el resto", () => {
    const early = timeline(race, at("12:00"), 3, at("17:57"));
    expect(early.cutStart).toBeGreaterThan(0);
    expect(early.moments[0]).toMatchObject({ key: "now", x: 0 });
    const long = timeline(
      { ...race, endAt: race.raceAt + 6 * 3_600_000 },
      at("17:35"),
      3,
    );
    expect(long.cutEnd).toBeGreaterThan(0);
    expect(long.moments.at(-1)).toMatchObject({ key: "end", x: 100 });
  });
});

describe("lanzamiento", () => {
  const launcher = structuredClone(launcherFixture) as LauncherView;
  const profile = launcher.profiles[0];
  const resident = (
    states: ResidentStepState[],
    outcome: "failed" | null,
    revision = launcher.revision,
  ): ResidentView => ({
    protected: false,
    online: true,
    running: !outcome,
    error: false,
    decision: null,
    reviewOutcome: null,
    ownership: { kind: "unsupported" },
    registrations: [],
    execution: {
      instance: "b".repeat(64),
      revisionCheckedLaunch: true,
      checkedAnswer: true,
      checkedControl: true,
      active: null,
      question: null,
      firstRetainedSeq: "1",
      events: [],
      results: {
        kind: "known",
        value: {
          run: "1",
          profile: profile.id,
          revision,
          accountGeneration: "a".repeat(64),
          mode: "profile",
          outcome: outcome && { kind: "failed", reason: "step-failed" },
          retryFailed: !!outcome,
          steps: states.map((state, index) => ({ index, state })),
        },
      },
    },
  });
  it("cuenta los listos y dice cuál se abre", () => {
    expect(
      readLaunch(
        resident(["ready", "launching", "pending"], null),
        launcher,
        false,
      ),
    ).toMatchObject({ kind: "opening", ready: 1, current: "OBS Studio" });
  });
  it("dice qué programa falló, y se puede dejar así", () => {
    const view = resident(["failed", "ready", "ready"], "failed");
    expect(readLaunch(view, launcher, false)).toMatchObject({
      kind: "failed",
      current: "Le Mans Ultimate",
    });
    expect(readLaunch(view, launcher, false, "1").kind).toBe("idle");
  });
  it("si el perfil ha cambiado no pone nombres a un resultado viejo", () => {
    const view = resident(["failed", "ready"], "failed", "f".repeat(64));
    expect(readLaunch(view, launcher, false).kind).toBe("idle");
  });
  it("al volver a lanzar no enseña el resultado anterior", () => {
    const view = resident(["failed", "ready"], "failed");
    expect(readLaunch(view, launcher, true)).toMatchObject({
      kind: "opening",
      steps: [],
    });
  });
});

it("escribe la cuenta atrás y los circuitos como se leen", () => {
  expect(countdown(24 * 60_000 + 59_000)).toBe("24:59");
  expect(countdown(64 * 60_000 + 10_000)).toBe("1:04:10");
  expect(raceText.remaining(51 * 3_600_000)).toBe("2 días y 3 h");
  expect(circuit("Sebring (WEC)")).toEqual({ name: "Sebring", layout: "WEC" });
  expect(circuit("Imola")).toEqual({ name: "Imola", layout: undefined });
});
