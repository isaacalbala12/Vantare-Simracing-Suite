import { useSyncExternalStore } from "react";

/** La ventana mide `width` px o menos (también por el zoom). */
export function useNarrow(width: number) {
  const query = `(max-width: ${width}px)`;
  return useSyncExternalStore(
    (change) => {
      const media = window.matchMedia?.(query);
      media?.addEventListener("change", change);
      return () => media?.removeEventListener("change", change);
    },
    () => window.matchMedia?.(query).matches ?? false,
  );
}
