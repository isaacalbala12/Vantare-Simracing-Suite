import { type ReactNode, useId } from "react";
import "./apartado.css";

/** Un título y, debajo, una tarjeta con filas. */
export function Apartado({
  title,
  action,
  children,
}: {
  title?: string;
  action?: ReactNode;
  children: ReactNode;
}) {
  const id = useId();
  return (
    <section className="h-apartado" aria-labelledby={title ? id : undefined}>
      {title && (
        <header>
          <h2 id={id}>{title}</h2>
          {action}
        </header>
      )}
      <div className="h-apartado-card">{children}</div>
    </section>
  );
}

/** Qué es a la izquierda, con una línea de detalle; lo que se hace, a la derecha. */
export function Fila({
  title,
  detail,
  bad = false,
  id,
  children,
}: {
  /** Para llegar hasta ella desde el buscador. */
  id?: string;
  title: ReactNode;
  detail?: ReactNode;
  /** Algo va mal y esta fila lo dice. */
  bad?: boolean;
  children?: ReactNode;
}) {
  return (
    <div className="h-fila" data-bad={bad || undefined} data-fila={id}>
      <div className="h-fila-text">
        <strong>{title}</strong>
        {detail && <p>{detail}</p>}
      </div>
      {children && <div className="h-fila-actions">{children}</div>}
    </div>
  );
}
