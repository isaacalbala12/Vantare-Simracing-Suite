/**
 * Saca de los trazados del motor (native/compositor, `track_map`) un SVG ligero
 * para el Hub: `bun scripts/circuitos.ts`. No se copia ningún dato a mano.
 */
import { mkdir, readFile, writeFile } from "node:fs/promises";

const source = new URL(
  "../../native/compositor/src/widgets/track_map/",
  import.meta.url,
);
const target = new URL("../src/renderer/ui/kit/generated/", import.meta.url);
const box = { width: 400, height: 240, padding: 6, points: 140 };

/** Pares i16 (x, y) del mundo del juego, repartidos a lo largo de la vuelta. */
export function outline(data: Buffer) {
  const total = data.length / 4;
  const step = Math.max(1, total / box.points);
  const points: [number, number][] = [];
  for (let at = 0; at < total; at += step) {
    const offset = Math.floor(at) * 4;
    points.push([data.readInt16LE(offset), data.readInt16LE(offset + 2)]);
  }
  const xs = points.map((p) => p[0]);
  const ys = points.map((p) => p[1]);
  const [left, top] = [Math.min(...xs), Math.max(...ys)];
  const [width, height] = [Math.max(...xs) - left, top - Math.min(...ys)];
  const scale = Math.min(
    (box.width - box.padding * 2) / width,
    (box.height - box.padding * 2) / height,
  );
  const x0 = (box.width - width * scale) / 2;
  const y0 = (box.height - height * scale) / 2;
  // El norte arriba, como el mapa del overlay.
  return `M${points
    .map(
      ([x, y]) =>
        `${Math.round(x0 + (x - left) * scale)} ${Math.round(y0 + (top - y) * scale)}`,
    )
    .join(" ")}Z`;
}

export async function circuits() {
  const table = await readFile(new URL("pistas.rs", source), "utf8");
  const rows = [
    ...table.matchAll(
      /^\s*"([^"]+)", "([^"]+)", "[^"]+", [\d.]+, "([a-z0-9-]+)";/gm,
    ),
  ];
  if (!rows.length) throw new Error("No track table in pistas.rs");
  const tracks = new Map<string, { names: Set<string>; path: string }>();
  for (const [, venue, layout, file] of rows) {
    const known = tracks.get(file);
    const names = known?.names ?? new Set<string>();
    names.add(layout).add(venue);
    if (!known)
      tracks.set(file, {
        names,
        path: outline(await readFile(new URL(`pistas/${file}.bin`, source))),
      });
  }
  const entries = [...tracks].map(
    ([file, { names, path }]) =>
      `  {\n    file: ${JSON.stringify(file)},\n    names: ${JSON.stringify([...names])},\n    path: ${JSON.stringify(path)},\n  },`,
  );
  return `// Generado por scripts/circuitos.ts desde native/compositor. No editar.\nexport const viewBox = "0 0 ${box.width} ${box.height}";\nexport const circuits = [\n${entries.join("\n")}\n];\n`;
}

if (import.meta.main) {
  await mkdir(target, { recursive: true });
  await writeFile(new URL("circuitos.ts", target), await circuits());
}
