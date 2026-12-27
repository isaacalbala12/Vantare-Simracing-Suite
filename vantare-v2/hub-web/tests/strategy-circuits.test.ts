import { expect, it } from "vitest";
import {
  circuitFor,
  circuits,
} from "../src/renderer/screens/strategy/circuits";

it("gives the LMU name for the names of the game and of the calendar", () => {
  expect(circuitFor("Sebring (WEC)")).toBe("Sebring International Raceway");
  expect(circuitFor("spa")).toBe("Circuit de Spa-Francorchamps");
  expect(circuitFor("Autódromo José Carlos Pace")).toBe(
    "Autódromo José Carlos Pace",
  );
  for (const circuit of circuits)
    expect(circuitFor(circuit.value)).toBe(circuit.value);
});

it.each([
  "Silverstone",
  "Portimao (ELMS)",
  "Sebring (School)",
  "Fuji de mi pueblo",
  "",
  null,
  undefined,
])("does not guess %s", (name) => {
  expect(circuitFor(name)).toBeNull();
});

it("offers every LMU circuit once, and no name leads to two", () => {
  for (const label of [
    "Road Atlanta",
    "Watkins Glen",
    "Long Beach",
    "Indianapolis",
    "Silverstone (WEC)",
    "Silverstone (National)",
  ])
    expect(circuits.map((circuit) => circuit.label)).toContain(label);
  const plain = (name: string) =>
    name.toLowerCase().replace(/\W+/g, " ").trim();
  for (const circuit of circuits)
    for (const name of [circuit.label, ...(circuit.aliases ?? [])])
      expect(circuitFor(name), plain(name)).toBe(circuit.value);
});
