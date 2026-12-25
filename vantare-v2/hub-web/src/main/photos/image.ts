// Qué es un fichero según su contenido, no según su nombre: jpg, png o webp, y
// cuánto mide. Se lee a trozos; nada se decodifica.
export type ReadAt = (position: number, length: number) => Promise<Buffer>;
export type Size = { width: number; height: number };

/** Hasta 8K con margen. Lo que pase de aquí no se abre. */
export const imageLimits = { side: 16_384, pixels: 70_000_000 };

async function png(read: ReadAt): Promise<Size | null> {
  const head = await read(12, 12);
  return head.length === 12 && head.toString("latin1", 0, 4) === "IHDR"
    ? { width: head.readUInt32BE(4), height: head.readUInt32BE(8) }
    : null;
}

async function jpeg(read: ReadAt): Promise<Size | null> {
  let position = 2;
  // Saltos de sección en sección hasta la que declara el tamaño.
  for (let segment = 0; segment < 200; segment++) {
    const head = await read(position, 9);
    if (head.length < 4 || head[0] !== 0xff) return null;
    const marker = head[1];
    if (marker === 0xff) {
      position++;
      continue;
    }
    if (
      marker >= 0xc0 &&
      marker <= 0xcf &&
      ![0xc4, 0xc8, 0xcc].includes(marker)
    )
      return head.length < 9
        ? null
        : { width: head.readUInt16BE(7), height: head.readUInt16BE(5) };
    if (marker === 0xd9 || marker === 0xda) return null;
    position += 2 + head.readUInt16BE(2);
  }
  return null;
}

async function webp(read: ReadAt): Promise<Size | null> {
  const chunk = await read(12, 18);
  if (chunk.length < 18) return null;
  switch (chunk.toString("latin1", 0, 4)) {
    case "VP8 ":
      return {
        width: chunk.readUInt16LE(14) & 0x3fff,
        height: chunk.readUInt16LE(16) & 0x3fff,
      };
    case "VP8L": {
      if (chunk[8] !== 0x2f) return null;
      const bits = chunk.readUInt32LE(9);
      return {
        width: (bits & 0x3fff) + 1,
        height: ((bits >>> 14) & 0x3fff) + 1,
      };
    }
    case "VP8X":
      return {
        width: chunk.readUIntLE(12, 3) + 1,
        height: chunk.readUIntLE(15, 3) + 1,
      };
    default:
      return null;
  }
}

/** El tamaño de una imagen admitida; null si no lo es o se pasa. */
export async function imageSize(read: ReadAt): Promise<Size | null> {
  const magic = await read(0, 12);
  if (magic.length < 12) return null;
  const size = magic
    .subarray(0, 8)
    .equals(Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]))
    ? await png(read)
    : magic[0] === 0xff && magic[1] === 0xd8 && magic[2] === 0xff
      ? await jpeg(read)
      : magic.toString("latin1", 0, 4) === "RIFF" &&
          magic.toString("latin1", 8, 12) === "WEBP"
        ? await webp(read)
        : null;
  return size &&
    size.width > 0 &&
    size.height > 0 &&
    size.width <= imageLimits.side &&
    size.height <= imageLimits.side &&
    size.width * size.height <= imageLimits.pixels
    ? size
    : null;
}
