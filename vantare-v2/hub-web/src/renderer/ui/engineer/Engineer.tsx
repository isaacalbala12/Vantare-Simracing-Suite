import { useQuery } from "@tanstack/react-query";
import { useDraft } from "../../app/drafts";
import { coreKey, offline } from "../../app/Host";
import { useRefreshFailed } from "../../app/refresh-failed";
import { SectionChrome, SectionPanel } from "../../app/SectionChrome";
import { useUi } from "../../app/UiState";
import { engineer as text } from "../../i18n/engineer.es";
import { Button } from "../Button";
import { Page } from "../kit/Page";
import { Failure, Loading } from "../kit/State";
import { useEngineer } from "./data";
import { Said } from "./Said";
import { Alone, Voice } from "./Voice";
import { useVoiceTest } from "./voice-test";
import "./engineer.css";

const tabs = [
  { id: "voice", etiqueta: text.voiceTab, visible: true },
  { id: "said", etiqueta: text.saidTab, visible: true },
];

export default function Engineer() {
  const [tab, setTab] = useDraft("engineer.tab", "voice");
  const state = useEngineer();
  const test = useVoiceTest(state);
  const navigate = useUi((ui) => ui.navigate);
  const { data: { access } = offline } = useQuery({
    queryKey: coreKey,
    enabled: false,
    queryFn: async () => offline,
  });
  useRefreshFailed(state.failed && !!state.view);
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
            {!access.engineer ? (
              <Alone
                title={access.verified ? text.noAccess : text.unknownAccess}
              >
                <Button variant="primary" onClick={() => navigate("account")}>
                  {text.account}
                </Button>
              </Alone>
            ) : active === "said" ? (
              <Said voice={() => setTab("voice")} />
            ) : state.view ? (
              <Voice
                state={{ ...state, view: state.view }}
                test={test}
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
