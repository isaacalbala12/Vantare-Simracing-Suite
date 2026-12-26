// @vitest-environment jsdom
import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, it } from "vitest";
import { ajustesIndex } from "../src/renderer/i18n/ajustes.es";

const sources = ["src/renderer/screens/settings", "src/renderer/ui/ajustes"]
  .flatMap((folder) =>
    readdirSync(folder).map((file) => readFileSync(join(folder, file), "utf8")),
  )
  .join("\n");

it("only offers in Ctrl K rows that some page paints", () => {
  // Las filas con id fijo, las de las teclas del Hub y las dos envueltas.
  const painted = new Set([
    ...[...sources.matchAll(/(?:id|data-fila)="([^"]+)"/g)].map((m) => m[1]),
    "profiles",
    "launch",
    "commands",
    "sidebar",
    "context",
    "notifications",
  ]);
  expect(
    ajustesIndex.map((item) => item.row).filter((row) => !painted.has(row)),
  ).toEqual([]);
});
