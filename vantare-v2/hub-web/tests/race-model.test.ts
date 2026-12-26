import { describe, expect, it } from "vitest";
import launcherFixture from "../fixtures/launcher-base.json";
import {
  type CalendarAlerts,
  type CalendarSeries,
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
  findNext,
  pickRows,
  readLaunch,
} from "../src/renderer/app/race-model";
import { circuit, countdown, raceText } from "../src/renderer/i18n/race";
import { nextRace } from "../src/renderer/screens/calendar/rows";
import { raceClock } from "../src/renderer/ui/home/countdown";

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
  it("la elegida manda hasta que arranca", () => {
    const chosen = { id: lmgt3, at: at("19:00") };
    const race = findNext(schedule, at("17:35"), [], none, limit, chosen);
    expect(race).toMatchObject({ at: at("19:00"), chosen: true });
    // A las 19:00 se entra; la carrera arranca a las 19:11.
    expect(findNext(schedule, at("19:00"), [], none, limit, chosen)?.at).toBe(
      at("19:00"),
    );
    expect(
      findNext(schedule, at("19:11"), [], none, limit, chosen),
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

describe("seguir con la carrera", () => {
  const find = (time: string, held?: { id: string; at: number }) =>
    findNext(schedule, at(time), [lmgt3], none, limit, undefined, held);
  it("la que ya se enseñaba no se suelta hasta que arranca", () => {
    const first = find("17:35");
    if (!first) throw new Error("Falta la salida");
    const held = { id: first.series.id, at: first.at };
    for (const later of [first.at - 2 * 60_000, first.raceAt - 1])
      expect(
        findNext(schedule, later, [lmgt3], none, limit, undefined, held)?.at,
      ).toBe(first.at);
    expect(
      findNext(schedule, first.raceAt, [lmgt3], none, limit, undefined, held)
        ?.at,
    ).toBeGreaterThan(first.at);
  });
  it("la elegida tampoco, aunque haya pasado la hora de entrar", () => {
    const first = find("17:35");
    if (!first) throw new Error("Falta la salida");
    const race = findNext(schedule, first.raceAt - 1, [], none, limit, {
      id: first.series.id,
      at: first.at,
    });
    expect(race).toMatchObject({ at: first.at, chosen: true });
  });
});

describe("lo grande", () => {
  const minute = 60_000;
  const clockAt = (left: number) => {
    const now = at("12:00");
    const start = now + left;
    return raceClock(start, start + 11 * minute, start + 9 * minute, now, true);
  };
  it("con horas dice horas y minutos; la última hora, el reloj", () => {
    expect(clockAt(505 * minute)).toMatchObject({
      text: "8 h 25 min",
      caption: "para entrar",
      words: true,
    });
    expect(clockAt(59 * minute + 59_000)).toMatchObject({
      text: "59:59",
      words: false,
      hot: false,
    });
    expect(clockAt(59_000)).toMatchObject({ text: "0:59", hot: true });
  });
  it("a más de un día, el día y cuánto falta", () => {
    expect(clockAt(1_441 * minute)).toMatchObject({
      text: "Mañana",
      caption: "Faltan 1 día",
    });
  });
});

describe("filas de Inicio", () => {
  const hour = 3_600_000;
  const quarter = hour / 4;
  const now = Date.parse("2026-10-08T17:00:00Z");
  const day = (at: number) => Math.floor(at / (24 * hour));
  const series = (id: string, eventKind = "daily") =>
    ({
      id,
      name: id,
      eventKind,
      recurrence: { kind: "interval" },
    }) as CalendarSeries;
  const every = (item: CalendarSeries, step: number, times: number) =>
    Array.from({ length: times }, (_, index) => ({
      series: item,
      at: now + step * (index + 1),
    }));
  const quick = series("cada-15");
  const slow = series("cada-2h");
  const rest = ["c", "d", "e", "f", "g"].flatMap((id) =>
    every(series(id), hour, 40),
  );
  const saturday = {
    series: series("sabado", "special"),
    at: Date.parse("2026-10-10T16:30:00Z"),
  };
  const list = [
    ...every(quick, quarter, 160),
    ...every(slow, 2 * hour, 20),
    ...rest,
    saturday,
  ];
  const ids = (rows: { series: CalendarSeries }[]) =>
    rows.map((row) => row.series.id);

  it("una fila por serie y día, aunque otra se meta en medio", () => {
    const rows = pickRows(list, ["cada-15", "cada-2h"], 8, day);
    expect(rows).toHaveLength(8);
    expect(new Set(rows.map((row) => `${row.series.id}:${row.day}`)).size).toBe(
      8,
    );
    const first = rows.find((row) => row.series.id === "cada-15");
    // Todas las horas de ese día van dentro de su fila.
    expect(first?.times).toHaveLength(27);
    expect(first?.times[0]).toBe(now + quarter);
    // Salen ordenadas por su próxima hora.
    expect(rows.map((row) => row.times[0])).toEqual(
      rows.map((row) => row.times[0]).sort((a, b) => a - b),
    );
  });
  it("con pocas filas entran tus series antes que las demás", () => {
    expect(ids(pickRows(list, ["cada-2h"], 3, day))).toContain("cada-2h");
    expect(ids(pickRows(list, ["g"], 2, day))).toContain("g");
  });
  it("siguiendo una sola, se completa con las demás hasta llenar", () => {
    const rows = pickRows(list, ["cada-15"], 12, day);
    expect(rows).toHaveLength(12);
    expect(new Set(ids(rows)).size).toBe(8);
  });
  it("sin seguir ninguna salen las de todas", () => {
    const rows = pickRows(list, [], 6, day);
    expect(rows).toHaveLength(6);
    expect(new Set(ids(rows)).size).toBe(6);
  });
  it("el evento del sábado se ve aunque hoy haya muchas salidas", () => {
    for (const following of [[], ["cada-15"], ["cada-15", "cada-2h"]])
      expect(ids(pickRows(list, following, 3, day))).toContain("sabado");
  });
});
