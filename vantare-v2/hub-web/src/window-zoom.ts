import { defaultZoom, zoomLevels } from "./contract/generated/contract";

/** DIP client area; GPUI ui/lib.rs and gpui_windows/events.rs. */
export function windowZoomLimit(width: number, height: number): number {
  return Math.max(zoomLevels[0], Math.min(width / 1280, height / 720) * 100);
}
export function effectiveZoom(
  requested: number,
  width: number,
  height: number,
) {
  return Math.min(requested, windowZoomLimit(width, height));
}
/**
 * En ventanas grandes todo crece con ellas (maqueta A): el 100 % de la persona
 * se ve igual de grande a 1440×900 que a 2560×1440, sin media pantalla vacía.
 */
export function autoScale(width: number, height: number): number {
  return Math.max(1, Math.min(width / 1540, height / 900, 1.75));
}
/** Keep the requested preference when resizing, as GPUI does. */
export function zoomStep(value: number, direction: -1 | 0 | 1, limit: number) {
  if (direction === 0) return defaultZoom;
  if (direction < 0)
    return (
      [...zoomLevels].reverse().find((step) => step < Math.min(value, limit)) ??
      zoomLevels[0]
    );
  return (
    zoomLevels.find((step) => step > value && step <= limit + 0.001) ?? value
  );
}
