import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import type { CatalogView } from "../../../contract/generated/contract";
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
import { Recent } from "./Recent";
import { useResident } from "./resident";
import { useResidentAnswer } from "./resident-answer";
import { useResidentControl } from "./resident-control";
import { useResidentRemoval } from "./resident-removal";
import { useResidentReview } from "./resident-review";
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
  const [catalog, setCatalog] = useState<CatalogView>();
  const resident = useResident();
  const removal = useResidentRemoval(resident);
  const answer = useResidentAnswer(resident);
  const review = useResidentReview(resident, answer);
  const control = useResidentControl(resident);
  const full = !!editor.value && !editor.value.inline;
  const { view } = useLauncherSnapshot();
  const activeTab = full ? "profiles" : editor.tab;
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
          showCancel={activeTab !== "profiles" || full || !control.hasProfiles}
        />
        {activeTab === "applications" ? (
          <Applications catalog={catalog} setCatalog={setCatalog} />
        ) : activeTab === "recent" ? (
          <Recent
            view={view}
            control={control}
            onOpen={(id) => {
              query.setQueryData(launcherSelectionKey, id);
              editor.setTab("profiles");
            }}
          />
        ) : (
          <Launcher
            control={control}
            removal={removal}
            status={resident}
            summary={activeTab === "summary"}
          />
        )}
      </SectionPanel>
      <ResidentInbox view={resident} answer={answer} review={review} />
    </>
  );
}
