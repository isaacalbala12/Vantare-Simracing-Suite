import { useEffect, useState } from "react";
import { Loaded, Loader } from "../../app/Loaded";
import { usePilot } from "../../app/PilotState";
import { SectionChrome, SectionPanel } from "../../app/SectionChrome";
import { useSettings } from "../../app/SettingsState";
import { useUi } from "../../app/UiState";
import { ajustes, comun } from "../../i18n/ajustes.es";
import { t } from "../../i18n/es";
import { EstadoAjustes, Hoja } from "../../ui/ajustes/Hoja";
import { Button } from "../../ui/Button";
import { Callout, Skeleton } from "../../ui/Data";
import { Page, PageHead } from "../../ui/kit";

const pages = {
  general: new Loader(async () => (await import("./General")).General),
  appearance: new Loader(async () => (await import("./Appearance")).Appearance),
  performance: new Loader(
    async () => (await import("./Performance")).Performance,
  ),
  shortcuts: new Loader(async () => (await import("./Shortcuts")).Shortcuts),
  privacy: new Loader(async () => (await import("./Privacy")).Privacy),
  help: new Loader(async () => (await import("./Help")).Help),
};
type PageId = keyof typeof pages;
/**
 * Las páginas con interruptores pintan el estado ellas mismas: saben qué fallo
 * es de una de sus filas. Las demás lo reciben de aquí.
 */
const ownState: PageId[] = ["general", "appearance", "performance"];
const isPage = (value: string | undefined): value is PageId =>
  !!value && Object.hasOwn(pages, value);

/** Lleva hasta la fila pedida en cuanto la página la pinta. */
function useRow(row: string | undefined, done: () => void) {
  useEffect(() => {
    if (!row) return;
    let tries = 0;
    let frame = 0;
    function find() {
      const found = document.querySelector<HTMLElement>(
        `.v-ajustes [data-fila="${row}"]`,
      );
      // Las páginas llegan con sus datos; se espera como mucho dos segundos.
      if (!found && ++tries < 120) {
        frame = requestAnimationFrame(find);
        return;
      }
      found?.scrollIntoView({ block: "center" });
      found
        ?.querySelector<HTMLElement>(
          "button:not(:disabled),input:not(:disabled),a,[tabindex='0']",
        )
        ?.focus({ preventScroll: true });
      done();
    }
    frame = requestAnimationFrame(find);
    return () => cancelAnimationFrame(frame);
  }, [row, done]);
}

export function Settings() {
  const state = useSettings();
  const pilot = usePilot();
  const navigate = useUi((ui) => ui.navigate);
  const requested = useUi((ui) => ui.settingsRequested);
  const consume = useUi((ui) => ui.consumeSettings);
  const row = useUi((ui) => ui.settingsRow);
  const consumeRow = useUi((ui) => ui.consumeRow);
  const [tab, setTab] = useState<PageId>(
    isPage(requested) ? requested : "general",
  );
  useEffect(() => {
    if (!requested) return;
    if (isPage(requested)) setTab(requested);
    consume();
  }, [requested, consume]);
  useRow(row, consumeRow);

  // Cuenta es otra pantalla con su propio menú: el foco no se pierde al llegar
  // desde una pestaña con el teclado.
  function openAccount() {
    navigate("account");
    requestAnimationFrame(() =>
      document
        .querySelector<HTMLElement>(".v-menu [aria-current=page]")
        ?.focus(),
    );
  }
  const loading = <Skeleton label={t("settings.loading")} />;
  return (
    <Page scroll>
      <SectionChrome
        title={t("settings.title")}
        tabs={[
          { id: "account", etiqueta: t("settings.account"), visible: true },
          ...Object.keys(pages).map((id) => ({
            id,
            etiqueta: ajustes[id as PageId],
            visible: true,
          })),
        ]}
        activeTab={tab}
        onTabChange={(value) => {
          if (value === "account") openAccount();
          else if (isPage(value)) setTab(value);
        }}
        rail={false}
      />
      <PageHead title={ajustes[tab]} />
      {(pilot.dirty || pilot.error || pilot.closeVeto) && (
        <Callout
          tone={pilot.error ? "err" : "warn"}
          title={t(pilot.error ? "pilot.failed" : "pilot.unsaved")}
          actions={
            <Button onClick={() => navigate("account")}>
              {t("settings.account")}
            </Button>
          }
        />
      )}
      {state.loading ? (
        loading
      ) : !state.view ? (
        <Callout
          tone="err"
          title={comun.unavailable}
          actions={<Button onClick={state.reload}>{comun.reload}</Button>}
        />
      ) : (
        <SectionPanel activeTab={tab}>
          {!ownState.includes(tab) &&
            (state.view?.protected || state.error) && (
              <Hoja>
                <EstadoAjustes state={state} />
              </Hoja>
            )}
          <Loaded key={tab} loader={pages[tab]} props={{}} fallback={loading} />
        </SectionPanel>
      )}
    </Page>
  );
}
