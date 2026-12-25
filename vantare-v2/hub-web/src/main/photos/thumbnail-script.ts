/**
 * Lo que ejecuta la ventana oculta: decodifica fuera del hilo principal, encoge
 * y devuelve un JPEG. Solo recibe los bytes de la imagen y el ancho.
 */
export function thumbnailScript(image: Buffer, width: number) {
  return `(async () => {
    const bytes = Uint8Array.fromBase64("${image.toString("base64")}");
    const bitmap = await createImageBitmap(new Blob([bytes]), {
      resizeWidth: ${Math.trunc(width)}, resizeQuality: "high" });
    const canvas = new OffscreenCanvas(bitmap.width, bitmap.height);
    canvas.getContext("2d").drawImage(bitmap, 0, 0);
    bitmap.close();
    const jpeg = await canvas.convertToBlob({ type: "image/jpeg", quality: 0.84 });
    return new Uint8Array(await jpeg.arrayBuffer());
  })()`;
}
