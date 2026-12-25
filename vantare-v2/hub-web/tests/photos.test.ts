// @vitest-environment node
import {
  link,
  mkdir,
  mkdtemp,
  readdir,
  readFile,
  rm,
  stat,
  symlink,
  truncate,
  utimes,
  writeFile,
} from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { PNG } from "pngjs";
import { afterEach, describe, expect, it, vi } from "vitest";
import { circuits as generate } from "../scripts/circuitos";
import {
  isPhotosRequest,
  type PhotoList,
  type PhotoShown,
  photoUrl,
  photoWidth,
} from "../src/contract/photos-bridge";
import {
  isHostMessage,
  isUiMessage,
  postHostMessageToRenderer,
} from "../src/contract/validation";
import { folderLimits, readFolder } from "../src/main/photos/folder";
import { imageSize } from "../src/main/photos/image";
import { photos } from "../src/main/photos/photos";
import { isRendererMessage } from "../src/main/security";
import { trazado } from "../src/renderer/ui/kit/circuito";
import { circuits } from "../src/renderer/ui/kit/generated/circuitos";

// Ninguna foto real: todas se fabrican aquí.
function png(shade: number, width = 8, height = 6) {
  const image = new PNG({ width, height });
  image.data.fill(shade);
  return PNG.sync.write(image);
}
/** Solo la cabecera: lo que mira el lector antes de decodificar. */
function hugePng(width: number, height: number) {
  const data = png(1);
  data.writeUInt32BE(width, 16);
  data.writeUInt32BE(height, 20);
  return data;
}

const roots: string[] = [];
afterEach(async () => {
  for (const root of roots.splice(0))
    await rm(root, { recursive: true, force: true });
});
async function world(options: { create?: boolean } = {}) {
  const root = await mkdtemp(join(tmpdir(), "fotos-"));
  roots.push(root);
  const install = join(root, "LMU");
  const folder = join(install, "UserData", "ScreenShots");
  const outside = join(root, "fuera");
  const data = join(root, "datos");
  await mkdir(outside, { recursive: true });
  if (options.create !== false) await mkdir(folder, { recursive: true });
  const thumbnail = vi.fn(async (image: Buffer, width: number) =>
    Buffer.from(`mini ${width} ${image.length}`),
  );
  let live = false;
  let picked: string | undefined;
  let time = 0;
  const lmuInstall = vi.fn(async () => install as string | null);
  const build = (cacheBytes?: number) =>
    photos({
      directory: data,
      lmuInstall,
      pickDirectory: async () => picked,
      thumbnail,
      paused: () => live,
      cacheBytes,
      now: () => time,
    });
  return {
    root,
    folder,
    outside,
    data,
    thumbnail,
    lmuInstall,
    build,
    hub: build(),
    live: (value: boolean) => {
      live = value;
    },
    pick: (path: string | undefined) => {
      picked = path;
    },
    later: () => {
      time += 60_000;
    },
  };
}
type World = Awaited<ReturnType<typeof world>>;
const list = (hub: World["hub"]) =>
  hub.request({ op: "list" }) as Promise<PhotoList>;
const show = (hub: World["hub"], key: `serie:${string}` = "serie:a") =>
  hub.request({ op: "show", key }) as Promise<PhotoShown>;
const serve = (hub: World["hub"], id: string | null, width = 640) =>
  hub.serve(photoUrl(id ?? "", width));
async function tree(path: string) {
  const found: string[] = [];
  for (const name of (await readdir(path)).sort()) {
    const info = await stat(join(path, name));
    found.push(`${name} ${info.size} ${info.mtimeMs}`);
  }
  return found;
}

