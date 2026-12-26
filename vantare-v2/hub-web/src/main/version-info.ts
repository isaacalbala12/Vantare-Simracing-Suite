import { readFile, rename, stat, writeFile } from "node:fs/promises";
import { isAbsolute, join, relative, sep } from "node:path";
import {
  progressStates,
  type VersionInfo,
  type VersionRequest,
} from "../contract/version-bridge";

const limit = 64 * 1024;

async function document(path: string) {
  if ((await stat(path)).size > limit) return {};
  const value: unknown = JSON.parse(await readFile(path, "utf8"));
  return (value ?? {}) as Record<string, unknown>;
}
const count = (value: unknown) =>
  typeof value === "number" && Number.isSafeInteger(value) && value >= 0
    ? value
    : undefined;

/** La carpeta de la generación desde la que se ejecuta, si está instalado. */
async function installedAt(root: string, executable: string) {
  const [folder, generation] = relative(root, executable).split(sep);
  if (folder !== "generations" || !generation) return undefined;
  return Math.round((await stat(join(root, folder, generation))).mtimeMs);
}

/**
 * Lee lo que deja el lanzador en la carpeta instalada y le pide buscar o bajar.
 * Sin instalación no hay nada: la pantalla no enseña lo que no sabe.
 */
export async function versionRequest(
  request: VersionRequest,
  root: string | undefined,
  executable: string,
): Promise<VersionInfo | null> {
  if (!root || !isAbsolute(root)) return null;
  if (request.op !== "info") {
    const path = join(root, "update-request.json");
    await writeFile(`${path}.tmp`, JSON.stringify({ action: request.op }));
    await rename(`${path}.tmp`, path);
  }
  const info: VersionInfo = {};
  info.since = await installedAt(root, executable).catch(() => undefined);
  const progress = await document(join(root, "update-progress.json")).catch(
    () => ({}) as Record<string, unknown>,
  );
  info.checkedAt = count(progress.checkedAt);
  info.state = progressStates.find((state) => state === progress.state);
  if (typeof progress.version === "string" && progress.version.length <= 32)
    info.version = progress.version;
  info.total = count(progress.total);
  if (
    info.state === "downloading" &&
    typeof progress.sha256 === "string" &&
    /^[0-9a-f]{64}$/.test(progress.sha256)
  ) {
    // El parcial crece mientras baja; al terminar cambia de nombre.
    info.done = await stat(
      join(root, "staging", `${progress.sha256}.download`),
    ).then(
      (file) => file.size,
      () => 0,
    );
  }
  return info;
}
