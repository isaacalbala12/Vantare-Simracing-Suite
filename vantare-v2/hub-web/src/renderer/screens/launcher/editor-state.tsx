import {
  createContext,
  type Dispatch,
  type ReactNode,
  type SetStateAction,
  useContext,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
} from "react";
import type {
  ProfileDraft,
  ProfileEditorView,
} from "../../../contract/generated/contract";
import { useDraft, useDrafts } from "../../app/drafts";
import { useHost } from "../../app/Host";
import type { Client } from "../../bridge/client";
import { profileText as text } from "../../i18n/profile-editor";
import { useToastManager } from "../../ui/Layers";
import { DiscardProfileDialog } from "../../ui/launcher/ProfileEditor";
import { ProfileActionProvider } from "./profile-actions";
export interface EditorSnapshot extends ProfileEditorView {
  original: ProfileDraft;
  pending: boolean;
  isNew: boolean;
  stepKeys: string[];
  restored?: boolean;
  /** Ya salió un guardado: al volver hay que releer antes de repetirlo. */
  sent?: boolean;
  /** Recuperado tras salir a pista y aún no enseñado. */
  unseen?: boolean;
  preparedDuplicate?: boolean;
  argumentLossFromRevision?: boolean;
}
export function snapshot(
  value: ProfileEditorView,
  isNew = false,
): EditorSnapshot {
  return {
    ...value,
    pending: false,
    isNew,
    original: structuredClone(value.draft),
    stepKeys: value.draft.steps.map(() => crypto.randomUUID()),
  };
}
const EditorContext = createContext<{
  tab: "profiles" | "applications";
  navigate: (tab: "profiles" | "applications") => void;
  setTab: Dispatch<SetStateAction<"profiles" | "applications">>;
  createApplication: boolean;
  setCreateApplication: Dispatch<SetStateAction<boolean>>;
  value: EditorSnapshot | null;
  set: Dispatch<SetStateAction<EditorSnapshot | null>>;
  update: (patch: Partial<ProfileDraft>) => void;
  close: () => void;
} | null>(null);
export const draftKey = "launcher.profile";
// Una guarda por cliente, viva también mientras se mira otra sección.
const guarded = new WeakSet<Client>();
export function isDirty(value: EditorSnapshot | null | undefined): boolean {
  return (
    !!value && JSON.stringify(value.draft) !== JSON.stringify(value.original)
  );
}
export function ProfileEditorProvider({ children }: { children: ReactNode }) {
  const drafts = useDrafts();
  const { client } = useHost();
  const toast = useToastManager();
  useState(() => {
    const saved = drafts.get<EditorSnapshot>(draftKey);
    if (saved)
      drafts.set(draftKey, { ...saved, pending: false, restored: true });
  });
  const [value, set] = useDraft<EditorSnapshot | null>(draftKey, null);
  useEffect(() => {
    if (value?.unseen) set({ ...value, unseen: false, restored: true });
  }, [value, set]);
  const [confirmClose, setConfirmClose] = useState(false);
  const [tab, setTab] = useState<"profiles" | "applications">("profiles");
  const [createApplication, setCreateApplication] = useState(false);
  const requestedTab = useRef<"profiles" | "applications" | undefined>(
    undefined,
  );
  const finishClose = () => {
    if (requestedTab.current) setTab(requestedTab.current);
    requestedTab.current = undefined;
    setConfirmClose(false);
    set(null);
  };
  const wasEditing = useRef(value !== null);
  useLayoutEffect(() => {
    if (wasEditing.current && !value)
      document.querySelector<HTMLElement>("[data-launcher-edit]")?.focus();
    wasEditing.current = value !== null;
  }, [value]);
  useEffect(() => {
    if (!client || guarded.has(client)) return;
    guarded.add(client);
    client.addCloseGuard((reason) => {
      if (reason === "live") return true;
      const saved = drafts.get<EditorSnapshot>(draftKey);
      if (!saved?.pending && !isDirty(saved)) return true;
      toast.add({ title: text.unsaved, type: "warn" });
      return false;
    });
  }, [client, drafts, toast]);
  const close = () => {
    if (value?.pending) return;
    if (isDirty(value)) setConfirmClose(true);
    else finishClose();
  };
  const navigate = (target: "profiles" | "applications") => {
    if (value?.pending) return;
    if (!value) {
      setTab(target);
      return;
    }
    requestedTab.current = target;
    close();
  };
  const update = (patch: Partial<ProfileDraft>) =>
    set((current) =>
      current ? { ...current, draft: { ...current.draft, ...patch } } : null,
    );
  return (
    <EditorContext.Provider
      value={{
        value,
        set,
        update,
        close,
        tab,
        navigate,
        setTab,
        createApplication,
        setCreateApplication,
      }}
    >
      <ProfileActionProvider>{children}</ProfileActionProvider>
      <DiscardProfileDialog
        open={confirmClose}
        onCancel={() => {
          setConfirmClose(false);
          requestedTab.current = undefined;
        }}
        onConfirm={finishClose}
      />
    </EditorContext.Provider>
  );
}
export function useProfileEditorState() {
  const value = useContext(EditorContext);
  if (!value) throw new Error("Profile editor requires its screen provider");
  return value;
}
