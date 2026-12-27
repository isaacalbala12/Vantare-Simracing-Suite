import type { ReactNode } from "react";
import { Glyph, type GlyphName } from "../../assets/icons/Glyph";
import { Button } from "../Button";
import "./kit.css";

/** Sin nada que enseñar: qué pasa y, si se puede, qué hacer. */
export function Empty({
  icon = "check",
  title,
  detail,
  action,
}: {
  icon?: GlyphName;
  title: string;
  detail?: string;
  action?: ReactNode;
}) {
  return (
    <div className="h-empty">
      <span className="h-row-icon" data-tone="quiet">
        <Glyph name={icon} />
      </span>
      <span className="h-row-text">
        <span className="h-row-title" data-strong="true">
          {title}
        </span>
        {detail && <small>{detail}</small>}
      </span>
      {action && <span className="h-row-action">{action}</span>}
    </div>
  );
}
/** Huecos con la forma de las filas que vienen, sin parpadeo. */
export function Loading({ label, rows = 4 }: { label: string; rows?: number }) {
  return (
    <div className="h-loading" role="status" aria-label={label}>
      {Array.from({ length: rows }, (_, index) => (
        // biome-ignore lint/suspicious/noArrayIndexKey: huecos iguales y sin estado.
        <i key={index} aria-hidden="true" />
      ))}
    </div>
  );
}
/** Algo ha fallado y hay salida. */
export function Failure({
  title,
  detail,
  retry,
  retryLabel,
}: {
  title: string;
  detail?: string;
  retry?: () => void;
  retryLabel?: string;
}) {
  return (
    <div className="h-failure" role="alert">
      <span className="h-row-icon" data-tone="needs">
        <Glyph name="triangle-alert" />
      </span>
      <span className="h-row-text">
        <span className="h-row-title" data-strong="true">
          {title}
        </span>
        {detail && <small>{detail}</small>}
      </span>
      {retry && (
        <Button size="sm" onClick={retry}>
          {retryLabel}
        </Button>
      )}
    </div>
  );
}
