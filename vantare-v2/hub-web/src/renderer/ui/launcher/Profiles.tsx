import {
  type ReactNode,
  type Ref,
  useEffect,
  useId,
  useRef,
  useState,
} from "react";
import type {
  LauncherApp,
  LauncherProfile,
  LauncherView,
} from "../../../contract/generated/contract";
import {
  launcherLimits,
  profileCopySuffix,
  profileLimits,
} from "../../../contract/generated/contract";
import type { ResidentStepState } from "../../../contract/generated/launcher_resident";
import { useSectionFlyout } from "../../app/SectionChrome";
import { Glyph } from "../../assets/icons/Glyph";
import { Icon, type IconName } from "../../assets/icons/Icon";
import { frameText } from "../../i18n/frame";
import { launcherText as text } from "../../i18n/launcher";
import { actionText } from "../../i18n/launcher-actions";
import { controlText } from "../../i18n/launcher-control";
import { resultsText } from "../../i18n/launcher-results";
import type { ResidentControlController } from "../../screens/launcher/resident-control";
import { Button } from "../Button";
import { Callout } from "../Data";
import { MenuButton, Page, PageHead } from "../kit";
import { FloatingPanel } from "../kit/Floating";
import { Tooltip } from "../Layers";
import { type ProfileCardAction, ProfileCardActions } from "./ProfileActions";
import { colorApp, profileTint } from "./profileColor";
import { ResidentResults } from "./ResidentResults";
import "./lanzador.css";

