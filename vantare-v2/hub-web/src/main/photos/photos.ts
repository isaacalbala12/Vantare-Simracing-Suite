// Las fotos del Hub salen de una carpeta del propio PC. Todo se queda en el
// proceso principal: la pantalla solo ve identificadores, y ni rutas ni nombres
// de fichero van a registros. En la carpeta de fotos no se escribe nada.
import { createHash, randomBytes } from "node:crypto";
import {
  mkdir,
  readdir,
  readFile,
  rename,
  rm,
  stat,
  writeFile,
} from "node:fs/promises";
import { join } from "node:path";
import {
  type PhotoKey,
  type PhotoList,
  type PhotoShown,
  type PhotosRequest,
  photoWidths,
} from "../../contract/photos-bridge";
import { record } from "../../contract/validation-common";
import { openPhoto, type Photo, readFolder } from "./folder";

export type PhotosDeps = {
  /** Carpeta de datos del Hub: aquí van la elección y las miniaturas. */
  directory: string;
  /** Instalación de LMU según el Lanzador; null si no aparece. */
  lmuInstall: () => Promise<string | null>;
  pickDirectory: () => Promise<string | undefined>;
  thumbnail: (image: Buffer, width: number) => Promise<Uint8Array>;
  /** En pista no se lee ni se genera nada. */
  paused: () => boolean;
  cacheBytes?: number;
  now?: () => number;
};

type Saved = {
  folder: string | null;
  /** null = sin foto. */
  chosen: Record<string, string | null>;
  /** La foto automática ya repartida, para que no cambie al añadir capturas. */
  auto: Record<string, string>;
};

const listingMs = 30_000;
const keysLimit = 2000;

const hash = (...parts: (string | number)[]) =>
  createHash("sha256").update(parts.join("\0")).digest("hex");

function strings(value: unknown, nullable: boolean) {
  return Object.fromEntries(
    Object.entries(record(value) ? value : {})
      .filter(([, v]) => typeof v === "string" || (nullable && v === null))
      .slice(0, keysLimit),
  );
}

