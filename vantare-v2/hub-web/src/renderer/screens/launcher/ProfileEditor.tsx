import { useQueryClient } from "@tanstack/react-query";
import { type RefObject, useEffect, useRef, useState } from "react";
import {
  profileLimits,
  type ResidentView,
} from "../../../contract/generated/contract";
import { isProfileDraft } from "../../../contract/profile-validation";
import { useHost } from "../../app/Host";
import { HostFailure } from "../../bridge/client";
import { residentText } from "../../i18n/launcher-resident";
import { profileText as text } from "../../i18n/profile-editor";
import { hubKeys } from "../../ui/hub-shortcuts";
import { useToastManager } from "../../ui/Layers";
import {
  ArgumentLossDialog,
  ProfileEditorFields,
} from "../../ui/launcher/ProfileEditor";
import {
  type EditorSnapshot,
  isDirty,
  snapshot,
  useProfileEditorState,
} from "./editor-state";
import { mergeDraft } from "./merge-draft";
import { profileFailure } from "./profile-errors";
import {
  launcherKey,
  launcherSelectionKey,
  useLauncherSnapshot,
} from "./state";

function argumentLoss(value: EditorSnapshot): number {
  return value.original.steps.filter(
    (step) =>
      step.hasCustomArguments &&
      !value.draft.steps.some(
        (current) =>
          current.key !== null &&
          current.key === step.key &&
          current.appId === step.appId,
      ),
  ).length;
}
export function ProfileEditor({
  status,
  inline,
}: {
  /** Sin formulario: solo guarda lo cambiado en la ficha. */
  inline?: {
    actions: RefObject<{ save: () => void; retry: () => void } | null>;
    onError: (error: string | undefined) => void;
  };
  status?: ResidentView;
}) {
  const { client } = useHost();
  const query = useQueryClient();
  const { view } = useLauncherSnapshot();
  const { value, set, update, close } = useProfileEditorState();
  const toast = useToastManager();
  const [error, setError] = useState<string>();
  // Una copia que nunca salió se guarda como la primera vez; si salió, no se repite.
  const readInvalid = useRef(
    !!value?.restored && (!value.preparedDuplicate || !!value.sent),
  );
  const [confirmation, setConfirmation] = useState<{
    revision: string;
    source: EditorSnapshot;
  }>();
  const busy = useRef(false);
  const alive = useRef(true);
  const actions = useRef({ save: () => {}, cancel: () => {} });
  useEffect(() => {
    const key = (event: KeyboardEvent) => {
      if (event.defaultPrevented) return;
      if (event.key === "Escape" && !busy.current) {
        event.preventDefault();
        actions.current.cancel();
      } else if (
        event.ctrlKey &&
        !event.altKey &&
        !event.metaKey &&
        event.key.toLowerCase() === hubKeys.save
      ) {
        event.preventDefault();
        actions.current.save();
      }
    };
    window.addEventListener("keydown", key);
    return () => window.removeEventListener("keydown", key);
  }, []);
  useEffect(() => {
    alive.current = true;
    return () => {
      alive.current = false;
    };
  }, []);
  const report = inline?.onError;
  useEffect(() => report?.(error), [report, error]);
  if (!value || !view) return null;
  const current = value;
  function move(index: number, direction: -1 | 1) {
    const target = index + direction;
    if (target < 0 || target >= current.draft.steps.length) return;
    const steps = [...current.draft.steps];
    const stepKeys = [...current.stepKeys];
    [steps[index], steps[target]] = [steps[target], steps[index]];
    [stepKeys[index], stepKeys[target]] = [stepKeys[target], stepKeys[index]];
    set({ ...current, draft: { ...current.draft, steps }, stepKeys });
  }
  function reorder(from: number, to: number) {
    if (from === to) return;
    const steps = [...current.draft.steps];
    const stepKeys = [...current.stepKeys];
    steps.splice(to, 0, ...steps.splice(from, 1));
    stepKeys.splice(to, 0, ...stepKeys.splice(from, 1));
    set({ ...current, draft: { ...current.draft, steps }, stepKeys });
  }
  function add() {
    if (!view || current.draft.steps.length >= profileLimits.steps) {
      setError(text.limit);
      return;
    }
    const app = view.apps.find((app) => app.available) ?? view.apps[0];
    if (!app) {
      setError(text.missing);
      return;
    }
    set({
      ...current,
      draft: {
        ...current.draft,
        steps: [
          ...current.draft.steps,
          {
            key: null,
            appId: app.id,
            delaySeconds: 2,
            hasCustomArguments: false,
          },
        ],
      },
      stepKeys: [...current.stepKeys, crypto.randomUUID()],
    });
  }
  async function save(
    revision = current.revision,
    confirmed = false,
    source = current,
  ) {
    if (!client || busy.current || !view) return;
    if (readInvalid.current) {
      if (current.preparedDuplicate) {
        setError((message) => message ?? text.duplicateUnconfirmed);
        return;
      }
      await retry();
      return;
    }
    const nameBytes = new TextEncoder().encode(source.draft.name).length;
    if (
      !source.draft.name.trim() ||
      source.draft.name.includes("\0") ||
      nameBytes > profileLimits.name
    ) {
      setError(text.invalidName);
      return;
    }
    if (!source.draft.steps.length) {
      setError(text.emptySteps);
      return;
    }
    if (
      source.draft.steps.some(
        (step) =>
          !view.apps.some((app) => app.id === step.appId && app.available),
      )
    ) {
      setError(text.missing);
      return;
    }
    const draft = source.draft;
    if (!isProfileDraft(draft)) {
      setError(text.failed);
      return;
    }
    if (!confirmed && argumentLoss(source) > 0) {
      setConfirmation({ revision, source });
      return;
    }
    busy.current = true;
    const attempted = { ...source, sent: true };
    set({ ...attempted, pending: true });
    setError(undefined);
    try {
      const reply = await client.request({
        method: "launcher.profile.save",
        draft,
        baseRevision: revision,
      });
      readInvalid.current = true;
      if (!alive.current) return;
      if (reply.method === "launcher.profile.save") {
        query.setQueryData(launcherKey, reply.value);
        // Se vuelve a la ficha del perfil guardado, también si es nuevo o copia.
        const saved =
          reply.value.profiles.find((item) => item.id === draft.id) ??
          reply.value.profiles.find(
            (item) => !view.profiles.some((old) => old.id === item.id),
          );
        if (saved) query.setQueryData(launcherSelectionKey, saved.id);
        set(null);
        toast.add({ title: text.saved });
      }
    } catch (failure) {
      readInvalid.current = true;
      if (!alive.current) return;
      set({ ...attempted, pending: false });
      if (
        failure instanceof HostFailure &&
        failure.detail.kind === "launcherConflict"
      ) {
        query.setQueryData(launcherKey, failure.detail.current);
        setError(text.conflict);
      } else
        setError(
          source.preparedDuplicate
            ? failure instanceof HostFailure && failure.detail.kind === "denied"
              ? text.duplicateDenied
              : text.duplicateUnconfirmed
            : profileFailure(failure),
        );
    } finally {
      busy.current = false;
    }
  }
  async function discard() {
    if (!client || busy.current) return;
    if (current.isNew) {
      set(null);
      return;
    }
    busy.current = true;
    set({ ...current, pending: true });
    try {
      const reply = await client.request({
        method: "launcher.profile.get",
        id: current.draft.id,
      });
      if (alive.current && reply.method === "launcher.profile.get") {
        set(snapshot(reply.value));
        setError(undefined);
        readInvalid.current = false;
      }
    } catch (failure) {
      if (alive.current) {
        set({ ...current, pending: false });
        setError(profileFailure(failure));
      }
    } finally {
      busy.current = false;
    }
  }
  async function retry() {
    if (current.preparedDuplicate) {
      setError((message) => message ?? text.duplicateUnconfirmed);
      return;
    }
    if (!client || busy.current) return;
    busy.current = true;
    set({ ...current, pending: true });
    try {
      let reply: Awaited<ReturnType<typeof client.request>>;
      try {
        reply = await client.request({
          method: "launcher.profile.get",
          id: current.draft.id,
        });
      } catch (failure) {
        if (
          !current.isNew ||
          !(failure instanceof HostFailure) ||
          failure.detail.kind !== "denied"
        )
          throw failure;
        reply = await client.request({
          method: "launcher.profile.get",
          id: null,
        });
      }
      if (!alive.current || reply.method !== "launcher.profile.get") return;
      const source = mergeDraft(current, reply.value);
      set(source);
      readInvalid.current = false;
      setError(undefined);
      busy.current = false;
      if (isDirty(source)) await save(source.revision, false, source);
      else toast.add({ title: text.refreshed });
    } catch (failure) {
      if (alive.current) {
        set({ ...current, pending: false });
        setError(profileFailure(failure));
      }
    } finally {
      busy.current = false;
    }
  }
  actions.current = {
    save: () => void save(),
    cancel: () => {
      if (confirmation) setConfirmation(undefined);
      else close();
    },
  };
  if (inline) inline.actions.current = { save: () => void save(), retry };
  const argumentDialog = (
    <ArgumentLossDialog
      count={confirmation ? argumentLoss(confirmation.source) : 0}
      changedRevision={confirmation?.source.argumentLossFromRevision ?? false}
      onCancel={() => setConfirmation(undefined)}
      onConfirm={() => {
        if (confirmation) {
          const { revision, source } = confirmation;
          setConfirmation(undefined);
          void save(revision, true, source);
        }
      }}
    />
  );
  if (inline) return argumentDialog;
  return (
    <>
      <ProfileEditorFields
        draft={current.draft}
        apps={view.apps}
        rowKeys={current.stepKeys}
        pending={current.pending}
        error={error}
        canRetry={!current.preparedDuplicate}
        focusName={current.preparedDuplicate}
        resident={status?.online ?? view.resident}
        registration={
          current.draft.hotkey
            ? residentText.registration[
                status?.registrations.find(
                  (item) =>
                    item.id === current.draft.id &&
                    item.hotkey === current.draft.hotkey,
                )?.state ?? "unconfirmed"
              ]
            : undefined
        }
        onReorder={reorder}
        onChange={update}
        onMove={move}
        onRemove={(index) =>
          set({
            ...current,
            draft: {
              ...current.draft,
              steps: current.draft.steps.filter((_, i) => i !== index),
            },
            stepKeys: current.stepKeys.filter((_, i) => i !== index),
          })
        }
        onAdd={add}
        onSave={() => void save()}
        onCancel={close}
        onRetry={() => void retry()}
        onDiscard={() => void discard()}
      />
      {argumentDialog}
    </>
  );
}