describe("carpeta de fotos", () => {
  it("sin carpeta o vacía no hay foto, y nada se lee al arrancar", async () => {
    const missing = await world({ create: false });
    expect(missing.lmuInstall).not.toHaveBeenCalled();
    expect(await list(missing.hub)).toEqual({
      state: "missing",
      folder: "lmu",
      photos: [],
    });
    expect(await show(missing.hub)).toEqual({ id: null, choice: "auto" });
    await expect(stat(missing.folder)).rejects.toThrow();
    const empty = await world();
    expect((await list(empty.hub)).state).toBe("empty");
    empty.lmuInstall.mockResolvedValue(null);
    empty.later();
    expect((await list(empty.hub)).state).toBe("missing");
  });

  it("no sigue enlaces que salgan de la carpeta", async () => {
    const w = await world();
    const secret = join(w.outside, "secreta.png");
    await writeFile(secret, png(3));
    await writeFile(join(w.folder, "propia.png"), png(4));
    await link(secret, join(w.folder, "duro.png"));
    await symlink(secret, join(w.folder, "simbolico.png"), "file");
    await symlink(w.outside, join(w.folder, "union.png"), "junction");
    await mkdir(join(w.folder, "dentro"));
    await writeFile(join(w.folder, "dentro", "honda.png"), png(5));
    const found = await readFolder(w.folder);
    expect(found?.photos.map((p) => p.name)).toEqual(["propia.png"]);
  });

  it("una foto cambiada por un enlace después de listarla no se sirve", async () => {
    const w = await world();
    const path = join(w.folder, "a.png");
    await writeFile(path, png(4));
    await writeFile(join(w.outside, "secreta.png"), png(3));
    const { id } = await show(w.hub);
    await rm(path);
    await symlink(join(w.outside, "secreta.png"), path, "file");
    expect((await serve(w.hub, id)).status).toBe(404);
    expect(w.thumbnail).not.toHaveBeenCalled();
  });

  it("descarta lo que dice ser imagen y no lo es, y lo enorme", async () => {
    const w = await world();
    await writeFile(join(w.folder, "buena.png"), png(1));
    await writeFile(
      join(w.folder, "texto.jpg"),
      "no soy una imagen ".repeat(9),
    );
    await writeFile(
      join(w.folder, "exe.png"),
      Buffer.from(`MZ${"x".repeat(99)}`),
    );
    await writeFile(join(w.folder, "vacia.webp"), "");
    await writeFile(join(w.folder, "lienzo.png"), hugePng(16_000, 16_000));
    await writeFile(join(w.folder, "ancha.png"), hugePng(20_000, 10));
    await writeFile(join(w.folder, "pesada.png"), png(2));
    await truncate(join(w.folder, "pesada.png"), folderLimits.bytes + 1);
    await writeFile(join(w.folder, "otra.gif"), png(2));
    const found = await readFolder(w.folder);
    expect(found?.photos.map((p) => p.name)).toEqual(["buena.png"]);
  });

  it("enseña como mucho las más recientes", async () => {
    const w = await world();
    const before = folderLimits.photos;
    folderLimits.photos = 2;
    try {
      for (const [index, name] of ["vieja", "media", "nueva"].entries()) {
        await writeFile(join(w.folder, `${name}.png`), png(index));
        await utimes(join(w.folder, `${name}.png`), index + 1, index + 1);
      }
      const found = await readFolder(w.folder);
      expect(found?.photos.map((p) => p.name)).toEqual([
        "nueva.png",
        "media.png",
      ]);
    } finally {
      folderLimits.photos = before;
    }
  });
});

