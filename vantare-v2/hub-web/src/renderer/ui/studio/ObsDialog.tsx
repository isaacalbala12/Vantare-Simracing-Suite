import { useEffect, useState } from "react";
import type { ObsStatus } from "../../../contract/obs-bridge";
import { useSettings } from "../../app/SettingsState";
import { obsText as t } from "../../i18n/studio-obs";
import { Button } from "../Button";
import { Badge, Callout } from "../Data";
import { Switch } from "../Forms";
import { WindowDialog as Dialog } from "../WindowDialog";
import "./studio-obs.css";

const POLL_MS = 1000;
/** Lo que se le da a la ventana para aparecer antes de decir que no arranca. */
export const OBS_START_MS = 6000;

/** Lo que dice el proceso principal mientras el diálogo está abierto. */
function useObsStatus(open: boolean, on: boolean) {
  const [status, setStatus] = useState<ObsStatus | null>(null);
  const [late, setLate] = useState(false);
  useEffect(() => {
    if (!open) return;
    let alive = true;
    const ask = async () => {
      const answer = await window.vantare?.obs?.().catch(() => null);
      if (alive) setStatus(answer ?? null);
    };
    void ask();
    const timer = setInterval(ask, POLL_MS);
    return () => {
      alive = false;
      clearInterval(timer);
    };
  }, [open]);
  useEffect(() => {
    setLate(false);
    if (!open || !on) return;
    const timer = setTimeout(() => setLate(true), OBS_START_MS);
    return () => clearTimeout(timer);
  }, [open, on]);
  return { status, late };
}

export function ObsDialog({
  open,
  onClose,
}: {
  open: boolean;
  onClose: () => void;
}) {
  const settings = useSettings();
  const on = settings.view?.general.obs ?? false;
  const { status, late } = useObsStatus(open, on);
  // Sin la aplicación no hay quien lo diga: solo se sabe si está apagado.
  const state = !on
    ? { text: t.off, tone: "count" as const }
    : !status?.engine
      ? undefined
      : status.running
        ? { text: t.on, tone: "ok" as const }
        : late
          ? { text: t.failed, tone: "warn" as const }
          : { text: t.starting, tone: "count" as const };
  return (
    <Dialog.Root
      open={open}
      onOpenChange={(next) => {
        if (!next) onClose();
      }}
    >
      <Dialog.Portal>
        <Dialog.Backdrop className="v-backdrop" />
        <Dialog.Popup className="v-dialog v-studio-obs">
          <Dialog.Title>{t.title}</Dialog.Title>
          <Switch
            label={t.publish}
            checked={on}
            disabled={
              !settings.view || settings.view.protected || !!settings.error
            }
            pending={settings.pending}
            onCheckedChange={(value) =>
              settings.update({ field: "obs", value })
            }
          />
          {status && !status.engine ? (
            <Callout tone="warn" title={t.noEngine} />
          ) : (
            state && (
              <p className="v-studio-obs-state" role="status">
                {t.state}
                <Badge tone={state.tone} dot>
                  {state.text}
                </Badge>
              </p>
            )
          )}
          <ol>
            <li>{t.stepAdd}</li>
            <li>{t.stepChoose}</li>
          </ol>
          <p className="v-studio-obs-note">{t.black}</p>
          <div className="v-studio-obs-actions">
            <Button onClick={onClose}>{t.close}</Button>
          </div>
        </Dialog.Popup>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
