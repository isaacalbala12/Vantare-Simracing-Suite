import { useSyncExternalStore } from "react";
import { autoScale, windowZoomLimit } from "../../window-zoom";
import { viewportSize } from "../bridge/viewport";

export const currentZoomLimit = () => {
  const { width, height } = viewportSize();
  // En lo que elige la persona: la parte automática ya va descontada.
  return windowZoomLimit(width, height) / autoScale(width, height);
};
function subscribe(refresh: () => void) {
  window.addEventListener("resize", refresh);
  return () => window.removeEventListener("resize", refresh);
}
export function useWindowZoomLimit() {
  return useSyncExternalStore(subscribe, currentZoomLimit);
}
