import type { ReactNode } from "react";
import { Glyph, type GlyphName } from "../../assets/icons/Glyph";
import "./kit.css";

/** `needs` es el único rojo: solo para lo que necesita a la persona. */
export type RowTone = "quiet" | "ok" | "warn" | "needs";
export function Row({
  icon,
  tone = "quiet",
  spin = false,
  lead,
  title,
  detail,
  trailing,
  action,
  onOpen,
  strong = true,
}: {
  icon?: GlyphName;
  tone?: RowTone;
  spin?: boolean;
  /** Hora o fecha, en columna. */
  lead?: string;
  title: string;
  detail?: string;
  trailing?: ReactNode;
  action?: ReactNode;
  /** La fila entera se pulsa; entonces no lleva botones dentro. */
  onOpen?: () => void;
  strong?: boolean;
}) {
  const content = (
    <>
      {icon && (
        <span className="h-row-icon" data-tone={tone} data-spin={spin}>
          <Glyph name={icon} />
        </span>
      )}
      {lead && (
        <span className="h-row-lead" data-strong={strong}>
          {lead}
        </span>
      )}{" "}
      <span className="h-row-text">
        <span className="h-row-title" data-strong={strong}>
          {title}
        </span>{" "}
        {detail && <small>{detail}</small>}
      </span>
      {trailing && <span className="h-row-trailing">{trailing}</span>}
      {action && <span className="h-row-action">{action}</span>}
      {onOpen && <Glyph name="chevron-right" size={15} />}
    </>
  );
  return onOpen ? (
    <button type="button" className="h-row h-row--open" onClick={onOpen}>
      {content}
    </button>
  ) : (
    <div className="h-row">{content}</div>
  );
}
