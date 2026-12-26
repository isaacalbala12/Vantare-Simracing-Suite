import { type DragEvent, useState } from "react";

/** Un dato que no vale sacude el campo (200 ms); con menos movimiento, nada. */
export function shake(field: HTMLElement) {
  if (
    document.documentElement.dataset.motion === "reduced" ||
    window.matchMedia?.("(prefers-reduced-motion: reduce)").matches
  )
    return;
  field.animate?.(
    [0, -6, 6, -3, 0].map((x) => ({ transform: `translateX(${x}px)` })),
    { duration: 200, easing: "ease-out" },
  );
}

/** Arrastrar para ordenar: las demás filas se apartan y dejan el hueco. */
export function useRowDrag(
  disabled: boolean,
  onMove: (from: number, to: number) => void,
) {
  const [drag, setDrag] = useState<{ from: number; to: number }>();
  const over = (event: DragEvent<HTMLElement>) => {
    event.preventDefault();
    const box = event.currentTarget.getBoundingClientRect();
    const count = event.currentTarget.children.length;
    if (!drag || !box.height || !count) return;
    const to = Math.max(
      0,
      Math.min(
        count - 1,
        Math.floor((event.clientY - box.top) / (box.height / count)),
      ),
    );
    if (to !== drag.to) setDrag({ ...drag, to });
  };
  return {
    start: (from: number) => () => setDrag({ from, to: from }),
    list: {
      // Al apartarse una fila cambia lo que hay bajo el puntero: eso llega como
      // «entrar», y sin aceptarlo soltar no vale.
      onDragEnter: over,
      onDragOver: over,
      // En la lista, no en la fila: la de destino se ha apartado y bajo el
      // puntero queda el hueco.
      onDrop: (event: DragEvent<HTMLElement>) => {
        event.preventDefault();
        if (!disabled && drag && drag.to !== drag.from)
          onMove(drag.from, drag.to);
        setDrag(undefined);
      },
    },
    row: (index: number) => ({
      "data-drag":
        drag === undefined
          ? undefined
          : index === drag.from
            ? "moving"
            : drag.from < index && index <= drag.to
              ? "up"
              : drag.to <= index && index < drag.from
                ? "down"
                : "rest",
      onDragEnd: () => setDrag(undefined),
    }),
  };
}
