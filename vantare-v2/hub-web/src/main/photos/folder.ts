// La carpeta elegida, en solo lectura: aquí no hay ni una escritura. Solo valen
// las imágenes que están directamente dentro, sin enlaces que lleven fuera.
import { lstat, open, opendir, realpath } from "node:fs/promises";
import { dirname, join } from "node:path";
import { imageSize, type ReadAt, type Size } from "./image";

export const folderLimits = {
  bytes: 64 * 1024 * 1024,
  /** Entradas que se miran y fotos que se enseñan (las más recientes). */
  entries: 5000,
  photos: 500,
};

export type Photo = {
  name: string;
  bytes: number;
  modified: number;
} & Size;

/** Lee una foto si sigue siendo un fichero normal y propio de la carpeta. */
export async function openPhoto<T>(
  folder: string,
  name: string,
  use: (read: ReadAt, photo: Photo) => Promise<T>,
): Promise<T | null> {
  const path = join(folder, name);
  try {
    const link = await lstat(path, { bigint: true });
    // Un enlace (simbólico, unión o duro) puede llevar fuera de la carpeta.
    if (!link.isFile() || link.nlink !== 1n) return null;
    if (dirname(await realpath(path)) !== folder) return null;
    const file = await open(path, "r");
    try {
      const stat = await file.stat({ bigint: true });
      // Lo abierto es lo comprobado, no lo que haya ahora con ese nombre.
      if (
        stat.ino !== link.ino ||
        stat.dev !== link.dev ||
        !stat.isFile() ||
        stat.size > BigInt(folderLimits.bytes)
      )
        return null;
      const read: ReadAt = async (position, length) => {
        const buffer = Buffer.alloc(length);
        const { bytesRead } = await file.read(buffer, 0, length, position);
        return buffer.subarray(0, bytesRead);
      };
      const size = await imageSize(read);
      return size
        ? await use(read, {
            name,
            bytes: Number(stat.size),
            modified: Number(stat.mtimeMs),
            ...size,
          })
        : null;
    } finally {
      await file.close();
    }
  } catch {
    return null;
  }
}

/** Las fotos de la carpeta, la más reciente primero; null si no hay carpeta. */
export async function readFolder(
  path: string,
): Promise<{ folder: string; photos: Photo[] } | null> {
  let folder: string;
  const names: { name: string; modified: number }[] = [];
  try {
    folder = await realpath(path);
    let seen = 0;
    for await (const entry of await opendir(folder)) {
      if (++seen > folderLimits.entries) break;
      // Un enlace no es `isFile`: ni se mira a dónde apunta.
      if (!entry.isFile() || !/\.(jpe?g|png|webp)$/i.test(entry.name)) continue;
      try {
        const stat = await lstat(join(folder, entry.name));
        if (stat.size <= folderLimits.bytes)
          names.push({ name: entry.name, modified: stat.mtimeMs });
      } catch {
        // Ha desaparecido mientras se leía.
      }
    }
  } catch {
    return null;
  }
  names.sort((a, b) => b.modified - a.modified);
  const photos: Photo[] = [];
  for (const { name } of names) {
    if (photos.length === folderLimits.photos) break;
    const photo = await openPhoto(folder, name, async (_read, info) => info);
    if (photo) photos.push(photo);
  }
  return { folder, photos };
}
