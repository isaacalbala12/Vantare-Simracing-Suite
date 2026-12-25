import { type ReactNode, type Ref, useEffect, useRef } from "react";
import "./home.css";

/** Botón grande y su menú de perfiles, pegados. */
export function Joined({ children }: { children: ReactNode }) {
  return <div className="h-joined">{children}</div>;
}
/**
 * Los botones de la tarjeta. Si el que tenía el foco desaparece al cambiar el
 * estado, el foco pasa al primero de los nuevos.
 */
export function Actions({
  step,
  children,
}: {
  step: string;
  children: ReactNode;
}) {
  const ref = useRef<HTMLDivElement>(null);
  const inside = useRef(false);
  useEffect(() => {
    const note = (event: FocusEvent) => {
      inside.current = !!ref.current?.contains(event.target as Node);
    };
    document.addEventListener("focusin", note);
    return () => document.removeEventListener("focusin", note);
  }, []);
  // biome-ignore lint/correctness/useExhaustiveDependencies: al cambiar de paso.
  useEffect(() => {
    if (inside.current && document.activeElement === document.body)
      ref.current?.querySelector<HTMLElement>("button:not(:disabled)")?.focus();
  }, [step]);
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
export function HomeFrame({
  frame,
  children,
}: {
  frame: Ref<HTMLDivElement>;
  children: ReactNode;
}) {
  return (
    <div className="h-home" ref={frame}>
      {children}
    </div>
  );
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