export function photos({
  directory,
  lmuInstall,
  pickDirectory,
  thumbnail,
  paused,
  cacheBytes = 100 * 1024 * 1024,
  now = Date.now,
}: PhotosDeps) {
  const settings = join(directory, "fotos.json");
  const cache = join(directory, "fotos-cache");
  const secret = randomBytes(16).toString("hex");
  let saved: Promise<Saved> | undefined;
  let writes = Promise.resolve();
  let thumbnails: Promise<unknown> = Promise.resolve();
  type Listing = {
    state: "ready" | "empty" | "missing";
    folder: string;
    photos: Photo[];
    ids: Map<string, Photo>;
  };
  let listing: { at: number; value: Promise<Listing> } | undefined;

  const load = () => {
    saved ??= readFile(settings, "utf8")
      .then((text): unknown => JSON.parse(text))
      .catch(() => null)
      .then((value): Saved => {
        const data = record(value) && value.version === 1 ? value : {};
        return {
          folder: typeof data.folder === "string" ? data.folder : null,
          chosen: strings(data.chosen, true) as Saved["chosen"],
          auto: strings(data.auto, false) as Saved["auto"],
        };
      });
    return saved;
  };
  // Las escrituras van en fila; un fallo no impide enseñar fotos.
  async function store() {
    const data = JSON.stringify({ version: 1, ...(await load()) });
    writes = writes.then(async () => {
      try {
        await mkdir(directory, { recursive: true });
        await writeFile(`${settings}.tmp`, data, "utf8");
        await rename(`${settings}.tmp`, settings);
      } catch {
        console.error("Hub photo choices not saved");
      }
    });
    await writes;
  }
  const photoId = (folder: string, name: string) =>
    hash(secret, folder, name).slice(0, 32);

  async function scan(): Promise<Listing> {
    const { folder: custom } = await load();
    let path = custom;
    if (!path) {
      const install = await lmuInstall();
      // En Windows el nombre no distingue mayúsculas; puede no existir.
      if (install) path = join(install, "UserData", "ScreenShots");
    }
    const found = path ? await readFolder(path) : null;
    if (!found)
      return { state: "missing", folder: "", photos: [], ids: new Map() };
    return {
      state: found.photos.length ? "ready" : "empty",
      folder: found.folder,
      photos: found.photos,
      ids: new Map(found.photos.map((p) => [photoId(found.folder, p.name), p])),
    };
  }
  /** La carpeta se lee cuando alguien pide una foto, y se recuerda un rato. */
  function current(fresh = false) {
    if (fresh || !listing || now() - listing.at > listingMs)
      listing = { at: now(), value: scan() };
    return listing.value;
  }

  async function show(key: PhotoKey): Promise<PhotoShown> {
    const state = await load();
    const chosen = state.chosen[key];
    if (chosen === null) return { id: null, choice: "none" };
    if (paused()) return { id: null, choice: "auto" };
    const { folder, photos: list } = await current();
    if (chosen !== undefined && list.some((p) => p.name === chosen))
      return { id: photoId(folder, chosen), choice: "chosen" };
    let name = state.auto[key];
    if (!list.some((p) => p.name === name)) {
      // Reparto estable: gana la de huella mayor para esta clave.
      let best = "";
      name = "";
      for (const photo of list) {
        const score = hash(key, photo.name);
        if (score > best) [best, name] = [score, photo.name];
      }
      if (name && Object.keys(state.auto).length < keysLimit) {
        state.auto[key] = name;
        await store();
      }
    }
    return { id: name ? photoId(folder, name) : null, choice: "auto" };
  }

  async function list(fresh: boolean): Promise<PhotoList> {
    const folder = (await load()).folder ? "custom" : "lmu";
    if (paused()) return { state: "paused", folder, photos: [] };
    const found = await current(fresh);
    return { state: found.state, folder, photos: [...found.ids.keys()] };
  }

  async function choose(key: PhotoKey, choice: string): Promise<PhotoShown> {
    const state = await load();
    if (choice === "auto") delete state.chosen[key];
    else if (
      Object.keys(state.chosen).length >= keysLimit &&
      !(key in state.chosen)
    )
      return show(key);
    else if (choice === "none") state.chosen[key] = null;
    else {
      const photo = (await current()).ids.get(choice);
      if (!photo) return show(key);
      state.chosen[key] = photo.name;
    }
    await store();
    return show(key);
  }

  async function folderTo(folder: string | null) {
    (await load()).folder = folder;
    await store();
    return list(true);
  }

  /** Borra las miniaturas más viejas cuando la caché pasa de su límite. */
  async function prune() {
    const files = [];
    for (const name of await readdir(cache)) {
      if (!/^[0-9a-f]{64}\.jpg(\.tmp)?$/.test(name)) continue;
      const info = await stat(join(cache, name));
      files.push({ name, size: info.size, used: info.mtimeMs });
    }
    files.sort((a, b) => b.used - a.used);
    let total = 0;
    for (const file of files) {
      total += file.size;
      if (total > cacheBytes) await rm(join(cache, file.name), { force: true });
    }
  }

  async function miniature(id: string, width: number) {
    const { folder, ids } = await current();
    const listed = ids.get(id);
    if (!listed) return null;
    const result = await openPhoto(folder, listed.name, async (read, photo) => {
      const target = join(
        cache,
        `${hash(folder, photo.name, photo.bytes, photo.modified, width)}.jpg`,
      );
      try {
        return await readFile(target);
      } catch {
        // Aún no está hecha.
      }
      // De una en una: decodificar un 4K cuesta memoria.
      const work = thumbnails.then(async () => {
        if (paused()) return null;
        const image = await read(0, photo.bytes);
        const made = await thumbnail(image, Math.min(width, photo.width));
        try {
          await mkdir(cache, { recursive: true });
          await writeFile(`${target}.tmp`, made);
          await rename(`${target}.tmp`, target);
          await prune();
        } catch {
          console.error("Hub photo cache not written");
        }
        return Buffer.from(made);
      });
      thumbnails = work.catch(() => null);
      return work;
    });
    // Desaparecida o cambiada: la próxima vez se vuelve a mirar la carpeta.
    if (!result) listing = undefined;
    return result;
  }

  return {
    request(message: PhotosRequest) {
      switch (message.op) {
        case "show":
          return show(message.key);
        case "choose":
          return choose(message.key, message.choice);
        case "list":
          return list(true);
        case "lmuFolder":
          return folderTo(null);
        case "pickFolder":
          return pickDirectory().then((picked) =>
            picked ? folderTo(picked) : list(false),
          );
      }
    },
    /** `app://hub/foto/<id>?w=<ancho>`. */
    async serve(url: string): Promise<Response> {
      const match = /^app:\/\/hub\/foto\/([0-9a-f]{32})\?w=(\d{3,4})$/.exec(
        url,
      );
      const width = Number(match?.[2]);
      if (!match || !(photoWidths as readonly number[]).includes(width))
        return new Response(null, { status: 403 });
      if (paused()) return new Response(null, { status: 503 });
      try {
        const image = await miniature(match[1], width);
        return image
          ? new Response(new Uint8Array(image), {
              headers: {
                "content-type": "image/jpeg",
                "cache-control": "private, max-age=600",
                "x-content-type-options": "nosniff",
              },
            })
          : new Response(null, { status: 404 });
      } catch {
        return new Response(null, { status: 404 });
      }
    },
  };
}
