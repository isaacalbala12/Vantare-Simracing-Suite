import { Menu } from "@base-ui/react/menu";
import {
  cloneElement,
  type HTMLAttributes,
  type ReactElement,
  useId,
  useMemo,
  useRef,
  useState,
} from "react";
import type { LauncherProfile } from "../../../contract/generated/contract";
import { actionText as text } from "../../i18n/launcher-actions";
import { Button } from "../Button";
import { Callout } from "../Data";
import { WindowDialog as Dialog } from "../WindowDialog";
import "./applications.css";
export type ProfileCardAction = "favorite" | "duplicate" | "remove" | "trigger";
export function ProfileCardActions({
  children,
  profile,
  triggered,
  disabled,
  canDuplicate,
  onAction,
  pressable = false,
}: {
  /** El hijo es un botón: el menú también se abre al pulsarlo. */
  pressable?: boolean;
  children: ReactElement<HTMLAttributes<HTMLElement>>;
  profile: LauncherProfile;
  triggered: boolean;
  disabled: boolean;
  canDuplicate: boolean;
  onAction: (action: ProfileCardAction) => void;
}) {
  const [open, setOpen] = useState(false);
  const [point, setPoint] = useState({ x: 0, y: 0 });
  const origin = useRef<HTMLElement>(null);
  const popup = useRef<HTMLDivElement>(null);
  const keyboard = useRef(false);
  const popupId = useId();
  const anchor = useMemo(
    () => ({
      getBoundingClientRect: () => new DOMRect(point.x, point.y, 0, 0),
    }),
    [point],
  );
  const items: { id: ProfileCardAction; label: string }[] = [
    {
      id: "favorite",
      label: profile.favorite ? text.unfavorite : text.favorite,
    },
    { id: "duplicate", label: text.duplicate },
    { id: "remove", label: text.remove },
    { id: "trigger", label: triggered ? text.triggered : text.trigger },
  ];
  return (
    <Menu.Root
      modal={false}
      open={open}
      onOpenChange={setOpen}
      onOpenChangeComplete={(value) => {
        if (value && keyboard.current)
          popup.current
            ?.querySelector<HTMLElement>(
              '[role="menuitem"]:not([aria-disabled="true"])',
            )
            ?.focus();
      }}
    >
      {cloneElement(children, {
        "aria-controls": open ? popupId : undefined,
        ...(pressable && {
          "aria-haspopup": "menu" as const,
          "aria-expanded": open,
          onClick: (event) => {
            // Pulsado con el teclado, el foco entra en la primera acción.
            keyboard.current = event.detail === 0;
            origin.current = event.currentTarget;
            const rect = event.currentTarget.getBoundingClientRect();
            setPoint({ x: rect.left, y: rect.bottom });
            setOpen(true);
          },
        }),
        onContextMenu: (event) => {
          children.props.onContextMenu?.(event);
          if (event.defaultPrevented) return;
          event.preventDefault();
          event.stopPropagation();
          keyboard.current = false;
          origin.current = event.currentTarget;
          setPoint({ x: event.clientX, y: event.clientY });
          setOpen(true);
        },
        onKeyDown: (event) => {
          if (
            event.key === "ContextMenu" ||
            (event.key === "F10" && event.shiftKey)
          ) {
            event.preventDefault();
            event.stopPropagation();
            keyboard.current = true;
            origin.current = event.currentTarget;
            const rect = event.currentTarget.getBoundingClientRect();
            setPoint({ x: rect.left, y: rect.bottom });
            setOpen(true);
          } else children.props.onKeyDown?.(event);
        },
        onKeyUp: (event) => {
          if (
            event.key === "ContextMenu" ||
            (event.key === "F10" && event.shiftKey)
          ) {
            event.preventDefault();
            event.stopPropagation();
          } else children.props.onKeyUp?.(event);
        },
      })}
      <Menu.Portal>
        <Menu.Positioner className="v-positioner" anchor={anchor} align="start">
          <Menu.Popup
            ref={popup}
            id={popupId}
            className="v-popup"
            finalFocus={() =>
              document.querySelector('[data-window-dialog="screen"]')
                ? false
                : (origin.current ?? false)
            }
            onContextMenu={(event) => {
              event.preventDefault();
              event.stopPropagation();
            }}
            onKeyUp={(event) => {
              if (
                event.key === "ContextMenu" ||
                (event.key === "F10" && event.shiftKey)
              ) {
                event.preventDefault();
                event.stopPropagation();
              }
            }}
          >
            {items.map((item) => (
              <Menu.Item
                key={item.id}
                className="v-option"
                disabled={
                  disabled || (item.id === "duplicate" && !canDuplicate)
                }
                onClick={() => {
                  origin.current?.focus({ preventScroll: true });
                  setOpen(false);
                  onAction(item.id);
                }}
              >
                {item.label}
              </Menu.Item>
            ))}
          </Menu.Popup>
        </Menu.Positioner>
      </Menu.Portal>
    </Menu.Root>
  );
}
export function ProfileActionFeedback({
  conflict,
  canRetry,
  pending,
  onRetry,
  onDiscard,
}: {
  conflict: boolean;
  canRetry: boolean;
  pending: boolean;
  onRetry: () => void;
  onDiscard: () => void;
}) {
  return (
    <Callout
      tone="err"
      title={conflict ? text.conflict : text.failed}
      actions={
        <>
          {canRetry ? (
            <Button disabled={pending} onClick={onRetry}>
              {text.retry}
            </Button>
          ) : (
            <span>{text.reconfirm}</span>
          )}
          <Button disabled={pending} onClick={onDiscard}>
            {text.discard}
          </Button>
        </>
      }
    />
  );
}
