import { Menu } from "@base-ui/react/menu";
import type { ReactNode } from "react";
import { Glyph, type GlyphName } from "../../assets/icons/Glyph";
import "./kit.css";

export type MenuEntry =
  | {
      id: string;
      label: string;
      detail?: string;
      icon?: GlyphName;
      trailing?: string;
      checked?: boolean;
      danger?: boolean;
      disabled?: boolean;
      onSelect: () => void;
    }
  | { id: string; separator: true }
  /** Varias acciones con su título. */
  | { id: string; heading: string; items: MenuEntry[] };
function entry(item: MenuEntry): ReactNode {
  if ("separator" in item)
    return <Menu.Separator key={item.id} className="h-menu-line" />;
  if ("heading" in item)
    return (
      <Menu.Group key={item.id}>
        <Menu.GroupLabel className="h-menu-head">
          {item.heading}
        </Menu.GroupLabel>
        {item.items.map(entry)}
      </Menu.Group>
    );
  return (
    <Menu.Item
      key={item.id}
      className="h-menu-item"
      data-danger={item.danger || undefined}
      disabled={item.disabled}
      onClick={item.onSelect}
    >
      {item.icon && <Glyph name={item.icon} size={16} />}
      <span className="h-menu-text">
        <span>{item.label}</span> {item.detail && <small>{item.detail}</small>}
      </span>
      {item.checked ? (
        <Glyph name="check" size={15} />
      ) : item.trailing ? (
        <span className="h-menu-trailing">{item.trailing}</span>
      ) : null}
    </Menu.Item>
  );
}
/** Menú que se abre desde su propio botón. El único menú del Hub nuevo. */
export function MenuButton({
  label,
  items,
  children,
  variant = "neutral",
  size = "md",
  align = "start",
  chevron = true,
  mark,
  disabled = false,
}: {
  /** Nombre del botón y del menú. */
  label: string;
  items: MenuEntry[];
  children?: ReactNode;
  variant?: "primary" | "neutral" | "ghost";
  size?: "sm" | "md" | "lg";
  align?: "start" | "end";
  chevron?: boolean;
  /** Un signo en lugar de texto («…»); el nombre del botón sigue siendo `label`. */
  mark?: string;
  disabled?: boolean;
}) {
  return (
    <Menu.Root modal={false}>
      <Menu.Trigger
        className={`v-button v-button--${variant} v-button--${size}${children ? "" : " h-menu-only"}`}
        aria-label={children ? undefined : label}
        title={children ? undefined : label}
        disabled={disabled}
      >
        <span className="v-button-label">
          {mark ? <span aria-hidden="true">{mark}</span> : children}
          {chevron && (
            <Glyph name="chevron-down" size={size === "lg" ? 16 : 13} />
          )}
        </span>
      </Menu.Trigger>
      <Menu.Portal>
        <Menu.Positioner className="v-positioner" align={align} sideOffset={6}>
          <Menu.Popup className="h h-popup h-menu" aria-label={label}>
            {items.map(entry)}
          </Menu.Popup>
        </Menu.Positioner>
      </Menu.Portal>
    </Menu.Root>
  );
}
