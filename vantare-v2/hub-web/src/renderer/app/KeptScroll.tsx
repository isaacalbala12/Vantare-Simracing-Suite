import { useEffect, useState } from "react";
import { useMemory } from "./kept";
import { useUi } from "./UiState";

type Places = Map<string, readonly [number, number]>;

/** Dónde está un elemento dentro de la pantalla, sin referencias al nodo. */
function path(element: Element, root: Element) {
  const parts: string[] = [];
  for (
    let node: Element | null = element;
    node && node !== root;
    node = node.parentElement
  )
    parts.unshift(
      `${node.localName}#${node.id}.${node.classList.item(0) ?? ""}`,
    );
  return parts.join(">");
}

/**
 * El desplazamiento de cada lista de una pantalla, para dejarla donde estaba.
 * La pestaña va en la ruta: el id de su panel la distingue. Solo restaura lo
 * que nadie más haya movido, y nada si la pantalla se abre con un destino.
 */
export function KeptScroll({ section }: { section: string }) {
  const memory = useMemory();
  const destination = useUi(
    (state) =>
      !!(
        state.raceRequested ||
        state.settingsRequested ||
        state.settingsRow ||
        state.testingReportsRequested
      ),
  );
  // Al entrar: la pantalla lo consume enseguida.
  const [aimed] = useState(destination);
  useEffect(() => {
    const root = document.querySelector("main") ?? document.body;
    const key = `scroll:${section}`;
    const epoch = memory.epoch();
    const places: Places = memory.get<Places>(key) ?? new Map();
    const pending = new Map(aimed ? [] : places);
    // Dónde dejó esto cada elemento: en otro sitio, lo ha movido otro.
    const left = new WeakMap<Element, readonly [number, number]>();
    const moved = (element: Element) => {
      const [top, side] = left.get(element) ?? [0, 0];
      return element.scrollTop !== top || element.scrollLeft !== side;
    };
    const restore = () => {
      if (!pending.size) return;
      for (const element of root.querySelectorAll("*")) {
        const at = path(element, root);
        const place = pending.get(at);
        if (!place) continue;
        if (moved(element)) {
          pending.delete(at);
          continue;
        }
        element.scrollTop = place[0];
        element.scrollLeft = place[1];
        left.set(element, [element.scrollTop, element.scrollLeft]);
        // Si aún no ha llegado el contenido, se vuelve a probar.
        if (element.scrollTop >= place[0] - 1) pending.delete(at);
      }
    };
    // En cuanto la persona toca algo, manda ella.
    const touched = () => pending.clear();
    // Lo que no ha vuelto en unos segundos ya no vuelve: no se busca más.
    const given = setTimeout(touched, 5000);
    const scrolled = (event: Event) => {
      const element = event.target;
      if (!(element instanceof Element) || !root.contains(element)) return;
      const at = path(element, root);
      if (pending.has(at)) {
        if (!moved(element)) return;
        pending.delete(at);
      }
      if (epoch !== memory.epoch()) return;
      places.set(at, [element.scrollTop, element.scrollLeft]);
      memory.set(key, places);
    };
    const interactions = ["wheel", "pointerdown", "keydown"] as const;
    for (const type of interactions)
      root.addEventListener(type, touched, { capture: true, passive: true });
    root.addEventListener("scroll", scrolled, true);
    const observer = new MutationObserver(restore);
    observer.observe(root, { childList: true, subtree: true });
    restore();
    return () => {
      clearTimeout(given);
      observer.disconnect();
      for (const type of interactions)
        root.removeEventListener(type, touched, true);
      root.removeEventListener("scroll", scrolled, true);
    };
  }, [memory, section, aimed]);
  return null;
}
