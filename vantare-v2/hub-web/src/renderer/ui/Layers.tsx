import { Menu as BaseMenu } from "@base-ui/react/menu";
import { Popover as BasePopover } from "@base-ui/react/popover";
import { Toast as BaseToast } from "@base-ui/react/toast";
import { Tooltip as BaseTooltip } from "@base-ui/react/tooltip";
import {
  type HTMLAttributes,
  isValidElement,
  type ReactNode,
  useId,
} from "react";
import { Icon } from "../assets/icons/Icon";
import {
  WindowAlertDialog as BaseAlertDialog,
  WindowDialog as BaseDialog,
} from "./WindowDialog";
import type { UndoHold } from "./undo";
export function Tooltip({
  id,
  label,
  children,
}: {
  id?: string;
  label: string;
  children: ReactNode;
}) {
  const generatedId = useId();
  return (
    <BaseTooltip.Root>
      <BaseTooltip.Trigger render={<span className="v-tooltip-trigger" />}>
        {children}
      </BaseTooltip.Trigger>
      <BaseTooltip.Portal keepMounted={!!id}>
        <BaseTooltip.Positioner className="v-positioner" sideOffset={6}>
          <BaseTooltip.Popup
            id={id ?? generatedId}
            className="v-tooltip"
            role="tooltip"
          >
            {label}
            <BaseTooltip.Arrow />
          </BaseTooltip.Popup>
        </BaseTooltip.Positioner>
      </BaseTooltip.Portal>
    </BaseTooltip.Root>
  );
}
export const TooltipProvider = BaseTooltip.Provider;
export function Dialog({
  title,
  description,
  trigger,
  children,
  closeLabel,
  open,
  onOpenChange,
}: {
  title: string;
  description: string;
  trigger: ReactNode;
  children: ReactNode;
  closeLabel: string;
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
}) {
  return (
    <BaseDialog.Root open={open} onOpenChange={onOpenChange}>
      {trigger !== null && (
        <BaseDialog.Trigger
          className="v-button v-button--neutral"
          render={
            isValidElement<HTMLAttributes<HTMLElement>>(trigger)
              ? trigger
              : undefined
          }
        >
          {isValidElement(trigger) ? undefined : trigger}
        </BaseDialog.Trigger>
      )}
      <BaseDialog.Portal>
        <BaseDialog.Backdrop className="v-backdrop" />
        <BaseDialog.Popup className="v-dialog">
          <BaseDialog.Title>{title}</BaseDialog.Title>
          <BaseDialog.Description className="v-muted">
            {description}
          </BaseDialog.Description>
          {children}
          <BaseDialog.Close className="v-button v-button--ghost">
            {closeLabel}
          </BaseDialog.Close>
        </BaseDialog.Popup>
      </BaseDialog.Portal>
    </BaseDialog.Root>
  );
}
export function AlertDialog({
  title,
  description,
  trigger,
  children,
  closeLabel,
}: {
  title: string;
  description: string;
  trigger: ReactNode;
  children: ReactNode;
  closeLabel: string;
}) {
  return (
    <BaseAlertDialog.Root>
      <BaseAlertDialog.Trigger
        className="v-button"
        render={
          isValidElement<HTMLAttributes<HTMLElement>>(trigger)
            ? trigger
            : undefined
        }
      >
        {isValidElement(trigger) ? undefined : trigger}
      </BaseAlertDialog.Trigger>
      <BaseAlertDialog.Portal>
        <BaseAlertDialog.Backdrop className="v-backdrop" />
        <BaseAlertDialog.Popup className="v-dialog">
          <BaseAlertDialog.Title>{title}</BaseAlertDialog.Title>
          <BaseAlertDialog.Description>
            {description}
          </BaseAlertDialog.Description>
          {children}
          <BaseAlertDialog.Close className="v-button">
            {closeLabel}
          </BaseAlertDialog.Close>
        </BaseAlertDialog.Popup>
      </BaseAlertDialog.Portal>
    </BaseAlertDialog.Root>
  );
}
export function Popover({
  label,
  trigger,
  children,
  open,
  onOpenChange,
}: {
  label: string;
  trigger: ReactNode;
  children: ReactNode;
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
}) {
  return (
    <BasePopover.Root modal={false} open={open} onOpenChange={onOpenChange}>
      <BasePopover.Trigger
        aria-label={label}
        className="v-button v-button--ghost"
      >
        {trigger}
      </BasePopover.Trigger>
      <BasePopover.Portal>
        <BasePopover.Positioner className="v-positioner" sideOffset={6}>
          <BasePopover.Popup className="v-popup" aria-label={label}>
            {children}
          </BasePopover.Popup>
        </BasePopover.Positioner>
      </BasePopover.Portal>
    </BasePopover.Root>
  );
}
export function Menu({
  label,
  items,
}: {
  label: string;
  items: {
    id: string;
    label: string;
    disabled?: boolean;
    onSelect: () => void;
  }[];
}) {
  return (
    <BaseMenu.Root modal={false}>
      <BaseMenu.Trigger className="v-button">{label}</BaseMenu.Trigger>
      <BaseMenu.Portal>
        <BaseMenu.Positioner className="v-positioner" sideOffset={6}>
          <BaseMenu.Popup className="v-popup">
            {items.map((item) => (
              <BaseMenu.Item
                key={item.id}
                className="v-option"
                disabled={item.disabled}
                onClick={item.onSelect}
              >
                {item.label}
              </BaseMenu.Item>
            ))}
          </BaseMenu.Popup>
        </BaseMenu.Positioner>
      </BaseMenu.Portal>
    </BaseMenu.Root>
  );
}
const held = (data: unknown) => data as UndoHold | undefined;
/** El foco de un clic no cuenta: se quedaría puesto al irse el puntero. */
function byKeyboard(element: Element) {
  try {
    return element.matches(":focus-visible");
  } catch {
    return true;
  }
}
export const ToastProvider = BaseToast.Provider;
export const useToastManager = BaseToast.useToastManager;
export function ToastViewport({
  closeLabel,
  inline = false,
}: {
  closeLabel: string;
  inline?: boolean;
}) {
  const { toasts } = BaseToast.useToastManager();
  const viewport = (
    <BaseToast.Viewport className="v-toast-viewport">
      {toasts.map((toast) => (
        <BaseToast.Root
          key={toast.id}
          toast={toast}
          className="v-toast"
          // Lo que tiene plazo («Deshacer») no corre mientras se tiene encima.
          onPointerEnter={() => held(toast.data)?.hold("pointer", true)}
          onPointerLeave={() => held(toast.data)?.hold("pointer", false)}
          onFocus={(event) => {
            if (byKeyboard(event.target))
              held(toast.data)?.hold("focus", true);
          }}
          onBlur={(event) => {
            if (!event.currentTarget.contains(event.relatedTarget))
              held(toast.data)?.hold("focus", false);
          }}
        >
          <BaseToast.Content>
            <BaseToast.Title />
            <BaseToast.Description />
            <BaseToast.Action className="v-button" />
            <BaseToast.Close
              aria-label={closeLabel}
              className="v-button v-button--ghost"
            >
              <Icon name="i-chevron" />
            </BaseToast.Close>
          </BaseToast.Content>
        </BaseToast.Root>
      ))}
    </BaseToast.Viewport>
  );
  return inline ? viewport : <BaseToast.Portal>{viewport}</BaseToast.Portal>;
}
