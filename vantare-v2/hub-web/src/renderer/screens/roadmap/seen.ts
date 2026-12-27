// Lo último que miraste en Novedades, guardado en este PC.
const storage = "vantare.newsSeen";

export interface Seen {
  at: number;
  tags: string[];
}

export function readSeen(): Seen | null {
  try {
    const value = JSON.parse(localStorage.getItem(storage) ?? "null") as Seen;
    return typeof value?.at === "number" && Array.isArray(value.tags)
      ? value
      : null;
  } catch {
    return null;
  }
}

export function writeSeen(tags: string[]) {
  try {
    localStorage.setItem(storage, JSON.stringify({ at: Date.now(), tags }));
  } catch {
    // Sin donde guardar, la próxima vez salen otra vez como nuevas.
  }
}
