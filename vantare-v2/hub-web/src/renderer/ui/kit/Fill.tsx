import type { CSSProperties, ReactNode } from "react";
import "./kit.css";

export type FillColor = "orange" | "blue" | "violet" | "pink" | "gray";
/** La franja de color que se llena: carrera (se acerca) o lanzamiento (avanza). */
export function Fill({
  color,
  progress,
  size = "row",
  footer,
  children,
}: {
  color: FillColor;
  /** De 0 a 1. */
  progress: number;
  size?: "row" | "hero";
  footer?: ReactNode;
  children: ReactNode;
}) {
  const part = Math.min(1, Math.max(0, progress));
  return (
    <div
      className={`h-fill h-fill--${size}`}
      data-color={color}
      data-empty={part === 0 || undefined}
      style={
        { "--h-part": part === 1 ? "112%" : `${part * 100}%` } as CSSProperties
      }
    >
      <div className="h-fill-band">
        <i className="h-fill-level" aria-hidden="true" />
        {children}
      </div>
      {footer}
    </div>
  );
}
/** Dibujo grande de fondo. Solo adorna. */
export function FillMark({ children }: { children: ReactNode }) {
  return (
    <span className="h-fill-mark" aria-hidden="true">
      {children}
    </span>
  );
}
