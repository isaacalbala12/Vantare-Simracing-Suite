import { useQueryClient } from "@tanstack/react-query";
import type { CatalogView } from "../../../contract/generated/contract";
import { useKept } from "../../app/kept";
import { SectionChrome, SectionPanel } from "../../app/SectionChrome";
import { launcherText as text } from "../../i18n/launcher";
import { ResidentControlNotice } from "../../ui/launcher/ResidentControlNotice";
import { ResidentInbox } from "../../ui/launcher/ResidentInbox";
import { Applications } from "./Applications";
import {
  type LauncherTab,
  ProfileEditorProvider,
  useProfileEditorState,
} from "./editor-state";
import { Launcher } from "./Launcher";
import { Recent, ResumenRecent } from "./Recent";
import { useResident } from "./resident";
import { useResidentAnswer } from "./resident-answer";
import { useResidentControl } from "./resident-control";
import { useResidentRemoval } from "./resident-removal";
import { useResidentReview } from "./resident-review";
import { runningRun } from "./running";
import { launcherSelectionKey, useLauncherSnapshot } from "./state";
export default function LauncherEntry() {
  return (
    <ProfileEditorProvider>
      <LauncherContent />
    </ProfileEditorProvider>
  );
}
function LauncherContent() {
  const editor = useProfileEditorState();
  const query = useQueryClient();
  const [catalog, setCatalog] = useKept<CatalogView | undefined>(
    "launcher.catalog",
    undefined,
  );
  const resident = useResident();
  const removal = useResidentRemoval(resident);
  const answer = useResidentAnswer(resident);
  const review = useResidentReview(resident, answer);
  const control = useResidentControl(resident);
  const full = !!editor.value && !editor.value.inline;
  const { view } = useLauncherSnapshot();
  const activeTab = full ? "profiles" : editor.tab;
  const openProfile = (id: string) => {
    query.setQueryData(launcherSelectionKey, id);
    editor.setTab("profiles");
  };
  // En el resumen, «Parar» está en el carril que se abre: no se repite arriba.
  const stopInLane =
    activeTab === "summary" && !!control.cancelTarget && !!runningRun(control);
  return (
    <>
      <SectionChrome
        title={text.title}
        tabs={[
          { id: "summary", etiqueta: text.summaryTab, visible: true },
          {
            id: "profiles",
            etiqueta: text.profilesTab,
            visible: true,
            flyout: true,
          },
          { id: "applications", etiqueta: text.applications, visible: true },
          { id: "recent", etiqueta: text.recentTab, visible: true },
        ]}
        activeTab={activeTab}
        onTabChange={(id) => editor.navigate(id as LauncherTab)}
        rail={false}
      />
      <SectionPanel activeTab={activeTab}>
        <ResidentControlNotice
          control={control}
          showCancel={
            !stopInLane &&
            (activeTab !== "profiles" || full || !control.hasProfiles)
          }
        />
        {activeTab === "applications" ? (
          <Applications catalog={catalog} setCatalog={setCatalog} />
        ) : activeTab === "recent" ? (
          <Recent view={view} control={control} onOpen={openProfile} />
        ) : (
          <Launcher
            control={control}
            removal={removal}
            status={resident}
            summary={activeTab === "summary"}
            recent={<ResumenRecent control={control} onOpen={openProfile} />}
          />
        )}
      </SectionPanel>
      <ResidentInbox view={resident} answer={answer} review={review} />
    </>
  );
}
