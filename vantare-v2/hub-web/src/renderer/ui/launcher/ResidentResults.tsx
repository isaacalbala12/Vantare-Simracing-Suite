import { useId } from "react";
import type {
  LauncherView,
  ResidentRetryScope,
  ResidentRetryTarget,
} from "../../../contract/generated/contract";
import { controlText } from "../../i18n/launcher-control";
import { resultsText as text } from "../../i18n/launcher-results";
import type { ResidentControlController } from "../../screens/launcher/resident-control";
import { Button } from "../Button";
import "./results.css";

export function ResidentResults({
  control,
  view,
  profileId,
  failedName,
  onSkip,
  stopped = false,
}: {
  control: ResidentControlController;
  view: LauncherView;
  profileId?: string;
  /** El programa que no se abrió; con él, hay salida: reintentar o seguir. */
  failedName?: string;
  onSkip?: () => void;
  /** El lanzamiento se paró: solo se puede cerrar el aviso. */
  stopped?: boolean;
}) {
  const help = useId();
  const results = control.results;
  const value = results.kind === "known" ? results.value : undefined;
  const profile =
    value && view.revision === value.revision && !view.protected
      ? view.profiles.find((item) => item.id === value.profile)
      : undefined;
  const snapshot =
    value?.outcome && control.scope
      ? {
          instance: control.scope.instance,
          accountGeneration: value.accountGeneration,
          run: value.run,
          profile: value.profile,
          revision: value.revision,
        }
      : undefined;
  const actions = (["failed", "all"] as const).map(
    (scope: ResidentRetryScope) => {
      const target: ResidentRetryTarget | undefined = snapshot
        ? { ...snapshot, scope }
        : undefined;
      const reason = target
        ? control.reason({ kind: "retry", target })
        : undefined;
      const description = reason
        ? controlText[reason]
        : !target
          ? text.unavailable
          : scope === "all"
            ? text.sameSteps
            : text.failedSteps;
      return { scope, target, reason, description };
    },
  );
  const sharedHelp = actions[0].description === actions[1].description;
  const Heading = view.profiles.length ? "h3" : "h2";
  return (
    <section
      className="v-launcher-run-results"
      data-failed={failedName ? true : undefined}
      aria-labelledby={`${help}-title`}
    >
      <Heading id={`${help}-title`}>
        {failedName ? text.notOpened(failedName) : text.title}
      </Heading>
      {value ? (
        <>
          {!failedName && (
            <p>
              {text.summary(
                text[value.mode],
                value.outcome ? text[value.outcome.kind] : text.running,
              )}
            </p>
          )}
          {!profile && <p>{text.stale}</p>}
          {(!profile || value.profile !== profileId) && (
            <ol className="v-launcher-result-steps">
              {value.steps.map((step) => {
                const app =
                  profile &&
                  view.apps.find((app) => app.id === profile.apps[step.index]);
                return (
                  <li key={step.index} data-state={step.state}>
                    <span>
                      {app
                        ? `${step.index + 1}. ${app.name}`
                        : text.step(step.index)}
                    </span>
                    <strong>{text.states[step.state]}</strong>
                  </li>
                );
              })}
            </ol>
          )}
        </>
      ) : (
        <p>
          {results.kind === "unsupported" ? text.unsupported : text.unknown}
        </p>
      )}
      <div className="v-launcher-retry-actions">
        {actions.map(({ scope, target, reason, description }) => (
          <Button
            size="sm"
            key={scope}
            title={description}
            aria-disabled={!target || !!reason}
            aria-describedby={`${help}-${sharedHelp ? "failed" : scope}`}
            onClick={() => {
              if (target && !reason) void control.retry(target);
            }}
          >
            {scope === "failed"
              ? controlText.retryFailed
              : controlText.retryAll}
          </Button>
        ))}
        {onSkip && (
          <Button size="sm" variant="ghost" onClick={onSkip}>
            {stopped ? text.close : text.skip}
          </Button>
        )}
      </div>
      {actions
        .filter(({ scope }) => !sharedHelp || scope === "failed")
        .map(({ scope, description }) => (
          <p key={scope} className="v-resident-live" id={`${help}-${scope}`}>
            {description}
          </p>
        ))}
    </section>
  );
}
