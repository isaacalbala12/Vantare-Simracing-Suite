import { useId } from "react";
import { usePilot } from "../app/PilotState";
import { useSettings } from "../app/SettingsState";
import { t } from "../i18n/es";
import { Button } from "./Button";
import { Callout } from "./Data";
import { Tooltip } from "./Layers";
import { ActionGroup } from "./ShellLayout";
/**
 * Lo que no se guardó, en una línea; la explicación sale al pasar por encima o
 * al llegar con el teclado a sus botones, y la lee un lector de pantalla.
 */
export function SaveWarnings({ onSettings }: { onSettings: () => void }) {
  const settings = useSettings();
  const pilot = usePilot();
  const settingsHelp = useId();
  const pilotHelp = useId();
  const kind = settings.error?.detail.kind;
  const failure =
    kind === "conflict" || kind === "protected"
      ? (`settings.${kind}` as const)
      : "settings.failed";
  return (
    <>
      {settings.error && (
        <Callout
          tone="err"
          title={t(failure)}
          full={`${t(failure)}. ${t(`${failure}Help`)}`}
          actions={
            <ActionGroup>
              <Tooltip id={settingsHelp} label={t(`${failure}Help`)}>
                <Button
                  aria-describedby={settingsHelp}
                  busy={settings.pending}
                  onClick={settings.retry}
                >
                  {t("settings.retry")}
                </Button>
              </Tooltip>
              <Button
                aria-describedby={settingsHelp}
                disabled={settings.pending}
                variant="ghost"
                onClick={settings.discard}
              >
                {t("settings.discard")}
              </Button>
            </ActionGroup>
          }
        />
      )}
      {(pilot.error || pilot.closeVeto) && (
        <Callout
          tone={pilot.error ? "err" : "warn"}
          title={t(pilot.error ? "pilot.failed" : "pilot.unsaved")}
          full={
            pilot.error
              ? `${t("pilot.failed")}. ${t("pilot.failedHelp")}`
              : t("pilot.unsaved")
          }
          actions={
            <ActionGroup>
              <Tooltip
                id={pilotHelp}
                label={t(pilot.error ? "pilot.failedHelp" : "pilot.unsaved")}
              >
                <Button aria-describedby={pilotHelp} onClick={onSettings}>
                  {t("settings.account")}
                </Button>
              </Tooltip>
              <Button
                aria-describedby={pilotHelp}
                disabled={pilot.busy}
                onClick={pilot.discard}
              >
                {t("pilot.discard")}
              </Button>
            </ActionGroup>
          }
        />
      )}
    </>
  );
}
