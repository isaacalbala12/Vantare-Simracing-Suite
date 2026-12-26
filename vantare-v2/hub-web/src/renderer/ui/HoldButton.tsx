import { type ReactNode, useEffect, useRef, useState } from "react";
import "./hold-button.css";

export const holdMs = 1200;

/**
 * Para lo que no se deshace: hay que mantenerlo pulsado, con el ratón o con
 * Espacio o Intro. Un lector de pantalla, que solo sabe hacer clic, confirma
 * con un clic.
 */
export function HoldButton({
  children,
  disabled = false,
  variant = "neutral",
  onConfirm,
}: {
  children: ReactNode;
  disabled?: boolean;
  variant?: "neutral" | "danger" | "primary";
  onConfirm: () => void;
}) {
  const [holding, setHolding] = useState(false);
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined);
  const stop = () => {
    clearTimeout(timer.current);
    timer.current = undefined;
    setHolding(false);
  };
  const confirm = useRef(onConfirm);
  confirm.current = onConfirm;
  const start = () => {
    if (disabled || timer.current) return;
    setHolding(true);
    timer.current = setTimeout(() => {
      stop();
      confirm.current();
    }, holdMs);
  };
  useEffect(() => () => clearTimeout(timer.current), []);
  useEffect(() => {
    if (disabled) {
      clearTimeout(timer.current);
      timer.current = undefined;
      setHolding(false);
    }
  }, [disabled]);
  return (
    <button
      type="button"
      className={`v-button v-button--${variant} v-button--md v-hold`}
      data-holding={holding || undefined}
      disabled={disabled}
      onPointerDown={(event) => {
        if (event.button === 0) start();
      }}
      onPointerUp={stop}
      onPointerLeave={stop}
      onPointerCancel={stop}
      onBlur={stop}
      onKeyDown={(event) => {
        if (event.key !== " " && event.key !== "Enter") return;
        // Sin esto, Intro haría clic al momento.
        event.preventDefault();
        if (!event.repeat) start();
      }}
      onKeyUp={(event) => {
        if (event.key !== " " && event.key !== "Enter") return;
        event.preventDefault();
        stop();
      }}
      onClick={(event) => {
        if (event.detail === 0 && !disabled) confirm.current();
      }}
    >
      <span className="v-button-label">{children}</span>
    </button>
  );
}
