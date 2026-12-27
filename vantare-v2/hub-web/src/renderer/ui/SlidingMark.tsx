import { useLayoutEffect, useRef } from "react";

/** Lo elegido, por orden: el que abre un panel manda sobre la sección. */
const chosen = [
  '[data-flyout-trigger][aria-expanded="true"]',
  '[aria-current="page"]',
  '[aria-selected="true"]',
  '[aria-pressed="true"]',
  // radios: `checked` no es un atributo que se pueda observar
  "[data-chosen]",
];
const watched = [
  "aria-current",
  "aria-selected",
  "aria-pressed",
  "aria-expanded",
  "data-shown",
  "data-chosen",
];

/**
 * La marca de lo elegido, que se desliza de una opción a otra. Va como hijo del
 * grupo (menú, segmentos o pestañas); el contenido cambia al instante.
 */
export function SlidingMark() {
  const ref = useRef<HTMLSpanElement>(null);
  useLayoutEffect(() => {
    const mark = ref.current;
    const box = mark?.parentElement;
    if (!mark || !box) return;
    box.dataset.slide = "";
    let last = "";
    const place = () => {
      let item: HTMLElement | null = null;
      for (const selector of chosen) {
        item = box.querySelector<HTMLElement>(selector);
        if (item) break;
      }
      if (!item?.offsetWidth) {
        // Sin nada elegido (u oculto): al volver aparece en su sitio, sin viaje.
        last = "";
        delete mark.dataset.on;
        delete mark.dataset.ready;
        return;
      }
      let x = 0;
      let y = 0;
      for (
        let node: HTMLElement | null = item;
        node && node !== box;
        node = node.offsetParent as HTMLElement | null
      ) {
        x += node.offsetLeft;
        y += node.offsetTop;
      }
      const next = `${x},${y},${item.offsetWidth},${item.offsetHeight}`;
      if (next === last) return;
      last = next;
      mark.style.transform = `translate(${x}px, ${y}px)`;
      mark.style.width = `${item.offsetWidth}px`;
      mark.style.height = `${item.offsetHeight}px`;
      mark.dataset.on = "";
      if (mark.dataset.ready !== undefined || reducedMotion(box)) return;
      // La primera vez se coloca sin moverse; a partir de aquí, se desliza.
      void mark.offsetWidth;
      mark.dataset.ready = "";
    };
    place();
    const resize =
      typeof ResizeObserver === "undefined"
        ? undefined
        : new ResizeObserver(place);
    const observe = () => {
      resize?.observe(box);
      for (const child of box.children) resize?.observe(child);
    };
    observe();
    const changes = new MutationObserver((records) => {
      if (records.some((record) => record.type === "childList")) observe();
      place();
    });
    changes.observe(box, {
      subtree: true,
      childList: true,
      attributes: true,
      attributeFilter: watched,
    });
    document.fonts?.ready.then(place);
    return () => {
      resize?.disconnect();
      changes.disconnect();
      delete box.dataset.slide;
    };
  }, []);
  return <span ref={ref} className="v-slide-mark" aria-hidden="true" />;
}

const reducedMotion = (box: Element) =>
  !!box.closest('[data-motion="reduced"]') ||
  !!window.matchMedia?.("(prefers-reduced-motion: reduce)").matches;
