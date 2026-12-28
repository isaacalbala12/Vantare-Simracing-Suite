import { type ReactNode, type Ref, useState } from "react";
import type {
  LauncherProfile,
  LauncherView,
} from "../../../contract/generated/contract";
import type { ResidentStepState } from "../../../contract/generated/launcher_resident";
import type { PhotoKey } from "../../../contract/photos-bridge";
import { Glyph } from "../../assets/icons/Glyph";
import { launcherText as text } from "../../i18n/launcher";
import { controlText } from "../../i18n/launcher-control";
import { resultsText } from "../../i18n/launcher-results";
import type { ResidentControlController } from "../../screens/launcher/resident-control";
import { runningRun } from "../../screens/launcher/running";
import type { ProfileDelays } from "../../screens/launcher/useProfileDelays";
import { Button } from "../Button";
import { Page, PageHead } from "../kit";
import { FotoPicker } from "../kit/FotoPicker";
import { type ProfileCardAction, ProfileCardActions } from "./ProfileActions";
import { AppMark, canDuplicate } from "./Profiles";
import "./lanzador.css";

/** Los que caben en un carril; con más, se enseña uno menos y «+N». */
const lane = 5;

type Step = {
  id: string;
  name: string;
  state?: "missing" | "failed" | "ready" | "opening";
  note?: string;
};

/** Lo que pasó o está pasando con este perfil, según el residente. */
function runOf(
  view: LauncherView,
  item: LauncherProfile,
  control?: ResidentControlController,
) {
  const results = control?.results;
  if (
    view.protected ||
    results?.kind !== "known" ||
    results.value.profile !== item.id ||
    results.value.revision !== view.revision
  )
    return undefined;
  return results.value;
}

function Lane({
  view,
  item,
  control,
  delays,
  disabled,
  launchBlocked,
  sent,
  onLaunch,
  onOpen,
  onAction,
  onPhoto,
}: {
  view: LauncherView;
  item: LauncherProfile;
  control?: ResidentControlController;
  delays?: readonly number[];
  disabled: boolean;
  launchBlocked: boolean;
  sent: boolean;
  onLaunch: () => void;
  onOpen: () => void;
  onAction: (action: ProfileCardAction) => void;
  onPhoto: () => void;
}) {
  const run = runOf(view, item, control);
  const active = !!run && !run.outcome && view.running;
  const states: (ResidentStepState | undefined)[] = [];
  // De una prueba solo interesa mientras corre; su fallo está en la ficha.
  if (run && (active || run.mode === "profile"))
    for (const step of run.steps) states[step.index] = step.state;
  const apps = item.apps.map((id) => view.apps.find((app) => app.id === id));
  // Las esperas son de la lectura del perfil: si no casan, no se enseñan.
  const waits = delays?.length === apps.length ? delays : undefined;
  const steps: Step[] = item.apps.map((id, index) => {
    const app = apps[index];
    const base = { id, name: app?.name ?? resultsText.missingApp };
    const state = states[index];
    if (!app?.available)
      return { ...base, state: "missing", note: text.unavailable };
    if (state === "failed")
      return { ...base, state: "failed", note: text.appFailed };
    if (active && state === "ready")
      return { ...base, state: "ready", note: text.appOpened };
    if (active && (state === "launching" || state === "waiting"))
      return { ...base, state: "opening", note: resultsText.states[state] };
    const wait = waits?.[index];
    return { ...base, note: wait ? text.stepWait(wait) : undefined };
  });
  const lacking = steps.filter((step) => step.state === "missing");
  const failed = steps.find((step) => step.state === "failed");
  let warn = false;
  let status: string;
  if (active) {
    const chosen = run.steps.filter((step) => step.state !== "not-selected");
    status = text.openingStep(
      chosen.filter((step) => step.state === "ready").length,
      chosen.length,
    );
  } else if (sent) status = text.queued;
  else if (item.imported) status = text.importedOrigin;
  else if (lacking.length) {
    warn = true;
    status = text.lacks(lacking.map((step) => step.name));
  } else if (failed) {
    warn = true;
    status = resultsText.notOpened(failed.name);
  } else if (run?.mode === "profile" && run.outcome?.kind === "failed") {
    warn = true;
    status = resultsText.failed;
  } else if (!steps.length) status = text.noSteps;
  else if (!item.launchable) status = text.review;
  else status = text.ready(steps.length);
  const shown = steps.length > lane ? steps.slice(0, lane - 1) : steps;
  const rest = steps.slice(shown.length);
  const stop = active ? control?.cancelTarget : undefined;
  const stopReason = stop
    ? control?.reason({ kind: "cancel", target: stop })
    : undefined;
  return (
    <li className="v-launcher-lane">
      <div className="v-launcher-lane-name">
        <h2>
          <ProfileCardActions
            profile={item}
            canDuplicate={canDuplicate(view, item)}
            triggered={view.lmuTrigger === item.id}
            disabled={disabled || view.protected}
            onAction={onAction}
            onPhoto={onPhoto}
          >
            <button
              type="button"
              className="v-launcher-lane-open"
              onClick={onOpen}
            >
              {item.name}
            </button>
          </ProfileCardActions>
        </h2>
        <p
          className="v-launcher-lane-state"
          data-warn={warn || lacking.length > 0 || undefined}
        >
          {status}
        </p>
      </div>
      <ol className="v-launcher-line" aria-label={text.stepsOf(item.name)}>
        {shown.map((step, index) => (
          // El mismo programa puede repetirse: la posición lo distingue.
          // biome-ignore lint/suspicious/noArrayIndexKey: lista sin reordenar
          <li key={index} data-state={step.state}>
            <AppMark app={{ id: step.id, name: step.name, available: true }} />
            <span className="v-launcher-line-name">{step.name}</span>
            {step.note && <small>{step.note}</small>}
          </li>
        ))}
        {rest.length > 0 && (
          <li
            data-state={
              rest.find((step) => step.state === "missing")?.state ??
              rest.find((step) => step.state === "failed")?.state
            }
          >
            <span className="v-launcher-app-mark">
              {text.moreApps(rest.length)}
            </span>
            <span className="v-sr-only">
              {text.moreNames(rest.map((step) => step.name))}
            </span>
          </li>
        )}
      </ol>
      {stop ? (
        <Button
          aria-label={text.stopProfile(item.name)}
          title={stopReason ? controlText[stopReason] : controlText.cancelHelp}
          aria-disabled={!!stopReason}
          onClick={() => {
            if (!stopReason) void control?.cancel(stop);
          }}
        >
          {text.stopAction}
        </Button>
      ) : (
        <Button
          variant={item.favorite ? "primary" : "neutral"}
          className="v-launcher-launch"
          aria-label={
            item.favorite
              ? text.launchFavorite(item.name)
              : text.launchProfile(item.name)
          }
          aria-keyshortcuts={item.favorite ? "Control+L" : undefined}
          disabled={
            launchBlocked || disabled || view.protected || !item.launchable
          }
          onClick={onLaunch}
        >
          <Glyph name="play" size={15} />
          {text.launch} {item.favorite && <kbd>{text.favoriteKey}</kbd>}
        </Button>
      )}
    </li>
  );
}

