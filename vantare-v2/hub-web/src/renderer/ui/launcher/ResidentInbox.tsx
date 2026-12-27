import { useEffect, useId, useLayoutEffect, useRef, useState } from "react";
import type { ResidentView } from "../../../contract/generated/contract";
import { residentText as t } from "../../i18n/launcher-resident";
import { residentReviewText } from "../../i18n/launcher-review";
import type { ResidentAnswerController } from "../../screens/launcher/resident-answer";
import {
  answerScope,
  sameAnswerScope,
} from "../../screens/launcher/resident-answer-model";
import type { ResidentReviewPanel } from "../../screens/launcher/resident-review";
import { Button } from "../Button";
import { Callout } from "../Data";
import { Tooltip } from "../Layers";
import { WindowDialog as Dialog } from "../WindowDialog";
import { ResidentReview } from "./ResidentReview";
import "./resident.css";
export function ResidentInbox({
  view,
  answer,
  review,
}: {
  view?: ResidentView;
  answer?: ResidentAnswerController;
  review?: ResidentReviewPanel;
}) {
  const explanation = useId();
  const popup = useRef<HTMLDivElement>(null);
  const reopen = useRef<HTMLButtonElement>(null);
  const reviewButton = useRef<HTMLButtonElement>(null);
  const priorReview = useRef<
    { identity: string; state: ResidentReviewPanel["state"] } | undefined
  >(undefined);
  const [dismissed, setDismissed] = useState<string>();
  const rendered = answerScope(view);
  const [retained, setRetained] = useState<
    | {
        scope: NonNullable<ReturnType<typeof answerScope>>;
        decision: NonNullable<ResidentView["decision"]>;
      }
    | undefined
  >(undefined);
  const attempt = answer?.attempt;
  useEffect(() => {
    setRetained((previous) => {
      if (!view?.decision) return attempt ? previous : undefined;
      const scope = answerScope(view);
      if (!scope) return undefined;
      return previous?.decision === view.decision &&
        sameAnswerScope(previous.scope, scope)
        ? previous
        : { scope, decision: view.decision };
    });
  }, [view, attempt]);
  const matches =
    !!attempt &&
    (view?.decision
      ? !!rendered && sameAnswerScope(rendered, attempt.target)
      : !!retained &&
        sameAnswerScope(retained.scope, attempt.target) &&
        (!view?.execution ||
          view.execution.instance === attempt.target.instance));
  const decision =
    review?.question ?? view?.decision ?? (matches ? retained?.decision : null);
  const phase = matches ? attempt?.phase : undefined;
  const status = phase
    ? phase.kind === "finished"
      ? t.answerState[
          phase.outcome.kind === "completed"
            ? "finished"
            : phase.outcome.kind === "failed"
              ? "failed"
              : "cancelled"
        ]
      : phase.kind === "rejected"
        ? `${t.answerState.rejected} ${t.rejection[phase.reason]}`
        : t.answerState[phase.kind]
    : undefined;
  const panelScope =
    review?.scope ?? rendered ?? (matches ? retained?.scope : undefined);
  const identity = panelScope
    ? `${panelScope.instance}:${panelScope.accountGeneration}:${panelScope.run}:${panelScope.decision}:${panelScope.revision}`
    : `${view?.execution?.instance ?? "legacy"}:${decision?.id ?? ""}`;
  useEffect(() => {
    if (!decision) setDismissed(undefined);
  }, [decision]);
  useEffect(() => {
    if (phase && document.activeElement === document.body)
      popup.current?.focus();
  }, [phase]);
  const open = !!decision && dismissed !== identity;
  const reviewState = review?.state;
  useLayoutEffect(() => {
    const prior = priorReview.current;
    priorReview.current = reviewState
      ? { identity, state: reviewState }
      : undefined;
    if (
      !prior ||
      prior.identity !== identity ||
      prior.state === reviewState ||
      reviewState === undefined ||
      reviewState === "question" ||
      reviewState === "reviewing" ||
      reviewState === "too-long" ||
      // Sin botón «Revisar» que enfocar, como en «too-long».
      reviewState === "blocked-lookalike" ||
      reviewState === "blocked-unusual-path"
    )
      return;
    if (!open) reopen.current?.focus();
    else if (
      reviewState === "trusted" ||
      reviewState === "declined" ||
      reviewState === "unconfirmed"
    )
      popup.current?.focus();
    else reviewButton.current?.focus();
  }, [identity, reviewState, open]);
  const liveReview = reviewState && residentReviewText.live[reviewState];
  // Keep the existing Callout live region mounted even when its visual summary
  // is clipped. This avoids a second, competing status region when closed.
  const announcement = (
    <section
      aria-label={t.answerStatusLabel}
      className={`v-resident-announcement${open || !decision ? " v-resident-live" : ""}`}
    >
      <Callout
        tone="warn"
        title={
          liveReview ||
          (reviewState === "reviewing"
            ? ""
            : (status ?? (decision && !open ? t.pending : "")))
        }
        actions={
          decision && !open ? (
            <Button ref={reopen} onClick={() => setDismissed(undefined)}>
              {t.open}
            </Button>
          ) : undefined
        }
      />
    </section>
  );
  if (!decision)
    return (
      <>
        {announcement}
        {view?.error ? <Callout tone="err" title={t.failed} /> : null}
      </>
    );
  return (
    <>
      {announcement}
      <Dialog.Root
        scope="notice"
        modal={false}
        open={open}
        onOpenChange={(value, change) => {
          // Enter o Espacio en un botón de la página llegan como un clic sin
          // ratón: no es pulsar fuera, y cerrarse aquí le quitaba el foco.
          if (
            !value &&
            change.reason === "outside-press" &&
            change.event instanceof MouseEvent &&
            change.event.detail === 0
          ) {
            change.cancel();
            return;
          }
          if (!value) setDismissed(identity);
        }}
      >
        <Dialog.Portal>
          <Dialog.Popup
            ref={popup}
            tabIndex={-1}
            finalFocus={() => reopen.current ?? false}
            className="v-launcher-resident-drawer"
          >
            <header>
              <Dialog.Title>{t.title}</Dialog.Title>
              <Dialog.Close aria-label={t.close}>{t.closeSymbol}</Dialog.Close>
            </header>
            <div className="v-launcher-resident-body">
              {review ? (
                <ResidentReview
                  review={review}
                  answer={answer}
                  button={reviewButton}
                  status={status}
                />
              ) : (
                <>
                  <Dialog.Description>
                    {t.question[decision.kind]}
                  </Dialog.Description>
                  <p id={explanation}>{answer ? t.answerHelp : t.readOnly}</p>
                  {status && <p id={`${explanation}-status`}>{status}</p>}
                  {view?.decision?.actions.map((action) => {
                    const reason =
                      action.id === "trust" && answer
                        ? t.trustUnavailable
                        : answer
                          ? t.answerUnavailable
                          : t.readOnly;
                    const enabled = answer?.available(action.id) ?? false;
                    return (
                      <Tooltip
                        key={action.id}
                        id={
                          enabled
                            ? undefined
                            : `${explanation}-${action.id}-tooltip`
                        }
                        label={enabled ? action.label : reason}
                      >
                        <span>
                          <Button
                            disabled={!answer}
                            focusableWhenDisabled={!enabled}
                            aria-disabled={!enabled}
                            aria-describedby={
                              enabled
                                ? undefined
                                : [
                                    !answer
                                      ? explanation
                                      : phase && action.id !== "trust"
                                        ? `${explanation}-status`
                                        : `${explanation}-${action.id}`,
                                    `${explanation}-${action.id}-tooltip`,
                                  ].join(" ")
                            }
                            onClick={() => {
                              if (enabled && rendered)
                                void answer?.answer(action.id, rendered);
                            }}
                          >
                            {action.label}
                          </Button>
                          {answer &&
                            !enabled &&
                            (!phase || action.id === "trust") && (
                              <p id={`${explanation}-${action.id}`}>{reason}</p>
                            )}
                        </span>
                      </Tooltip>
                    );
                  })}
                </>
              )}
            </div>
          </Dialog.Popup>
        </Dialog.Portal>
      </Dialog.Root>
    </>
  );
}
