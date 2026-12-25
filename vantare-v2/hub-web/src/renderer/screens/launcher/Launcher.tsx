import { useQueryClient } from "@tanstack/react-query";
import { useCallback, useEffect, useRef, useState } from "react";
import type {
  LauncherProfile,
  ResidentRemoveTarget,
  ResidentView,
} from "../../../contract/generated/contract";
import { useHost } from "../../app/Host";
import { useLauncherRequest } from "../../app/LauncherRequest";
import { HostFailure, InvalidHostResponse } from "../../bridge/client";
import { launcherText as text } from "../../i18n/launcher";
import { profileText } from "../../i18n/profile-editor";
import { Button } from "../../ui/Button";
import { Callout, Skeleton } from "../../ui/Data";
import {
  CheckedRemovalDialog,
  RemovalFeedback,
} from "../../ui/launcher/CheckedRemovalDialog";
import {
  ProfileActionFeedback,
  type ProfileCardAction,
} from "../../ui/launcher/ProfileActions";
import { LauncherOptions } from "../../ui/launcher/ProfileOptions";
import { LauncherProfiles, ProfileList } from "../../ui/launcher/Profiles";
import { LauncherSummary } from "../../ui/launcher/Summary";
import { snapshot, useProfileEditorState } from "./editor-state";
import { ProfileEditor } from "./ProfileEditor";
import { useProfileAction } from "./profile-actions";
import { profileFailure } from "./profile-errors";
import type { ResidentControlController } from "./resident-control";
import type { ResidentRemovalController } from "./resident-removal";
import {
  launcherKey,
  launcherSelectionKey,
  useLauncherSnapshot,
} from "./state";
import { useCardSteps } from "./useCardSteps";