/** El resumen del Lanzador: un carril por perfil, todos por igual. */
export function LauncherSummary({
  view,
  disabled,
  notices,
  control,
  delays,
  launchBlocked,
  sent,
  recent,
  onLaunch,
  onOpen,
  onAction,
  onNew,
  headingRef,
}: {
  headingRef?: Ref<HTMLHeadingElement>;
  view: LauncherView;
  disabled: boolean;
  /** Lo que ha ido mal, encima de los carriles. */
  notices?: ReactNode;
  control?: ResidentControlController;
  delays: ProfileDelays;
  launchBlocked: boolean;
  /** El perfil cuya orden se acaba de enviar. */
  sent?: string;
  recent?: ReactNode;
  onLaunch: (profile: LauncherProfile) => void;
  onOpen: (id: string) => void;
  onAction: (profile: LauncherProfile, action: ProfileCardAction) => void;
  onNew: () => void;
}) {
  const [photo, setPhoto] = useState<PhotoKey>();
  // Mientras se abre uno, los demás no se lanzan aunque la vista vaya atrasada.
  const opening = !!control && !!runningRun(control) && view.running;
  return (
    <Page scroll>
      <PageHead
        title={
          view.profiles.length || view.protected
            ? text.summaryTitle
            : text.emptyTitle
        }
        actions={
          <Button disabled={disabled || view.protected} onClick={onNew}>
            <Glyph name="plus" size={15} />
            {text.newProfile}
          </Button>
        }
      />
      <h2 ref={headingRef} tabIndex={-1} className="v-sr-only">
        {text.title}
      </h2>
      {notices}
      <div className="v-launcher-lanes">
        <ul className="v-launcher-summary" aria-label={text.yourProfiles}>
          {view.profiles.map((item) => (
            <Lane
              key={item.id}
              view={view}
              item={item}
              control={control}
              delays={delays[item.id]}
              disabled={disabled}
              launchBlocked={launchBlocked || opening}
              sent={sent === item.id}
              onLaunch={() => onLaunch(item)}
              onOpen={() => onOpen(item.id)}
              onAction={(action) => onAction(item, action)}
              onPhoto={() => setPhoto(`perfil:${item.id}`)}
            />
          ))}
        </ul>
      </div>
      {view.profiles.length > 0 && recent}
      {photo && (
        <FotoPicker para={photo} open onClose={() => setPhoto(undefined)} />
      )}
    </Page>
  );
}
