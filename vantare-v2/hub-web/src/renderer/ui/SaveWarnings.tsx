import { usePilot } from "../app/PilotState";
import { useSettings } from "../app/SettingsState";
import { t } from "../i18n/es";
import { Button } from "./Button";
import { Callout } from "./Data";
import { ActionGroup } from "./ShellLayout";
/** Lo que no se guardó, en una línea; la explicación sale al pasar por encima. */
export function SaveWarnings({ onSettings }: { onSettings: () => void }) {
  const settings = useSettings();
  const pilot = usePilot();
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
              <Button busy={settings.pending} onClick={settings.retry}>
                {t("settings.retry")}
              </Button>
              <Button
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
              <Button onClick={onSettings}>{t("settings.account")}</Button>
              <Button disabled={pilot.busy} onClick={pilot.discard}>
                {t("pilot.discard")}
              </Button>
            </ActionGroup>
          }
        />
      )}
    </>
  );
}
