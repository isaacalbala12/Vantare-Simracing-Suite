// La ventana de "Colocar en pantalla": el lienzo de siempre a escala 1:1 sobre
// el juego, con una barra pequeña.
import { type PointerEvent, useEffect, useRef, useState } from "react";
import { placeText as t } from "../../i18n/studio-place";
import { useStudio } from "../../screens/studio/state";
import { Button } from "../Button";
import { hubKeys } from "../hub-shortcuts";
import { CanvasStage } from "./CanvasStage";
import "./focus.css";
import "./studio-states.css";
import "./place.css";

const send = (command: "ready" | "beat" | "close" | "fail") =>
  void window.vantare?.place?.(command);

export function PlaceScreen() {
  const studio = useStudio();
  const view = studio.view;
  const selected =
    view?.instances.find((item) => item.id === studio.selected) ??
    view?.instances[0];
  const usable = view?.state === "ready" && view.canvas !== null;
  const [bar, setBar] = useState<readonly [number, number]>([0, 0]);
  const drag = useRef<{ x: number; y: number } | undefined>(undefined);
  // Latido: sin él en 5 s, el proceso principal cierra la ventana.
  useEffect(() => {
    const beat = setInterval(send, 1000, "beat");
    return () => clearInterval(beat);
  }, []);
  const loaded = !!view;
  useEffect(() => {
    if (!loaded) return;
    // Un respiro para que se pinte antes de enseñar la ventana.
    const painted = setTimeout(send, 50, usable ? "ready" : "fail");
    return () => clearTimeout(painted);
  }, [loaded, usable]);
  const history = (method: "studio.undo" | "studio.redo") => {
    if (!view || studio.isBusy()) return;
    if (method === "studio.undo" ? !view.canUndo : !view.canRedo) return;
    void studio.execute({ method, baseRevision: view.revision });
  };
  const latest = useRef(history);
  latest.current = history;
  useEffect(() => {
    const key = (event: KeyboardEvent) => {
      // Con un gesto a medias, el lienzo ya se ha quedado con la tecla.
      if (event.defaultPrevented || event.repeat) return;
      if (event.key === "Escape") return send("close");
      if (event.ctrlKey === event.metaKey || event.altKey) return;
      const name = event.key.toLowerCase();
      const redo =
        (name === hubKeys.redo && !event.shiftKey) ||
        (name === hubKeys.undo && event.shiftKey);
      if (name !== hubKeys.undo && !redo) return;
      event.preventDefault();
      latest.current(redo ? "studio.redo" : "studio.undo");
    };
    window.addEventListener("keydown", key);
    return () => window.removeEventListener("keydown", key);
  }, []);
  const down = (event: PointerEvent<HTMLElement>) => {
    if (event.button !== 0 || (event.target as Element).closest("button"))
      return;
    drag.current = { x: event.clientX - bar[0], y: event.clientY - bar[1] };
    event.currentTarget.setPointerCapture?.(event.pointerId);
  };
  return (
    <main className="h v-place">
      {usable && (
        <CanvasStage
          inPlace
          view={view}
          selected={selected}
          onSelect={studio.setSelected}
        />
      )}
      <div
        className="v-place-bar"
        role="toolbar"
        aria-label={t.bar}
        style={{ translate: `calc(-50% + ${bar[0]}px) ${bar[1]}px` }}
        onPointerDown={down}
        onPointerMove={(event) => {
          if (drag.current)
            setBar([
              event.clientX - drag.current.x,
              event.clientY - drag.current.y,
            ]);
        }}
        onPointerUp={() => {
          drag.current = undefined;
        }}
        onLostPointerCapture={() => {
          drag.current = undefined;
        }}
      >
        <h1>{t.title}</h1>
        <Button
          size="sm"
          variant="ghost"
          disabled={!view?.canUndo}
          onClick={() => history("studio.undo")}
        >
          {t.undo}
        </Button>
        <Button
          size="sm"
          variant="ghost"
          disabled={!view?.canRedo}
          onClick={() => history("studio.redo")}
        >
          {t.redo}
        </Button>
        <Button size="sm" variant="primary" onClick={() => send("close")}>
          {t.done}
        </Button>
      </div>
    </main>
  );
}