function failureText(failure: unknown): string {
  if (failure instanceof InvalidHostResponse) return text.invalidResponse;
  if (failure instanceof HostFailure) {
    switch (failure.detail.kind) {
      case "busy":
        return text.busy;
      case "coreUnavailable":
        return text.coreUnavailable;
      case "denied":
        return text.denied;
    }
  }
  return text.failed;
}
export function Launcher({
  control,
  removal,
  status,
  summary = false,
}: {
  /** Las tarjetas de todos los perfiles en vez de la ficha de uno. */
  summary?: boolean;
  status?: ResidentView;
  control?: ResidentControlController;
  removal: ResidentRemovalController;
}) {
  const { client } = useHost();
  const action = useProfileAction();
  const launchRequest = useLauncherRequest();
  const heading = useRef<HTMLHeadingElement>(null);
  const reconciledUnknown = useRef<typeof removal.attempt>(undefined);
  const [removedProfile, setRemovedProfile] = useState<string>();
  const [removing, setRemoving] = useState<{
    profile: LauncherProfile;
    target?: ResidentRemoveTarget;
  }>();
  const editor = useProfileEditorState();
  const query = useQueryClient();
  const { view, selected } = useLauncherSnapshot();
  const setView = useCallback(
    (view: import("../../../contract/generated/contract").LauncherView) => {
      query.setQueryData(launcherKey, view);
    },
    [query],
  );
  const setSelected = (id: string) => {
    query.setQueryData(launcherSelectionKey, id);
  };
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<string>();
  const [accepted, setAccepted] = useState(false);
  // The acknowledgment is transient, not a synthesized resident state. A chain
  // may finish between two 500 ms status samples without producing a transition.
  useEffect(() => {
    if (!accepted) return;
    const timer = window.setTimeout(() => setAccepted(false), 1500);
    return () => window.clearTimeout(timer);
  }, [accepted]);
  const busy = useRef(false);
  const alive = useRef(true);
  useEffect(() => {
    alive.current = true;
    return () => {
      alive.current = false;
    };
  }, []);
  const reload = useCallback(async () => {
    if (!client || busy.current) return;
    busy.current = true;
    setPending(true);
    try {
      const reply = await client.request({ method: "launcher.get" });
      if (alive.current && reply.method === "launcher.get") {
        setView(reply.value);
        setAccepted(false);
        setError(undefined);
      }
    } catch (failure) {
      if (alive.current) setError(failureText(failure));
    } finally {
      busy.current = false;
      if (alive.current) setPending(false);
    }
  }, [client, setView]);
  useEffect(() => {
    // The frame's live feed may already have a fresh snapshot. Do not disable
    // the newly visible controls for a redundant initial read in that case.
    if (!query.getQueryData(launcherKey)) void reload();
  }, [reload, query]);
  useEffect(() => {
    if (!client) return;
    const off = client.listen((message) => {
      if (message.kind === "event" && message.event.topic === "launcher") {
        setView(message.event.value);
        setAccepted(false);
      }
    });
    const unsubscribe = client.subscribe("launcher");
    return () => {
      unsubscribe();
      off();
    };
  }, [client, setView]);
  const inlineId = editor.value?.inline ? editor.value.draft.id : undefined;
  const shownId = inlineId ?? selected;
  const shown =
    view?.profiles.find((item) => item.id === shownId) ??
    view?.profiles.find((item) => item.favorite) ??
    view?.profiles[0];
  const card = useCardSteps(
    view,
    shown,
    !!view?.running || !!view?.protected || !!control?.busy,
    status,
  );
  // Elegir otro perfil con cambios pregunta antes; si se descartan, se cambia.
  const next = useRef<string>(undefined);
  useEffect(() => {
    if (!editor.value && next.current) {
      query.setQueryData(launcherSelectionKey, next.current);
      next.current = undefined;
    }
  }, [editor.value, query]);
  async function openEditor(id: string | null) {
    // Lo cambiado en la ficha entra en el editor tal cual.
    if (editor.value?.inline && editor.value.draft.id === id) {
      editor.set({ ...editor.value, inline: false });
      return;
    }
    if (editor.value?.inline) {
      editor.close();
      return;
    }
    if (!client || busy.current || view?.protected) return;
    busy.current = true;
    setPending(true);
    try {
      const reply = await client.request({
        method: "launcher.profile.get",
        id,
      });
      if (alive.current && reply.method === "launcher.profile.get")
        editor.set(snapshot(reply.value, id === null));
    } catch (failure) {
      if (alive.current) setError(profileFailure(failure, true));
    } finally {
      busy.current = false;
      if (alive.current) setPending(false);
    }
  }
  async function prepareDuplicate(profile: LauncherProfile) {
    if (!client || !view || busy.current || view.protected) return;
    busy.current = true;
    setPending(true);
    setError(undefined);
    try {
      const reply = await client.request({
        method: "launcher.profile.prepareDuplicate",
        id: profile.id,
        baseRevision: view.revision,
      });
      if (alive.current && reply.method === "launcher.profile.prepareDuplicate")
        editor.set({
          ...snapshot(
            { revision: reply.value.baseRevision, draft: reply.value.draft },
            true,
          ),
          preparedDuplicate: true,
        });
    } catch (failure) {
      if (alive.current)
        setError(
          failure instanceof HostFailure && failure.detail.kind === "busy"
            ? profileText.duplicatePrepareBusy
            : profileFailure(failure, true),
        );
    } finally {
      busy.current = false;
      if (alive.current) setPending(false);
    }
  }
  async function launch(profile: LauncherProfile) {
    if (
      !client ||
      !view ||
      busy.current ||
      launchRequest.busy() ||
      !profile.launchable
    )
      return;
    busy.current = true;
    setPending(true);
    setAccepted(false);
    setError(undefined);
    try {
      const reply = await launchRequest.request({
        method: "launcher.launchChecked",
        profile: profile.id,
        baseRevision: view.revision,
      });
      if (alive.current && reply.method === "launcher.launchChecked") {
        setAccepted(true);
      }
    } catch (failure) {
      if (!alive.current) return;
      if (
        failure instanceof HostFailure &&
        failure.detail.kind === "launcherConflict"
      ) {
        setView(failure.detail.current);
        setError(text.changed);
      } else setError(failureText(failure));
    } finally {
      busy.current = false;
      if (alive.current) setPending(false);
    }
  }
  function profileAction(profile: LauncherProfile, kind: ProfileCardAction) {
    if (!view || pending || action.pending) return;
    if (kind === "remove") {
      removal.dismiss();
      setRemoving({ profile, target: removal.target(profile.id) });
      return;
    }
    const baseRevision = view.revision;
    switch (kind) {
      case "favorite":
        void action.execute({
          method: "launcher.profile.favorite",
          id: profile.id,
          favorite: !profile.favorite,
          baseRevision,
        });
        break;
      case "duplicate":
        void prepareDuplicate(profile);
        break;
      case "trigger":
        void action.execute({
          method: "launcher.trigger",
          id: view.lmuTrigger === profile.id ? null : profile.id,
          baseRevision,
        });
        break;
    }
  }
  useEffect(() => {
    const attempt = removal.attempt;
    if (
      attempt?.phase.kind === "unknown" &&
      reconciledUnknown.current !== attempt
    ) {
      reconciledUnknown.current = attempt;
      void reload();
    }
  }, [removal.attempt, reload]);
  useEffect(() => {
    if (removing && removal.attempt?.phase.kind === "removed") {
      setRemovedProfile(removing.profile.id);
      setRemoving(undefined);
      void reload();
    }
  }, [removing, removal.attempt, reload]);
  useEffect(() => {
    if (
      removedProfile &&
      view &&
      !view.profiles.some((profile) => profile.id === removedProfile)
    ) {
      heading.current?.focus();
      setRemovedProfile(undefined);
    }
  }, [removedProfile, view]);
  if (editor.value && !editor.value.inline)
    return (
      <ProfileEditor
        status={status}
        aside={
          view && (
            <ProfileList
              view={view}
              current={editor.value.draft.id ?? undefined}
              disabled={editor.value.pending}
              launchDisabled
              // Cambiar de perfil cierra el editor, y con cambios pregunta antes.
              onSelect={(id) => {
                if (id === editor.value?.draft.id) return;
                setSelected(id);
                editor.close();
              }}
            />
          )
        }
      />
    );
  if (!view)
    return error ? (
      <Callout
        tone="err"
        title={error}
        actions={
          <Button onClick={() => void reload()} busy={pending}>
            {text.reload}
          </Button>
        }
      />
    ) : (
      <Skeleton label={text.loading} />
    );
  function select(id: string) {
    if (!card.dirty) return setSelected(id);
    if (id === inlineId) return;
    next.current = id;
    editor.close();
  }
  function open(id: string) {
    select(id);
    editor.setTab("profiles");
  }
  const favorite =
    view.profiles.find((item) => item.favorite) ?? view.profiles[0];
  const feedback = (
    <>
      {action.failure && (
        <ProfileActionFeedback
          conflict={action.failure.revision !== undefined}
          pending={action.pending}
          canRetry={action.canRetry}
          onRetry={action.retry}
          onDiscard={action.discard}
        />
      )}
      <RemovalFeedback control={removal} />
    </>
  );
  const removalDialog = (
    <CheckedRemovalDialog
      name={removing?.profile.name}
      target={removing?.target}
      control={removal}
      onClose={() => {
        setRemoving(undefined);
        removal.dismiss();
      }}
    />
  );
  if (summary)
    return (
      <>
        {card.saver}
        <LauncherSummary
          headingRef={heading}
          view={view}
          disabled={pending || action.pending || view.running}
          notices={
            <>
              {feedback}
              {error && (
                <Callout
                  tone="err"
                  title={error}
                  actions={
                    <Button disabled={pending} onClick={() => void reload()}>
                      {text.reload}
                    </Button>
                  }
                />
              )}
              {view.protected && <Callout tone="warn" title={text.protected} />}
            </>
          }
          launch={
            favorite && {
              profile: favorite,
              disabled:
                !!control?.busy ||
                !favorite.launchable ||
                view.protected ||
                view.running ||
                pending,
              run: () => {
                open(favorite.id);
                void launch(favorite);
              },
            }
          }
          onOpen={open}
          onAction={profileAction}
          onNew={() => void openEditor(null)}
        />
        {removalDialog}
      </>
    );
  return (
    <>
      {feedback}
      {card.saver}
      <LauncherProfiles
        steps={card.render}
        cardActions={card.actions}
        headingRef={heading}
        options={
          <LauncherOptions
            view={view}
            selected={shownId}
            pending={action.pending}
            disabled={card.dirty}
            onOption={(id, patch) =>
              void action.execute({
                method: "launcher.profile.option",
                id,
                patch,
                baseRevision: view.revision,
              })
            }
          />
        }
        view={view}
        selected={shownId}
        pending={pending || action.pending || launchRequest.pending}
        error={error}
        accepted={accepted}
        control={control}
        onAction={profileAction}
        onSelect={select}
        onBack={() => {
          setSelected("");
          editor.setTab("summary");
        }}
        onEdit={(id) => void openEditor(id)}
        onNew={() => void openEditor(null)}
        onApplications={() => editor.setTab("applications")}
        onLaunch={(profile) => void launch(profile)}
        onReload={() => void reload()}
      />
      {removalDialog}
    </>
  );
}
