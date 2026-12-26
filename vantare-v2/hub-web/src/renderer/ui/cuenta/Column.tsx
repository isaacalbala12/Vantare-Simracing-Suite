import type { ReactNode } from "react";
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
