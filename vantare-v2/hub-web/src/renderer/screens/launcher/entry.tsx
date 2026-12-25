import { useState } from "react";
import type { CatalogView } from "../../../contract/generated/contract";
import { SectionChrome, SectionPanel } from "../../app/SectionChrome";
import { launcherText as text } from "../../i18n/launcher";
import { ResidentControlNotice } from "../../ui/launcher/ResidentControlNotice";
import { ResidentInbox } from "../../ui/launcher/ResidentInbox";
import { Applications } from "./Applications";
import { ProfileEditorProvider, useProfileEditorState } from "./editor-state";
import { Launcher } from "./Launcher";
import { useResident } from "./resident";
import { useResidentAnswer } from "./resident-answer";
import { useResidentControl } from "./resident-control";
import { useResidentRemoval } from "./resident-removal";
import { useResidentReview } from "./resident-review";
export default function LauncherEntry() {
  return (
    <ProfileEditorProvider>
      <LauncherContent />
    </ProfileEditorProvider>
  );
}
function LauncherContent() {
  const editor = useProfileEditorState();
  const [catalog, setCatalog] = useState<CatalogView>();
  const resident = useResident();
  const removal = useResidentRemoval(resident);
  const answer = useResidentAnswer(resident);
  const review = useResidentReview(resident, answer);
  const control = useResidentControl(resident);
  const full = !!editor.value && !editor.value.inline;
  const activeTab = full ? "profiles" : editor.tab;
  return (
    <>
      <SectionChrome
        title={text.title}
        tabs={[
          {
            id: "profiles",
            etiqueta: text.profilesTab,
            visible: true,
            flyout: true,
          },
          { id: "applications", etiqueta: text.applications, visible: true },
        ]}
        activeTab={activeTab}
        onTabChange={(id) => {
          if (id === "profiles" || id === "applications") editor.navigate(id);
        }}
        rail={false}
      />
      <SectionPanel activeTab={activeTab}>
        <ResidentControlNotice
          control={control}
          showCancel={
            full || editor.tab === "applications" || !control.hasProfiles
          }
        />
        {editor.tab === "applications" && !full ? (
          <Applications catalog={catalog} setCatalog={setCatalog} />
        ) : (
          <Launcher control={control} removal={removal} status={resident} />
        )}
      </SectionPanel>
      <ResidentInbox view={resident} answer={answer} review={review} />
    </>
  );
}
