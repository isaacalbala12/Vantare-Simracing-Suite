import { useEffect, useRef, useState } from "react";
import { discordSupportUrl } from "../../../shared/support";
import { SectionChrome } from "../../app/SectionChrome";
import { useUi } from "../../app/UiState";
import { testingText } from "../../screens/testing/es";
import { pruebasText as text } from "../../screens/testing/pruebas.es";
import { useReports } from "../../screens/testing/ReportsState";
import { Callout } from "../Data";
import { Page, Row, Section } from "../kit";
import { Detail, Mine, useMine } from "./Mine";
import { Write } from "./Write";
import "./pruebas.css";

/** Una sola pantalla: a la izquierda se cuenta, a la derecha en qué quedó. */
export default function Pruebas() {
  const state = useReports();
  const reports = useMine();
  const [open, setOpen] = useState<string>();
  const {
    access,
    available,
    loaded,
    load,
    refresh,
    sessionGeneration,
    sessionDiscarded,
    dismissSessionDiscarded,
  } = state;
  const tester = access.verified && !access.blocked && access.tester;
  useEffect(() => () => dismissSessionDiscarded(), [dismissSessionDiscarded]);

  const current = useRef({ load, refresh, generation: sessionGeneration });
  current.current = { load, refresh, generation: sessionGeneration };
  useEffect(() => {
    let active = true;
    if (available && !loaded)
      queueMicrotask(() => {
        if (active && current.current.generation === sessionGeneration)
          void current.current.load().catch(() => {});
      });
    return () => {
      active = false;
    };
  }, [available, loaded, sessionGeneration]);
  // Lo enviado y su estado se piden al entrar; solo el servidor lo sabe.
  const asked = useRef<number>(undefined);
  useEffect(() => {
    // Después del borrador: pedirlo antes borraría de la pantalla un fallo al cargarlo.
    if (!tester || !available || !loaded) return;
    if (asked.current === sessionGeneration) return;
    asked.current = sessionGeneration;
    queueMicrotask(() => void current.current.refresh().catch(() => {}));
  }, [tester, available, loaded, sessionGeneration]);
  // Desde un aviso se llega a la lista, con lo último del servidor.
  const requested = useUi((ui) => ui.testingReportsRequested);
  const consume = useUi((ui) => ui.consumeTestingReports);
  useEffect(() => {
    if (!requested) return;
    setOpen(undefined);
    consume();
    if (tester && available && !state.busy)
      void current.current.refresh().catch(() => {});
  }, [requested, consume, tester, available, state.busy]);

  // Quien ya no es tester conserva a la vista lo que dejó escrito.
  const written =
    state.draftExists ||
    state.screenshots.length > 0 ||
    Object.entries(state.fields).some(([key, v]) => key !== "module" && v) ||
    !!(state.localNotes.title || state.localNotes.body);
  const detail = reports.find((report) => report.id === open);
  return (
    <>
      <SectionChrome title={text.title} rail={false} />
      <Page>
        <div className="h-pruebas" data-one={!tester || undefined}>
          {sessionDiscarded && (
            <div className="h-pruebas-all" role="status">
              <Callout tone="warn" title={testingText.sessionDiscarded} />
            </div>
          )}
          {tester ? (
            <>
              <section className="h-pruebas-card" aria-label={text.title}>
                {detail ? (
                  <Detail report={detail} onBack={() => setOpen(undefined)} />
                ) : (
                  <Write key={sessionGeneration} />
                )}
              </section>
              <Mine open={detail?.id} onOpen={setOpen} />
            </>
          ) : (
            <>
              <section className="h-pruebas-card h-pruebas-closed">
                <div>
                  <h1 tabIndex={-1}>{text.onlyTesters}</h1>
                  <p>{text.onlyTestersHelp}</p>
                  <a
                    className="v-button v-button--primary v-button--lg"
                    href={discordSupportUrl}
                    target="_blank"
                    rel="noreferrer"
                  >
                    {text.onlyTestersAction}
                  </a>
                </div>
                <Section title={text.tester}>
                  <Row
                    icon="clipboard-check"
                    title={text.testerFirst}
                    detail={text.testerFirstHelp}
                  />
                  <Row
                    icon="check"
                    title={text.testerFree}
                    detail={text.testerFreeHelp}
                  />
                </Section>
              </section>
              {written && (
                <section className="h-pruebas-card" aria-label={text.title}>
                  <Write key={sessionGeneration} />
                </section>
              )}
            </>
          )}
        </div>
      </Page>
    </>
  );
}
