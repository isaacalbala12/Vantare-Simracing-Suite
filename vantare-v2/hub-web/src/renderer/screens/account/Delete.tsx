import { useState } from "react";
import type {
  AccountRequest,
  AccountView,
} from "../../../contract/generated/account";
import { accountLimits } from "../../../contract/generated/account";
import { cuentaText as text } from "../../i18n/account.es";
import { Button } from "../../ui/Button";
import { HoldButton } from "../../ui/HoldButton";
import { Apartado, Fila } from "../../ui/kit/Apartado";
import { WindowAlertDialog as Dialog } from "../../ui/WindowDialog";
import { planKind } from "./Plan";

/**
 * Eliminar la cuenta. La pantalla no da nada por borrado: enseña lo que el host
 * confirma y, si no confirma, deja volver a intentarlo.
 */
export function Delete({
  value,
  disabled,
  run,
}: {
  value: AccountView;
  disabled: boolean;
  run: (request: AccountRequest) => void;
}) {
  const [open, setOpen] = useState(false);
  const [typed, setTyped] = useState("");
  const { status, account, deletion } = value.cloud;
  const half = status === "incomplete";
  // Solo si el servidor lo ofrece.
  if (status !== "ready" && !half) return null;
  const kind = planKind(value);
  const paid = kind === "pro" || kind === "proPlus";
  const confirm = typed.trim();
  const matches = half
    ? confirm.length > 0
    : confirm.toLowerCase() === account?.email.toLowerCase();
  const working = deletion === "working";
  const message =
    deletion === "idle" || deletion === "deleted"
      ? undefined
      : text.deletion[deletion];
  const show = () => {
    setTyped("");
    setOpen(true);
  };
  const items: [string, string][] = [
    ...(paid
      ? [
          [
            text.deleteBillingTitle(text.planNames[kind]),
            text.deleteBilling,
          ] as [string, string],
        ]
      : []),
    [text.deleteErasedTitle, text.deleteErased],
    [
      text.deleteLostTitle,
      kind === "founders"
        ? text.deleteLostFounders
        : paid
          ? text.deleteLostPro
          : text.deleteLost,
    ],
    [text.deleteKeptTitle, text.deleteKept],
  ];
  return (
    <Apartado>
      {half ? (
        <Fila bad title={text.halfDeleted} detail={text.halfDeletedHelp}>
          <Button variant="primary" disabled={disabled} onClick={show}>
            {text.finishDelete}
          </Button>
        </Fila>
      ) : (
        <Fila title={text.deleteRow} detail={text.deleteRowHelp}>
          <Button disabled={disabled} onClick={show}>
            {text.deleteAction}
          </Button>
        </Fila>
      )}
      <Dialog.Root open={open} onOpenChange={setOpen}>
        <Dialog.Portal>
          <Dialog.Backdrop className="v-backdrop" />
          <Dialog.Popup className="h v-dialog v-cuenta-delete">
            <Dialog.Title>{text.deleteTitle}</Dialog.Title>
            <Dialog.Description render={<div />}>
              <ul>
                {items.map(([title, detail]) => (
                  <li key={title}>
                    <b>{title}</b>
                    {detail}
                  </li>
                ))}
              </ul>
            </Dialog.Description>
            <label>
              <span>{text.deleteType}</span>
              <input
                className="v-input"
                type="email"
                autoComplete="off"
                spellCheck={false}
                maxLength={accountLimits.email}
                value={typed}
                readOnly={working}
                onChange={(event) => setTyped(event.currentTarget.value)}
              />
            </label>
            <p
              className={working ? undefined : "v-cuenta-error"}
              role="status"
            >
              {message}
            </p>
            <div className="v-cuenta-actions">
              <Button onClick={() => setOpen(false)}>{text.cancel}</Button>
              <HoldButton
                variant="primary"
                disabled={disabled || working || !matches}
                onConfirm={() =>
                  run({ method: "account.delete", confirmEmail: confirm })
                }
              >
                {text.deleteHold}
              </HoldButton>
            </div>
          </Dialog.Popup>
        </Dialog.Portal>
      </Dialog.Root>
    </Apartado>
  );
}
