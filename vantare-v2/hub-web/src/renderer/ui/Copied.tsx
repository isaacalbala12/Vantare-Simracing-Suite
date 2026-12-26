import { type ReactNode, useEffect, useRef, useState } from "react";
import { Glyph } from "../assets/icons/Glyph";
import { t } from "../i18n/es";

/** Cuánto se queda «Copiado» en el botón. */
export const copiedMs = 3000;

/** `copied` dura unos segundos desde la última llamada a `flash`. */
export function useCopied() {
  const [copied, setCopied] = useState(false);
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined);
  useEffect(() => () => clearTimeout(timer.current), []);
  return {
    copied,
    flash: () => {
      clearTimeout(timer.current);
      setCopied(true);
      timer.current = setTimeout(() => setCopied(false), copiedMs);
    },
  };
}

/**
 * El texto de un botón de copiar: pasa a «✓ Copiado» sin cambiar de ancho. El ✓
 * ocupa el sitio del icono; sin icono, va delante del texto.
 */
export function CopyLabel({
  copied,
  icon,
  children,
}: {
  copied: boolean;
  icon?: ReactNode;
  children: ReactNode;
}) {
  return (
    <span
      className="v-copy"
      data-other={copied ? undefined : t("common.copied")}
    >
      {copied ? (
        <span>
          <Glyph name="check" size={14} />
          {t("common.copied")}
        </span>
      ) : (
        <span>
          {icon}
          {children}
        </span>
      )}
    </span>
  );
}
