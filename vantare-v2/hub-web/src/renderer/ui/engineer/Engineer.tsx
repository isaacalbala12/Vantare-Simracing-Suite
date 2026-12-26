import { useDraft } from "../../app/drafts";
import { SectionChrome, SectionPanel } from "../../app/SectionChrome";
import { engineer as text } from "../../i18n/engineer.es";
import { Page } from "../kit/Page";
import { Failure, Loading } from "../kit/State";
import { useEngineer } from "./data";
import { Said } from "./Said";
import { Voice } from "./Voice";
import "./engineer.css";

const tabs = [
  { id: "voice", etiqueta: text.voiceTab, visible: true },
  { id: "said", etiqueta: text.saidTab, visible: true },
];

export default function Engineer() {
  const [tab, setTab] = useDraft("engineer.tab", "voice");
  const state = useEngineer();
  const active = tab === "said" ? "said" : "voice";
  return (
    <>
      <SectionChrome
        title={text.title}
        tabs={tabs}
        activeTab={active}
        onTabChange={setTab}
        rail={false}
      />
      <Page scroll>
        <h1 className="v-sr-only" tabIndex={-1}>
          {text.title}
        </h1>
        <SectionPanel activeTab={active}>
          <div className="h-eng">
            {active === "said" ? (
              <Said voice={() => setTab("voice")} />
            ) : state.view ? (
              <Voice
                state={{ ...state, view: state.view }}
                said={() => setTab("said")}
              />
            ) : state.failed ? (
              <Failure
                title={text.failed}
                retry={state.reload}
                retryLabel={text.retry}
              />
            ) : (
              <Loading label={text.loading} />
            )}
          </div>
        </SectionPanel>
      </Page>
    </>
  );
}