describe("cuál toca", () => {
  it("reparte estable, sin rutas ni nombres, y respeta la elección", async () => {
    const w = await world();
    for (const n of [1, 2, 3])
      await writeFile(join(w.folder, `mi-captura-${n}.png`), png(n, 8 + n));
    const first = await show(w.hub);
    expect(first.id).toMatch(/^[0-9a-f]{32}$/);
    const body = await (await serve(w.hub, first.id)).text();
    // Nunca se amplía: el ancho pedido se queda en el de la foto.
    expect(body).toMatch(/^mini (9|10|11) /);
    // Con capturas nuevas y otra sesión sigue la misma foto.
    for (let n = 4; n < 20; n++)
      await writeFile(join(w.folder, `mi-captura-${n}.png`), png(n, 8 + n));
    const again = w.build();
    const second = await show(again);
    expect(await (await serve(again, second.id)).text()).toBe(body);
    const all = await list(again);
    expect(JSON.stringify([all, second])).not.toMatch(
      /captura|fotos-|ScreenShots/,
    );
    const chosen = all.photos.find((id) => id !== second.id) as string;
    expect(
      await again.request({ op: "choose", key: "serie:a", choice: chosen }),
    ).toEqual({ id: chosen, choice: "chosen" });
    expect(
      await again.request({ op: "choose", key: "serie:a", choice: "none" }),
    ).toEqual({ id: null, choice: "none" });
    expect(await show(w.build())).toEqual({ id: null, choice: "none" });
    expect(
      await again.request({ op: "choose", key: "serie:a", choice: "auto" }),
    ).toEqual({ id: second.id, choice: "auto" });
  });

  it("si la elegida desaparece, vuelve a la automática", async () => {
    const w = await world();
    await writeFile(join(w.folder, "a.png"), png(1));
    await writeFile(join(w.folder, "b.png"), png(2, 9));
    const auto = await show(w.hub);
    const other = (await list(w.hub)).photos.find((id) => id !== auto.id);
    await w.hub.request({
      op: "choose",
      key: "serie:a",
      choice: other as string,
    });
    const chosenName = JSON.parse(
      await readFile(join(w.data, "fotos.json"), "utf8"),
    ).chosen["serie:a"];
    await rm(join(w.folder, chosenName));
    expect((await serve(w.hub, other as string)).status).toBe(404);
    expect(await show(w.hub)).toEqual({ id: auto.id, choice: "auto" });
  });

  it("cambia de carpeta, vuelve a la de LMU y no escribe en ninguna", async () => {
    const w = await world();
    await writeFile(join(w.folder, "lmu.png"), png(1));
    await writeFile(join(w.outside, "mia-1.png"), png(2));
    await writeFile(join(w.outside, "mia-2.png"), png(3));
    const before = [await tree(w.folder), await tree(w.outside)];
    const lmu = await show(w.hub);
    w.pick(undefined);
    expect(
      (await w.hub.request({ op: "pickFolder" })) as PhotoList,
    ).toMatchObject({ folder: "lmu" });
    w.pick(w.outside);
    const custom = (await w.hub.request({ op: "pickFolder" })) as PhotoList;
    expect(custom).toMatchObject({ state: "ready", folder: "custom" });
    expect(custom.photos).toHaveLength(2);
    expect(custom.photos).not.toContain(lmu.id);
    const shown = await show(w.hub);
    expect(custom.photos).toContain(shown.id);
    await serve(w.hub, shown.id);
    expect((await list(w.build())).folder).toBe("custom");
    expect(await w.hub.request({ op: "lmuFolder" })).toMatchObject({
      folder: "lmu",
      photos: [lmu.id],
    });
    expect([await tree(w.folder), await tree(w.outside)]).toEqual(before);
  });
});

describe("miniaturas", () => {
  it("se hacen una vez y la caché tiene límite", async () => {
    const w = await world();
    await writeFile(join(w.folder, "a.png"), png(1, 3000, 10));
    const hub = w.build(30);
    const { id } = await show(hub);
    await Promise.all([serve(hub, id), serve(hub, id)]);
    await serve(hub, id);
    expect(w.thumbnail.mock.calls.length).toBeLessThanOrEqual(2);
    await serve(hub, id, 1280);
    await serve(hub, id, 320);
    const cache = await readdir(join(w.data, "fotos-cache"));
    let total = 0;
    for (const name of cache)
      total += (await stat(join(w.data, "fotos-cache", name))).size;
    expect(total).toBeLessThanOrEqual(30);
    expect(cache.join()).not.toContain("a.png");
  });

  it("solo admite su forma de dirección", async () => {
    const w = await world();
    await writeFile(join(w.folder, "a.png"), png(1));
    const { id } = await show(w.hub);
    for (const url of [
      `app://hub/foto/${id}?w=641`,
      `app://hub/foto/${id}`,
      "app://hub/foto/..%2Fa.png?w=640",
      "app://hub/foto/a.png?w=640",
    ])
      expect((await w.hub.serve(url)).status).toBe(403);
    expect((await serve(w.hub, "0".repeat(32))).status).toBe(404);
  });

  it("en pista no lee la carpeta ni genera nada", async () => {
    const w = await world();
    await writeFile(join(w.folder, "a.png"), png(1));
    w.live(true);
    expect((await list(w.hub)).state).toBe("paused");
    expect(await show(w.hub)).toEqual({ id: null, choice: "auto" });
    expect(w.lmuInstall).not.toHaveBeenCalled();
    w.live(false);
    const { id } = await show(w.hub);
    w.live(true);
    expect((await serve(w.hub, id)).status).toBe(503);
    expect(w.thumbnail).not.toHaveBeenCalled();
  });

  it("un fallo no deja nombres ni rutas en el registro", async () => {
    const log = vi.spyOn(console, "error").mockImplementation(() => {});
    const w = await world();
    await writeFile(join(w.folder, "privada.png"), png(1));
    w.thumbnail.mockRejectedValueOnce(new Error("privada.png rota"));
    const { id } = await show(w.hub);
    expect((await serve(w.hub, id)).status).toBe(404);
    await mkdir(join(w.data, "fotos.json.tmp"), { recursive: true });
    await w.hub.request({ op: "choose", key: "serie:a", choice: "none" });
    expect(JSON.stringify(log.mock.calls)).not.toMatch(/privada|fotos-/);
    log.mockRestore();
  });
});

