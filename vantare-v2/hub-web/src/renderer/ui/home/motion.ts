import { useLayoutEffect, useRef, useSyncExternalStore } from "react";

const calm = (node: Element) =>
  !!node.closest('[data-motion="reduced"]') ||
  !!window.matchMedia?.("(prefers-reduced-motion: reduce)").matches;

/** Lo que aparece se funde (200 ms) y lo que cambia de sitio se desliza (300 ms). */
export function useFlip<T extends HTMLElement>() {
  const ref = useRef<T>(null);
  const seen = useRef(new Map<string, DOMRect>());
  useLayoutEffect(() => {
    const root = ref.current;
    if (!root) return;
    const before = seen.current;
    const after = new Map<string, DOMRect>();
    for (const node of root.querySelectorAll<HTMLElement>("[data-f]")) {
      const key = node.dataset.f ?? "";
      const box = node.getBoundingClientRect();
      after.set(key, box);
      if (!before.size || !node.animate || calm(node)) continue;
      const old = before.get(key);
      if (!old)
        node.animate([{ opacity: 0 }, { opacity: 1 }], {
          duration: 200,
          easing: "ease-out",
        });
      else if (old.left !== box.left || old.top !== box.top)
        node.animate(
          [
            {
              transform: `translate(${old.left - box.left}px,${old.top - box.top}px)`,
            },
            { transform: "none" },
          ],
          { duration: 300, easing: "cubic-bezier(0.2, 0.75, 0.25, 1)" },
        );
    }
    seen.current = after;
  });
  return ref;
}
const resize = (listener: () => void) => {
  window.addEventListener("resize", listener);
  return () => window.removeEventListener("resize", listener);
};
/** Cuántas filas caben en cada columna de salidas. */
export function useRows() {
  return useSyncExternalStore(resize, () =>
    window.innerHeight >= 1000 ? 6 : window.innerHeight >= 860 ? 4 : 3,
  );
}
