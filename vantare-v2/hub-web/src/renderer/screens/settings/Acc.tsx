import { useState } from "react";
import { useAcc } from "../../app/AccState";
import { acc as text } from "../../i18n/acc.es";
import { Ajuste } from "../../ui/ajustes/Ajuste";
import { Button } from "../../ui/Button";
import { Apartado } from "../../ui/kit/Apartado";
import { ActionGroup } from "../../ui/ShellLayout";
import { WindowAlertDialog as Dialog } from "../../ui/WindowDialog";

/** El único ajuste del juego que Vantare escribe, y solo tras confirmarlo. */
export function Acc() {
  const { view, change } = useAcc();
  const [asking, setAsking] = useState(false);
  if (!view) return null;
  const on = view.state === "byVantare";
  const detail = change.isError
    ? text.failed
    : view.state === "blocked"
      ? text.blocked[view.reason ?? "unreadable"]
      : view.state === "off"
        ? view.gameOpen
          ? text.offOpen
          : text.off
        : on
          ? view.gameOpen
            ? text.byVantareOpen
            : text.byVantare
          : text.already;
  return (
    <Apartado title={text.group}>
      <Ajuste
        id="acc"
        title={text.row}
        bad={change.isError || view.state === "blocked"}
        detail={<span role="status">{detail}</span>}
      >
        {(on || view.state === "off") && (
          <Button
            disabled={view.gameOpen}
            busy={change.isPending}
            onClick={() => setAsking(true)}
          >
            {on ? text.disable : text.enable}
          </Button>
        )}
      </Ajuste>
      <Dialog.Root open={asking} onOpenChange={setAsking}>
        <Dialog.Portal>
          <Dialog.Backdrop className="v-backdrop" />
          <Dialog.Popup className="v-dialog">
            <Dialog.Title>{on ? text.askDisable : text.askEnable}</Dialog.Title>
            <Dialog.Description>
              {on
                ? text.disableText
                : text.enableText(view.port, view.password)}
            </Dialog.Description>
            <ActionGroup>
              <Button onClick={() => setAsking(false)}>{text.cancel}</Button>
              <Button
                variant="primary"
                onClick={() => {
                  setAsking(false);
                  change.mutate(on ? "acc.disable" : "acc.enable");
                }}
              >
                {on ? text.confirmDisable : text.confirmEnable}
              </Button>
            </ActionGroup>
          </Dialog.Popup>
        </Dialog.Portal>
      </Dialog.Root>
    </Apartado>
  );
}
