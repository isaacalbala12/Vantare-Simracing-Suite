import type { ReactNode } from "react";
import "./kit.css";
import "./pagina.css";

/** Una pantalla: ocupa todo el alto del panel y no se desliza entera. */
export function Page({
  children,
  scroll = false,
}: {
  children: ReactNode;
  /** Solo para pantallas largas (Ajustes, Cuenta). */
  scroll?: boolean;
}) {
  return (
    <div className={`h h-page${scroll ? " h-page--scroll" : ""}`}>
      {children}
    </div>
  );
}
/** La frase que contesta a lo que vienes a mirar, su detalle y las acciones. */
export function PageHead({
  title,
  detail,
  actions,
}: {
  title: string;
  detail?: ReactNode;
  actions?: ReactNode;
}) {
  return (
    <header className="h-head">
      <div>
        <h1 tabIndex={-1}>{title}</h1>
        {detail && <p>{detail}</p>}
      </div>
      {actions && <div className="h-actions">{actions}</div>}
    </header>
  );
}
/** Lista con título sobre el fondo, sin tarjeta. */
export function Section({
  title,
  count,
  action,
  children,
}: {
  title: string;
  count?: number;
  action?: ReactNode;
  children: ReactNode;
}) {
  return (
    <section className="h-section">
      <div className="h-section-title">
        <h2>{title}</h2>
        {!!count && <small>{count}</small>}
        {action && <span className="h-end">{action}</span>}
      </div>
      <div className="h-list">{children}</div>
    </section>
  );
}
/** Tarjeta con borde: para lo que se edita o lo que va aparte del fondo. */
export function Panel({
  title,
  detail,
  action,
  children,
}: {
  title?: string;
  detail?: string;
  action?: ReactNode;
  children: ReactNode;
}) {
  return (
    <section className="h-panel">
      {title && (
        <div className="h-panel-title">
          <h2>{title}</h2>
          {detail && <small>{detail}</small>}
          {action && <span className="h-end">{action}</span>}
        </div>
      )}
      <div className="h-panel-body">{children}</div>
    </section>
  );
}
/** Dos columnas iguales; las dos de cada fila miden lo mismo de alto. */
export function Split({ children }: { children: ReactNode }) {
  return <div className="h-split">{children}</div>;
}
