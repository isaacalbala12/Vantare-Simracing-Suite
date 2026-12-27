import { useLayoutEffect, useRef, useState, useSyncExternalStore } from "react";

const calm = (node: Element) =>
  !!node.closest('[data-motion="reduced"]') ||
  document.documentElement.dataset.motion === "reduced" ||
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
/** Retiene 120 ms lo que se va, en su sitio, para que se desvanezca. */
export function useLeaving<T extends { id: string }>(
  items: T[],
): (T & { leaving?: boolean })[] {
  const last = useRef<T[]>(items);
  const [gone, setGone] = useState<{ item: T; index: number }[]>([]);
  useLayoutEffect(() => {
    const here = new Set(items.map((item) => item.id));
    const left = last.current.flatMap((item, index) =>
      here.has(item.id) ? [] : [{ item, index }],
    );
    last.current = items;
    if (!left.length || calm(document.body)) return;
    setGone((list) => [...list, ...left]);
    window.setTimeout(
      () => setGone((list) => list.filter((entry) => !left.includes(entry))),
      120,
    );
  });
  const shown: (T & { leaving?: boolean })[] = [...items];
  for (const { item, index } of gone)
    if (!shown.some((other) => other.id === item.id))
      shown.splice(index, 0, { ...item, leaving: true });
  return shown;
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
