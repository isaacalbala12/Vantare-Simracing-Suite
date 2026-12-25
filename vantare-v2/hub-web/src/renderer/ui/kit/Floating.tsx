import { Popover } from "@base-ui/react/popover";
import type { ReactNode } from "react";
import { Glyph } from "../../assets/icons/Glyph";
import "./kit.css";

/**
 * Panel flotante junto al menú de sección: título, cantidad, botón opcional,
 * filas y pie. Escape y pulsar fuera lo cierran y el foco vuelve a quien lo abrió.
 */
export function FloatingPanel({
  open,
  onClose,
  trigger,
  title,
  count,
  action,
  footer,
  children,
}: {
  open: boolean;
  onClose: () => void;
  /** Identidad del botón que lo abre (`data-flyout-trigger`). */
  trigger: string;
  title: string;
  count: number;
  action?: { label: string; run: () => void };
  footer?: { label: string; run: () => void };
  children: ReactNode;
}) {
  const opener = () =>
    document.querySelector<HTMLElement>(`[data-flyout-trigger="${trigger}"]`);
  return (
    <Popover.Root
      modal={false}
      open={open}
      onOpenChange={(next, details) => {
        // Pulsar otra vez quien lo abre ya lo cierra él; Escape, siempre.
        if (
          !next &&
          details.reason !== "escape-key" &&
          details.event.target instanceof Node &&
          opener()?.contains(details.event.target)
        )
          return;
        if (!next) onClose();
      }}
    >
      <Popover.Portal>
        <Popover.Positioner
          className="v-positioner"
          anchor={() => {
            const menu = document.querySelector<HTMLElement>(".v-menu");
            return menu?.offsetParent
              ? menu
              : document.querySelector(".v-rail");
          }}
          side="right"
          align="start"
          sideOffset={20}
          alignOffset={12}
        >
          <Popover.Popup
            className="h h-popup v-flyout"
            finalFocus={() => opener() ?? true}
          >
            {/* un div: fuera de `main`, un `header` sería otra cabecera de página */}
            <div className="v-flyout-head">
              <Popover.Title className="v-flyout-title">{title}</Popover.Title>
              <span className="v-flyout-count">{count}</span>
              {action && (
                <button
                  type="button"
                  className="v-key v-flyout-action"
                  aria-label={action.label}
                  title={action.label}
                  onClick={action.run}
                >
                  <Glyph name="plus" size={15} />
                </button>
              )}
            </div>
            <div className="v-flyout-rows">{children}</div>
            {footer && (
              <button
                type="button"
                className="v-flyout-all"
                onClick={footer.run}
              >
                {footer.label}
                <Glyph name="arrow-right" size={14} />
              </button>
            )}
          </Popover.Popup>
        </Popover.Positioner>
      </Popover.Portal>
    </Popover.Root>
  );
}
