// El Ingeniero vive en Estrategia: lo que llevaba a él (menú, Ctrl K, enlaces)
// abre la pestaña «En directo e Ingeniero», haya o no beta de Estrategia.
import { useQuery } from "@tanstack/react-query";
import { useDraft } from "../../app/drafts";
import { coreKey, offline } from "../../app/Host";
import { strategyOpen } from "../../app/navigation";
import { SectionChrome, SectionPanel } from "../../app/SectionChrome";
import { useSettings } from "../../app/SettingsState";
import { useUi } from "../../app/UiState";
import { strategy as t } from "../../i18n/strategy";
import { Page } from "../../ui/kit";
import { LiveTab } from "../../ui/strategy/LiveTab";
import "../strategy/strategy.css";

export default function Screen() {
  const navigate = useUi((state) => state.navigate);
  const [, setTab] = useDraft("strategy.tab", "plan");
  const settings = useSettings();
  const { data: core = offline } = useQuery({
    queryKey: coreKey,
    queryFn: async () => offline,
    enabled: false,
  });
  const open = strategyOpen(core.access, settings.view?.general.analisisBeta);
  const tabs = [
    { id: "plan", etiqueta: t.plan, visible: open },
    { id: "data", etiqueta: t.data, visible: open },
    { id: "live", etiqueta: t.live, visible: true },
  ];
  return (
    <>
      <SectionChrome
        title={t.title}
        rail={false}
        tabs={tabs}
        activeTab="live"
        onTabChange={(id) => {
          setTab(id);
          navigate("strategy");
        }}
      />
      <Page>
        <div className="strategy-screen">
          <SectionPanel activeTab="live">
            <LiveTab />
          </SectionPanel>
        </div>
      </Page>
    </>
  );
}
