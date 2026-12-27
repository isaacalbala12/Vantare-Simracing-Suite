import { expect, it } from "vitest";
import type { HomeMark } from "../src/contract/generated/home";
import { circuitFacts } from "../src/renderer/screens/home/marks";

const now = Date.parse("2026-10-08T17:35:00Z");
const mark = (
  track: string,
  name: string,
  bestMs: number | null,
  date: string,
): HomeMark => ({
  track,
  class: name,
  bestMs,
  lastAtMs: Date.parse(`${date}T18:00:00Z`),
});
const sebring = "Sebring International Raceway";
const facts = (marks: HomeMark[], track?: string, classes = ["LMGT3"]) =>
  circuitFacts(marks, track, classes, now, true)?.map(
    (fact) => `${fact.label}: ${fact.value}`,
  );

it("la de la clase que vas a correr, aunque haya una más rápida de otra", () => {
  const marks = [
    mark(sebring, "LMGT3", 122_418, "2026-09-26"),
    mark(sebring, "Hypercar", 108_000, "2026-09-20"),
  ];
  // «Sebring (WEC)» es el mismo trazado que escribe el juego.
  expect(facts(marks, "Sebring (WEC)")).toEqual([
    "Tu mejor, LMGT3: 2:02.418",
    "Última vez: hace 12 días",
  ]);
});
it("sin vuelta de tu clase, la mejor que tengas con la suya al lado", () => {
  const marks = [
    mark(sebring, "Hypercar", 108_000, "2026-09-20"),
    mark(sebring, "LMP3", 118_000, "2026-09-21"),
    // Corriste en LMGT3 sin vuelta válida: cuenta como última vez.
    mark(sebring, "LMGT3", null, "2026-10-07"),
  ];
  expect(facts(marks, "Sebring")).toEqual([
    "Tu mejor, Hypercar: 1:48.000",
    "Última vez: ayer",
  ]);
});
it("con varias clases en la serie, la que condujiste la última vez", () => {
  const marks = [
    mark(sebring, "Hypercar", 108_000, "2026-09-20"),
    mark(sebring, "LMGT3", 122_418, "2026-10-08"),
  ];
  expect(facts(marks, "Sebring", ["Hypercar", "LMGT3"])).toEqual([
    "Tu mejor, LMGT3: 2:02.418",
    "Última vez: hoy",
  ]);
});
it("sin marca, sin vuelta válida o con un trazado que no casa, nada", () => {
  const marks = [mark(sebring, "LMGT3", 122_418, "2026-09-26")];
  expect(facts([], "Sebring")).toBeUndefined();
  expect(
    facts([mark(sebring, "LMGT3", null, "2026-09-26")], "Sebring"),
  ).toBeUndefined();
  expect(facts(marks, "Sebring (School)")).toBeUndefined();
  expect(facts(marks, "Fuji")).toBeUndefined();
  expect(facts(marks, undefined)).toBeUndefined();
});
