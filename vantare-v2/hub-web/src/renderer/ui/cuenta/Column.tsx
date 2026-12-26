import type { ReactNode } from "react";
import { accountText } from "../../i18n/account.es";
import "./cuenta.css";

/** La columna de Cuenta. */
export function Column({ children }: { children: ReactNode }) {
  return <div className="v-cuenta">{children}</div>;
}
export function Note({ children }: { children: ReactNode }) {
  return (
    <p className="h-note" role="status">
      {children}
    </p>
  );
}
/** Sin sesión no hay nombre que titule la pantalla. */
export function Title() {
  return <h1 className="v-sr-only">{accountText.title}</h1>;
}