const glyphs: Record<string, IconName> = {
  lmu: "v-helmet",
  obs: "v-camera",
  spotify: "v-music",
  crewchief: "headset",
  discord: "v-chat",
  simhub: "v-sliders",
  "custom:vantare": "mark",
};
/** El dibujo grande del fondo, con el icono de la aplicación que da el color. */
export function Watermark({ apps }: { apps: readonly string[] }) {
  const glyph = profileTint(apps) && glyphs[colorApp(apps) ?? ""];
  return glyph ? (
    <span className="v-launcher-watermark" aria-hidden="true">
      <Icon name={glyph} />
    </span>
  ) : null;
}
export function AppMark({
  app,
  small = false,
}: {
  app: LauncherApp;
  small?: boolean;
}) {
  return (
    <span
      className={`v-launcher-app-mark${small ? " v-launcher-app-mark--small" : ""}`}
      data-app={app.id}
      aria-hidden="true"
    >
      {glyphs[app.id] ? <Icon name={glyphs[app.id]} /> : app.name.slice(0, 1)}
    </span>
  );
}
/** La lista de perfiles: la misma al mirar y al editar. */
export function ProfileList({
  view,
  current,
  disabled,
  launchDisabled,
  triggeredActions,
  onSelect,
  onLaunch,
  onEdit,
  onNew,
  label,
}: {
  /** Nombre de la lista cuando hay dos a la vista (la del panel flotante). */
  label?: string;
  view: LauncherView;
  current?: string;
  disabled: boolean;
  launchDisabled: boolean;
  triggeredActions?: (
    profile: LauncherProfile,
    action: ProfileCardAction,
  ) => void;
  onSelect: (id: string) => void;
  onLaunch?: (profile: LauncherProfile) => void;
  onEdit?: (id: string) => void;
  /** `null` quita el botón: el panel flotante lo lleva arriba. */
  onNew?: (() => void) | null;
}) {
  const summary = (item: LauncherProfile) => {
    if (item.imported) return text.importedOrigin;
    const names = item.apps.map(
      (id) =>
        view.apps.find((app) => app.id === id)?.name ?? resultsText.missingApp,
    );
    return text.summary(names.slice(0, 3), names.length - 3);
  };
  return (
    <nav
      className="v-launcher-profiles"
      aria-label={label ?? text.yourProfiles}
    >
      {view.profiles.map((item) => {
        const row = (
          <button
            type="button"
            className="v-launcher-profile"
            aria-pressed={item.id === current}
            disabled={disabled}
            onClick={() => onSelect(item.id)}
            onDoubleClick={() => {
              if (!view.protected) onEdit?.(item.id);
            }}
            onKeyDown={(event) => {
              if (event.key === "Enter" && onEdit && !view.protected) {
                event.preventDefault();
                onEdit(item.id);
              }
            }}
          >
            <strong>
              {item.name}
              <span className="v-a11y-separator">{","}</span>
            </strong>{" "}
            <small className={item.imported ? "v-launcher-origin" : undefined}>
              {summary(item)}
            </small>
            {item.favorite && (
              <span className="v-launcher-star" title={text.favorite}>
                <Glyph name="star" size={14} />
                <span className="v-sr-only">{text.favorite}</span>
              </span>
            )}
          </button>
        );
        return (
          <div
            className="v-launcher-profile-row"
            key={item.id}
            data-current={item.id === current || undefined}
            data-tint={profileTint(item.apps)}
          >
            <Watermark apps={item.apps} />
            <button
              type="button"
              className="v-launcher-profile-play"
              aria-label={text.launchProfile(item.name)}
              disabled={launchDisabled || !item.launchable}
              onClick={() => onLaunch?.(item)}
            >
              <Glyph name={item.imported ? "shield" : "play"} size={15} />
            </button>
            {triggeredActions ? (
              <ProfileCardActions
                profile={item}
                canDuplicate={canDuplicate(view, item)}
                triggered={view.lmuTrigger === item.id}
                disabled={disabled || view.protected}
                onAction={(action) => triggeredActions(item, action)}
              >
                {row}
              </ProfileCardActions>
            ) : (
              row
            )}
          </div>
        );
      })}
      {onNew !== null && (
        <Button
          className="v-launcher-new"
          disabled={!onNew || disabled || view.protected}
          onClick={onNew}
        >
          {text.newProfile}
        </Button>
      )}
    </nav>
  );
}
export function canDuplicate(view: LauncherView, item: LauncherProfile) {
  return (
    view.profiles.length < launcherLimits.profiles &&
    new TextEncoder().encode(item.name + profileCopySuffix).length <=
      profileLimits.name
  );
}
export function LauncherProfiles({
  view,
  selected,
  pending,
  error,
  accepted,
  onSelect,
  onLaunch,
  onReload,
  onEdit,
  onNew,
  onApplications,
  onAction,
  control,
  headingRef,
  options,
  steps,
  cardActions,
  onBack,
}: {
  /** Volver al resumen de tarjetas. */
  onBack?: () => void;
  headingRef?: Ref<HTMLHeadingElement>;
  view: LauncherView;
  selected?: string;
  pending: boolean;
  error?: string;
  accepted: boolean;
  control?: ResidentControlController;
  onEdit?: (id: string) => void;
  onNew?: () => void;
  onApplications?: () => void;
  onAction: (profile: LauncherProfile, action: ProfileCardAction) => void;
  onSelect: (id: string) => void;
  onLaunch: (profile: LauncherProfile) => void;
  onReload: () => void;
  /** Las opciones rápidas del perfil, al pie de su ficha. */
  options?: ReactNode;
  /** La lista editable; mientras no se pueda leer, la de solo nombres. */
  steps?: (states: (ResidentStepState | undefined)[]) => ReactNode;
  cardActions?: ReactNode;
}) {
  const help = useId();
  const flyout = useSectionFlyout("profiles");
  const rehearseButton = useRef<HTMLButtonElement>(null);
  const cancelledHere = useRef(false);
  const showCancel = !!(view.running || control?.cancelTarget);
  useEffect(() => {
    if (showCancel) return;
    const restore = cancelledHere.current;
    cancelledHere.current = false;
    if (restore && document.activeElement === document.body)
      rehearseButton.current?.focus();
  }, [showCancel]);
  const profile =
    view.profiles.find((item) => item.id === selected) ??
    view.profiles.find((item) => item.favorite) ??
    view.profiles[0];
  const cancelTarget = control?.cancelTarget;
  const rehearseTarget =
    profile && control?.scope
      ? { ...control.scope, profile: profile.id, revision: view.revision }
      : undefined;
  const cancelReason =
    control && cancelTarget
      ? control.reason({ kind: "cancel", target: cancelTarget })
      : control?.capable
        ? "active"
        : "unsupported";
  const rehearseReason =
    control && rehearseTarget
      ? control.reason({ kind: "rehearse", target: rehearseTarget })
      : control?.capable
        ? "unavailable"
        : "unsupported";
  const knownResults =
    control?.results.kind === "known" &&
    control.results.value.profile === profile?.id &&
    control.results.value.revision === view.revision
      ? control.results.value
      : undefined;
  const apps = (item: LauncherProfile) =>
    item.apps.map(
      (id) =>
        view.apps.find((app) => app.id === id) ?? {
          id,
          name: resultsText.missingApp,
          available: false,
        },
    );
  const missing = profile ? apps(profile).filter((app) => !app.available) : [];
  const launchBlocked =
    !!control?.busy ||
    !profile?.launchable ||
    view.protected ||
    pending ||
    accepted;
  const [skipped, setSkipped] = useState<string>();
  const opened =
    knownResults?.steps.filter((step) => step.state === "ready").length ?? 0;
  const failedStep = knownResults?.outcome
    ? knownResults.steps.find((step) => step.state === "failed")
    : undefined;
  const failedName =
    profile && failedStep ? apps(profile)[failedStep.index]?.name : undefined;
  // En «Parar», o si quedó algo sin ejecutar, no hay nada con lo que seguir.
  const stopped =
    profile?.options.failure === "stop" ||
    !!knownResults?.steps.some((step) => step.state === "not-run");
  const results = control && (
    <ResidentResults
      control={control}
      view={view}
      profileId={profile?.id}
      failedName={failedName}
      stopped={stopped}
      onSkip={failedName ? () => setSkipped(knownResults?.run) : undefined}
    />
  );
  const notice = view.scanning
    ? text.scanning
    : missing.length
      ? text.missing(missing.map((app) => app.name))
      : !view.resident
        ? text.residentMissing
        : "";
  const items: ProfileCardAction[] = [
    "favorite",
    "duplicate",
    "trigger",
    "remove",
  ];
  // Lo mismo que la lista de la pantalla; al elegir algo se cierra.
  const closing =
    <T extends unknown[]>(run?: (...args: T) => void) =>
    (...args: T) => {
      flyout.close();
      run?.(...args);
    };
  return (
    <div className="v-launcher-page v-launcher-fill">
      <FloatingPanel
        open={flyout.open}
        onClose={flyout.close}
        trigger="profiles"
        title={frameText.profiles}
        count={view.profiles.length}
        action={
          onNew && !pending && !view.running && !view.protected
            ? { label: frameText.newProfile, run: closing(onNew) }
            : undefined
        }
      >
        <ProfileList
          label={frameText.profilesPanel}
          view={view}
          current={profile?.id}
          disabled={pending || view.running}
          launchDisabled={
            !!control?.busy || view.protected || pending || accepted
          }
          triggeredActions={(item, action) => {
            if (action === "remove" || action === "duplicate") flyout.close();
            onAction(item, action);
          }}
          onSelect={closing(onSelect)}
          onLaunch={closing(onLaunch)}
          onEdit={onEdit && closing(onEdit)}
          onNew={null}
        />
      </FloatingPanel>
      <Page>
        {onBack && (
          <div>
            <Button size="sm" variant="ghost" onClick={onBack}>
              <Glyph name="chevron-left" size={14} />
              {text.summaryTab}
            </Button>
          </div>
        )}
        <PageHead
          title={
            !profile
              ? text.emptyTitle
              : view.running
                ? text.runningHeading(profile.name)
                : text.heading(profile.name, profile.apps.length)
          }
          detail={
            !profile
              ? undefined
              : view.running && knownResults
                ? text.opened(opened, knownResults.steps.length)
                : profile.imported
                  ? text.importedHelp
                  : undefined
          }
          actions={
            profile && (
              <>
                {showCancel ? (
                  <Tooltip
                    id={`${help}-cancel-tooltip`}
                    label={
                      cancelReason
                        ? controlText[cancelReason]
                        : controlText.cancelHelp
                    }
                  >
                    <span>
                      <Button
                        disabled={!control}
                        focusableWhenDisabled
                        aria-disabled={!!cancelReason}
                        aria-describedby={[
                          control ? `${help}-cancel` : undefined,
                          `${help}-cancel-tooltip`,
                        ]
                          .filter(Boolean)
                          .join(" ")}
                        onBlur={(event) => {
                          if (
                            event.relatedTarget instanceof HTMLElement &&
                            event.relatedTarget !== document.body
                          )
                            cancelledHere.current = false;
                        }}
                        onClick={() => {
                          if (control && cancelTarget && !cancelReason) {
                            cancelledHere.current = true;
                            void control.cancel(cancelTarget);
                          }
                        }}
                      >
                        {text.cancel}
                      </Button>
                    </span>
                  </Tooltip>
                ) : (
                  <Tooltip
                    id={`${help}-rehearse-tooltip`}
                    label={
                      rehearseReason
                        ? controlText[rehearseReason]
                        : controlText.rehearseHelp
                    }
                  >
                    <span>
                      <Button
                        variant="ghost"
                        ref={rehearseButton}
                        disabled={!control}
                        focusableWhenDisabled
                        aria-disabled={!!rehearseReason || pending}
                        aria-describedby={[
                          control ? `${help}-rehearse` : undefined,
                          `${help}-rehearse-tooltip`,
                        ]
                          .filter(Boolean)
                          .join(" ")}
                        onClick={() => {
                          if (
                            control &&
                            rehearseTarget &&
                            !rehearseReason &&
                            !pending
                          )
                            void control.rehearse(rehearseTarget);
                        }}
                      >
                        {text.rehearse}
                      </Button>
                    </span>
                  </Tooltip>
                )}
                <Tooltip
                  id={
                    launchBlocked ? `${help}-launch-${profile.id}` : undefined
                  }
                  label={launchBlocked ? text.launchUnavailable : text.launch}
                >
                  <span>
                    <Button
                      variant="primary"
                      className="v-launcher-launch"
                      focusableWhenDisabled={launchBlocked}
                      aria-describedby={
                        launchBlocked
                          ? `${help}-launch-${profile.id}`
                          : undefined
                      }
                      disabled={launchBlocked}
                      busy={pending}
                      onClick={() => onLaunch(profile)}
                    >
                      <Glyph name="play" size={15} />
                      {text.launch}
                      {profile.favorite && <kbd>{text.favoriteKey}</kbd>}
                    </Button>
                  </span>
                </Tooltip>
              </>
            )
          }
        />
        <h2 ref={headingRef} tabIndex={-1} className="v-sr-only">
          {text.title}
        </h2>
        {control && profile && (
          // Solo se lee en voz alta; a la vista basta con la ayuda del botón.
          <p
            id={`${help}-${showCancel ? "cancel" : "rehearse"}`}
            className="v-resident-live"
          >
            {showCancel
              ? cancelReason
                ? controlText[cancelReason]
                : controlText.cancelHelp
              : rehearseReason
                ? controlText[rehearseReason]
                : controlText.rehearseHelp}
          </p>
        )}
        {error && (
          <Callout
            tone="err"
            title={error}
            actions={
              <Button disabled={pending} onClick={onReload}>
                {text.reload}
              </Button>
            }
          />
        )}
        {view.protected && <Callout tone="warn" title={text.protected} />}
        {accepted && <Callout title={text.queued} />}
        {profile ? (
          <div className="v-launcher-split">
            <ProfileList
              view={view}
              current={profile.id}
              disabled={pending || view.running}
              launchDisabled={
                !!control?.busy || view.protected || pending || accepted
              }
              triggeredActions={onAction}
              onSelect={onSelect}
              onLaunch={onLaunch}
              onEdit={onEdit}
              onNew={onNew}
            />
            <section
              className="v-launcher-card"
              aria-label={
                profile.imported
                  ? `${profile.name}, ${text.importedOrigin}`
                  : profile.name
              }
            >
              <header data-tint={profileTint(profile.apps)}>
                <Watermark apps={profile.apps} />
                <strong>{profile.name}</strong>
                {cardActions}
                <Button
                  size="sm"
                  data-launcher-edit
                  disabled={
                    !onEdit ||
                    pending ||
                    view.running ||
                    view.protected ||
                    control?.busy
                  }
                  onClick={() => onEdit?.(profile.id)}
                >
                  {text.edit}
                </Button>
                <MenuButton
                  label={text.more(profile.name)}
                  variant="ghost"
                  size="sm"
                  align="end"
                  chevron={false}
                  disabled={pending || view.protected || view.running}
                  items={items.map((id) => ({
                    id,
                    label:
                      id === "favorite"
                        ? profile.favorite
                          ? actionText.unfavorite
                          : actionText.favorite
                        : id === "trigger"
                          ? view.lmuTrigger === profile.id
                            ? actionText.triggered
                            : actionText.trigger
                          : actionText[id],
                    checked:
                      id === "trigger" ? view.lmuTrigger === profile.id : false,
                    danger: id === "remove",
                    disabled:
                      id === "duplicate" && !canDuplicate(view, profile),
                    onSelect: () => onAction(profile, id),
                  }))}
                >
                  {text.moreSymbol}
                </MenuButton>
              </header>
              <div className="v-launcher-card-body">
                {(notice || missing.length > 0) && (
                  <div className="v-launcher-notice" role="status">
                    <Glyph name="triangle-alert" />
                    <p>{notice}</p>
                    {missing.length > 0 && onApplications && (
                      <Button size="sm" onClick={onApplications}>
                        {text.find}
                      </Button>
                    )}
                  </div>
                )}
                {/* Mientras abre, el estado ya va fila a fila. */}
                {knownResults?.outcome &&
                  knownResults.run !== skipped &&
                  results}
                {steps?.(
                  apps(profile).map(
                    (_, index) =>
                      knownResults?.steps.find((step) => step.index === index)
                        ?.state,
                  ),
                ) ?? (
                  <ol
                    className="v-launcher-chain"
                    aria-label={resultsText.steps}
                  >
                    {apps(profile).map((app, index) => {
                      const state = knownResults?.steps.find(
                        (step) => step.index === index,
                      )?.state;
                      return (
                        // biome-ignore lint/suspicious/noArrayIndexKey: Read-only indexed sequence; repeated apps are valid.
                        <li key={`${index}-${app.id}`}>
                          <AppMark app={app} small />
                          <strong>{app.name}</strong>
                          {state ? (
                            <small data-state={state}>
                              {resultsText.states[state]}
                            </small>
                          ) : !app.available ? (
                            <small data-state="failed">
                              {text.unavailable}
                            </small>
                          ) : null}
                        </li>
                      );
                    })}
                  </ol>
                )}
                {options}
                {/* Sin ningún lanzamiento no hay «última vez» que contar. */}
                {!knownResults &&
                  (control?.results.kind === "known" || control?.launched) &&
                  results}
              </div>
            </section>
          </div>
        ) : (
          <>
            <div>
              <Button
                variant="primary"
                disabled={!onNew || pending || view.protected}
                onClick={onNew}
              >
                {text.newProfile}
              </Button>
            </div>
            {(control?.results.kind === "known" || control?.launched) &&
              results}
          </>
        )}
      </Page>
    </div>
  );
}
