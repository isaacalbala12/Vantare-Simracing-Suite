// Lo que antes vivía en la columna derecha y no se repite en ningún apartado.
import { useQuery } from "@tanstack/react-query";
import type { ReactNode } from "react";
import { discordSupportUrl } from "../../shared/support";
import { useDiagnostics } from "../app/DiagnosticsState";
import { coreKey, offline } from "../app/Host";
import { lock } from "../app/navigation";
import { useSettings } from "../app/SettingsState";
import { useUi } from "../app/UiState";
import { appearanceText } from "../i18n/appearance.es";
import { diagnosticsText } from "../i18n/diagnostics.es";
import { t } from "../i18n/es";
import { pilotText } from "../i18n/pilot.es";
import { privacyText } from "../i18n/privacy.es";
import { supportText } from "../i18n/support";
import { Button } from "./Button";
import { SettingGroup, SettingRow } from "./Data";
import { Textarea } from "./Forms";
import { PerformanceStatus } from "./PerformanceLevels";

function Support() {
  return (
    <SettingGroup title={supportText.title}>
      <SettingRow label={supportText.title} description={supportText.help}>
        <a
          className="v-button v-button--neutral v-button--sm"
          href={discordSupportUrl}
          target="_blank"
          rel="noopener noreferrer"
        >
          {supportText.discord}
        </a>
      </SettingRow>
    </SettingGroup>
  );
}

function Overlays() {
  const navigate = useUi((value) => value.navigate);
  const core =
    useQuery({
      queryKey: coreKey,
      queryFn: async () => offline,
      enabled: false,
    }).data ?? offline;
  const studioLock = lock("studio", core.access);
  return (
    <SettingGroup title={appearanceText.overlays}>
      <SettingRow
        label={appearanceText.overlays}
        description={appearanceText.overlaysHelp}
      >
        <Button
          size="sm"
          disabled={Boolean(studioLock)}
          aria-description={studioLock}
          onClick={() => navigate("studio")}
        >
          {appearanceText.openStudio}
        </Button>
      </SettingRow>
    </SettingGroup>
  );
}

/** Qué sale del equipo y qué no: son avisos de privacidad y se quedan. */
function Privacy() {
  return (
    <>
      <SettingGroup title={privacyText.what}>
        <p>{privacyText.whatHelp}</p>
      </SettingGroup>
      <SettingGroup title={privacyText.never}>
        <p>{privacyText.neverHelp}</p>
      </SettingGroup>
    </>
  );
}

function Report() {
  const { query } = useDiagnostics({
    notifyCopied: false,
    notifyErrors: false,
  });
  if (!query.data?.report) return null;
  return (
    <SettingGroup title={diagnosticsText.content} surface={false}>
      <p className="h-note">{diagnosticsText.teamHelp}</p>
      <Textarea
        label={t("diagnostics.preview")}
        readOnly
        value={query.data.report}
      />
    </SettingGroup>
  );
}

export function SettingsExtras({ tab }: { tab: string }) {
  const { view } = useSettings();
  switch (tab) {
    case "account":
      return <p className="h-note">{pilotText.privateHelp}</p>;
    case "general":
      return <Support />;
    case "appearance":
      return <Overlays />;
    case "performance":
      return view ? <PerformanceStatus track={view.track} /> : null;
    case "privacy":
      return <Privacy />;
    case "diagnostics":
      return <Report />;
    default:
      return null;
  }
}

/** La columna de Ajustes. */
export function SettingsColumn({ children }: { children: ReactNode }) {
  return <div className="h-ajustes">{children}</div>;
}

/** El buscador de la cabecera: ancho fijo y la etiqueta solo leída. */
export function SettingsSearchBox({ children }: { children: ReactNode }) {
  return <div className="v-settings-search">{children}</div>;
}
