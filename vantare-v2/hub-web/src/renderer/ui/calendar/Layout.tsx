import type { ReactNode } from "react";
import { Button } from "../Button";
import "./calendar.css";

/** Filtros arriba, tabla a la izquierda y ficha fija a la derecha. */
export function Split({ children }: { children: ReactNode }) {
  return <div className="v-cal-split">{children}</div>;
}
/** Aviso corto de una línea con su reintento. */
export function Warning({
  text,
  retry,
  retryLabel,
  disabled,
}: {
  text: string;
  retry: () => void;
  retryLabel: string;
  disabled: boolean;
}) {
  return (
    <div role="status" className="v-cal-warnline">
      <p>{text}</p>
      <Button size="sm" onClick={retry} disabled={disabled}>
        {retryLabel}
      </Button>
    </div>
  );
}
