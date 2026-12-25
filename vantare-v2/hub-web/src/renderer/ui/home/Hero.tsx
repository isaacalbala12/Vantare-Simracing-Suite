import { type ReactNode, useEffect, useRef } from "react";
import "./home.css";

/** Botón grande y su menú de perfiles, pegados. */
export function Joined({ children }: { children: ReactNode }) {
  return <div className="h-joined">{children}</div>;
}
/**
 * Los botones de la tarjeta. Si el que tenía el foco desaparece al cambiar el
 * estado, el foco pasa al primero de los nuevos; mientras no haya ninguno, al
 * título, y de ahí al botón en cuanto aparezca.
 */
export function Actions({ children }: { children: ReactNode }) {
  const ref = useRef<HTMLDivElement>(null);
  const inside = useRef(false);
  useEffect(() => {
    const note = (event: Event) => {
      const target = event.target as HTMLElement;
      // El título de la tarjeta solo guarda el sitio: no cuenta como salir.
      if (target.tagName === "H1") return;
      inside.current = !!ref.current?.contains(target);
    };
    document.addEventListener("focusin", note);
    document.addEventListener("pointerdown", note, true);
    return () => {
      document.removeEventListener("focusin", note);
      document.removeEventListener("pointerdown", note, true);
    };
  }, []);
  useEffect(() => {
    if (!inside.current) return;
    const home = ref.current?.closest(".h-home");
    const title = home?.querySelector<HTMLElement>("h1");
    const at = document.activeElement;
    if (at !== document.body && at !== title) return;
    const button = ref.current?.querySelector<HTMLElement>(
      "button:not(:disabled)",
    );
    if (button) button.focus();
    else if (at === document.body) title?.focus();
  });
  return (
    <div ref={ref} className="h-home-actions">
      {children}
    </div>
  );
}
/** Tras elegir una salida, el foco va a lo que toca hacer. */
export function focusActions() {
  requestAnimationFrame(() =>
    document
      .querySelector<HTMLElement>(".h-home-actions button:not(:disabled)")
      ?.focus({ preventScroll: true }),
  );
}
/** La pantalla entera: tarjeta y listas. */
export function HomeFrame({ children }: { children: ReactNode }) {
  return <div className="h-home">{children}</div>;
}
export function TitleRow({
  name,
  menu,
  note,
}: {
  name: string;
  menu?: ReactNode;
  note?: string;
}) {
  return (
    <>
      <h1 tabIndex={-1}>{name}</h1>
      {menu}
      {note && <small>{note}</small>}
    </>
  );
}
