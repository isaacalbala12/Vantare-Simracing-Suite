import type { Palette } from "../../../contract/generated/contract";

/** Una ventana en pequeño con los colores del tema. */
export function Muestra({
  palette,
  scheme,
}: {
  palette: Palette;
  scheme: "dark" | "light";
}) {
  return (
    <span
      className="v-muestra v-palette-preview-colors"
      data-palette={palette}
      data-scheme={scheme}
      aria-hidden="true"
    >
      <i />
      <b />
      <em />
    </span>
  );
}