describe("cabeceras", () => {
  const size = (data: Buffer) =>
    imageSize(async (at, length) => data.subarray(at, at + length));
  it("lee el tamaño de png, jpg y webp", async () => {
    expect(await size(png(1, 8, 6))).toEqual({ width: 8, height: 6 });
    const jpeg = Buffer.from(
      "ffd8ffe000104a46494600010100000100010000ffc0001108087010e0" +
        "03011100021101031101",
      "hex",
    );
    expect(await size(jpeg)).toEqual({ width: 4320, height: 2160 });
    const riff = (chunk: string, body: number[]) =>
      Buffer.concat([
        Buffer.from(`RIFF\0\0\0\0WEBP${chunk}\0\0\0\0`, "latin1"),
        Buffer.from(body),
        Buffer.alloc(8),
      ]);
    expect(
      await size(riff("VP8X", [0, 0, 0, 0, 0xff, 0x0e, 0, 0x6f, 8, 0])),
    ).toEqual({ width: 3840, height: 2160 });
    expect(
      await size(riff("VP8 ", [0, 0, 0, 0x9d, 1, 0x2a, 0x80, 7, 0x38, 4])),
    ).toEqual({ width: 1920, height: 1080 });
    expect(await size(riff("VP8L", [0x2f, 9, 0x40, 1, 0]))).toEqual({
      width: 10,
      height: 6,
    });
    expect(await size(jpeg.subarray(0, 22))).toBeNull();
  });
});

describe("lo que cruza", () => {
  it("la pantalla ni pide ni recibe la carpeta de LMU", () => {
    const ask = { kind: "photosFolderRequest" };
    const answer = { kind: "photosFolder", path: "C:\\Juegos\\LMU" };
    expect(isUiMessage(ask)).toBe(true);
    expect(isRendererMessage(ask)).toBe(false);
    expect(isHostMessage(answer)).toBe(true);
    const post = vi.fn();
    postHostMessageToRenderer(answer as never, post);
    expect(post).not.toHaveBeenCalled();
  });
  it("las peticiones de la pantalla son cerradas", () => {
    expect(isPhotosRequest({ op: "show", key: "perfil:pro" })).toBe(true);
    for (const bad of [
      { op: "show", key: "__proto__" },
      { op: "show", key: "serie:" },
      { op: "choose", key: "serie:a", choice: "..\\a.png" },
      { op: "pickFolder", path: "C:\\" },
      { op: "leer" },
    ])
      expect(isPhotosRequest(bad)).toBe(false);
    expect([100, 640, 700, 5000].map(photoWidth)).toEqual([
      320, 640, 1280, 1920,
    ]);
  });
});

describe("circuitos", () => {
  it("salen de los trazados del motor y casan con el calendario", async () => {
    const file = await generate();
    expect(file).toContain("circuit-de-la-sarthe");
    for (const circuit of circuits)
      expect(file).toContain(circuit.path.slice(0, 80));
    for (const name of [
      "Fuji",
      "Le Mans (WEC)",
      "Portimao (WEC)",
      "Qatar (Short)",
      "Imola (ELMS)",
      "Interlagos (WEC)",
      "Sebring (WEC)",
      "Spa (WEC)",
      "Autódromo José Carlos Pace",
    ])
      expect(trazado(name), name).toBeTruthy();
    expect(trazado("Silverstone (National)")).toBeUndefined();
    expect(trazado("Road Atlanta (RC)")).toBeUndefined();
  });
});
