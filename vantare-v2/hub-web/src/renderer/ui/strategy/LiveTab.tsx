import { SectionPanel } from "../../app/SectionChrome";
import { strategy as t } from "../../i18n/strategy";
import { Page, PageHead, Panel, Row, Split } from "../kit";

// Lo que viene: se cuenta, sin controles que todavía no hacen nada.
export function LiveTab() {
  const l = t.upcomingLive;
  return (
    <>
      <PageHead title={l.title} detail={l.detail} />
      <Split>
        <Panel title={l.live}>
          {l.lives.map(([title, detail]) => (
            <Row key={title} icon="route" title={title} detail={detail} />
          ))}
        </Panel>
        <Panel title={l.engineer}>
          {l.engineers.map(([title, detail]) => (
            <Row key={title} icon="headphones" title={title} detail={detail} />
          ))}
        </Panel>
      </Split>
    </>
  );
}

// La misma pestaña, cuando se llega a ella como «Ingeniero».
export function EngineerPanel() {
  return (
    <Page>
      <div className="strategy-screen">
        <SectionPanel activeTab="live">
          <LiveTab />
        </SectionPanel>
      </div>
    </Page>
  );
}
