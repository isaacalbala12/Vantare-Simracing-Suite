import { frameText as text } from "../i18n/frame";
import { Button, Page, PageHead } from "../ui/kit";
import type { Closed } from "./navigation";
import { SectionChrome } from "./SectionChrome";
import { useSettings } from "./SettingsState";
import { useUi } from "./UiState";

/** Una sección del menú que aún no se abre: por qué y qué hacer, no un hueco. */
export function ClosedSection({
  section,
  reason,
}: {
  section: "calendar" | "strategy" | "analysis";
  reason: Closed;
}) {
  const settings = useSettings();
  const navigate = useUi((state) => state.navigate);
  const [title, detail] = text.closed[reason][section];
  return (
    <>
      <SectionChrome title={text.sections[section]} rail={false} />
      <Page>
        <PageHead
          title={title}
          detail={detail}
          actions={
            reason === "beta" ? (
              <Button
                variant="strong"
                busy={settings.pending}
                disabled={!settings.view || settings.view.protected}
                onClick={() =>
                  settings.update({ field: "analisisBeta", value: true })
                }
              >
                {text.activate}
              </Button>
            ) : (
              <Button onClick={() => navigate("account")}>
                {text.account}
              </Button>
            )
          }
        />
      </Page>
    </>
  );
}
