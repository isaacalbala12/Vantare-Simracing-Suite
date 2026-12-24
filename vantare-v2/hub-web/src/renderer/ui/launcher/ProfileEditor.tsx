import { type ReactNode, useId, useRef } from "react";
import type {
  LauncherApp,
  ProfileDraft,
  ProfilePolicy,
} from "../../../contract/generated/contract";
import {
  profileCloses,
  profileFailures,
  profileLimits,
  profileRetries,
  profileRunning,
} from "../../../contract/generated/contract";
import { oneOf } from "../../../contract/validation-common";
import { Glyph } from "../../assets/icons/Glyph";
import { profileText as text } from "../../i18n/profile-editor";
import { Button, IconButton } from "../Button";
import { Callout } from "../Data";
import { Checkbox, Input, Select, Switch, Textarea } from "../Forms";
import { Page, PageHead } from "../kit";
import { WindowAlertDialog as BaseAlertDialog } from "../WindowDialog";
import "./lanzador.css";
export function ProfileEditorFields({
  draft,
  apps,
  rowKeys,
  pending,
  error,
  onChange,
  onMove,
  onRemove,
  onAdd,
  onSave,
  onCancel,
  onRetry,
  canRetry = true,
  focusName = false,
  onDiscard,
  onReorder,
  aside,
  resident,
  registration,
}: {
  draft: ProfileDraft;
  apps: LauncherApp[];
  rowKeys: string[];
  pending: boolean;
  error?: string;
  onChange: (patch: Partial<ProfileDraft>) => void;
  onMove: (index: number, direction: -1 | 1) => void;
  onRemove: (index: number) => void;
  onAdd: () => void;
  onSave: () => void;
  onCancel: () => void;
  onRetry: () => void;
  canRetry?: boolean;
  focusName?: boolean;
  onDiscard: () => void;
  onReorder: (from: number, to: number) => void;
  /** La lista de perfiles, que sigue a la vista mientras se edita. */
  aside?: ReactNode;
  resident: boolean;
  registration?: string;
}) {
  const dragged = useRef<number>(undefined);
  function delay(index: number, value: number) {
    if (!Number.isInteger(value) || value < 0 || value > profileLimits.delay)
      return;
    onChange({
      steps: draft.steps.map((step, i) =>
        i === index ? { ...step, delaySeconds: value } : step,
      ),
    });
  }
  const running = { ask: text.ask, reuse: text.reuse, restart: text.restart };
  const failure = { ask: text.ask, stop: text.stop, continue: text.keepGoing };
  const close = {
    ask: text.ask,
    leave: text.leave,
    closeStarted: text.closeStarted,
  };
  const retry = {
    ask: text.ask,
    failed: text.failedSteps,
    all: text.wholeChain,
  };
  const onPolicy = (patch: Partial<ProfilePolicy>) =>
    onChange({ policy: { ...draft.policy, ...patch } });
  return (
    <Page>
      <PageHead
        title={text.title}
        detail={text.help}
        actions={
          <>
            <Button variant="ghost" disabled={pending} onClick={onCancel}>
              {text.cancel}
            </Button>
            <Button variant="primary" busy={pending} onClick={onSave}>
              {text.save}
            </Button>
          </>
        }
      />
      {error && (
        <Callout
          tone="err"
          title={error}
          actions={
            <div className="v-launcher-actions">
              {canRetry && (
                <Button disabled={pending} onClick={onRetry}>
                  {text.retry}
                </Button>
              )}
              <Button variant="ghost" disabled={pending} onClick={onDiscard}>
                {text.discard}
              </Button>
            </div>
          }
        />
      )}
      <div className={aside ? "v-launcher-split" : "v-launcher-single"}>
        {aside}
        <section
          className="v-launcher-card v-profile-editor"
          aria-label={text.title}
          aria-busy={pending}
        >
          <div className="v-launcher-card-body v-profile-form">
            <div className="v-profile-names">
              <Input
                label={text.name}
                autoFocus={focusName}
                value={draft.name}
                maxLength={profileLimits.name}
                disabled={pending}
                onChange={(event) =>
                  onChange({ name: event.currentTarget.value })
                }
              />
              <Input
                label={text.description}
                value={draft.description}
                maxLength={profileLimits.description}
                disabled={pending}
                onChange={(event) =>
                  onChange({ description: event.currentTarget.value })
                }
              />
              <Switch
                label={text.favorite}
                checked={draft.favorite}
                disabled={pending}
                onCheckedChange={(favorite) => onChange({ favorite })}
              />
            </div>
            {draft.advanced && (
              <Textarea
                label={text.notes}
                value={draft.notes}
                maxLength={profileLimits.notes}
                disabled={pending}
                onChange={(event) =>
                  onChange({ notes: event.currentTarget.value })
                }
              />
            )}
            <div className="v-profile-step-heading">
              <h2>{text.steps}</h2>
              <Button
                variant="ghost"
                aria-label={text.mode}
                aria-pressed={draft.advanced}
                disabled={pending}
                onClick={() => onChange({ advanced: !draft.advanced })}
              >
                {draft.advanced ? text.basic : text.advanced}
              </Button>
            </div>
            <div className="v-profile-step-list">
              {draft.steps.map((step, index) => (
                <fieldset
                  key={rowKeys[index]}
                  disabled={pending}
                  className="v-profile-step"
                  draggable={!pending}
                  onDragStart={() => {
                    dragged.current = index;
                  }}
                  onDragOver={(event) => event.preventDefault()}
                  onDrop={(event) => {
                    event.preventDefault();
                    if (dragged.current !== undefined)
                      onReorder(dragged.current, index);
                    dragged.current = undefined;
                  }}
                >
                  <legend className="v-sr-only">{text.step(index)}</legend>
                  <span className="v-profile-step-number" aria-hidden="true">
                    {index + 1}
                  </span>
                  <Select
                    label={text.stepApp}
                    hideLabel
                    value={step.appId}
                    disabled={pending}
                    options={apps.map((app) => ({
                      value: app.id,
                      label: app.name,
                      disabled: !app.available,
                    }))}
                    onChange={(appId) =>
                      onChange({
                        steps: draft.steps.map((step, i) =>
                          i === index ? { ...step, appId } : step,
                        ),
                      })
                    }
                  />
                  <span className="v-profile-step-wait">
                    <span aria-hidden="true">{text.wait}</span>
                    <Input
                      label={text.stepDelay}
                      type="number"
                      min={0}
                      max={profileLimits.delay}
                      value={step.delaySeconds}
                      onChange={(event) =>
                        delay(index, Number(event.currentTarget.value))
                      }
                    />
                    <span aria-hidden="true">{text.secondsUnit}</span>
                  </span>
                  <IconButton
                    variant="ghost"
                    label={text.up}
                    disabled={pending || index === 0}
                    onClick={() => onMove(index, -1)}
                  >
                    <span className="v-profile-step-up">
                      <Glyph name="chevron-down" size={15} />
                    </span>
                  </IconButton>
                  <IconButton
                    variant="ghost"
                    label={text.down}
                    disabled={pending || index === draft.steps.length - 1}
                    onClick={() => onMove(index, 1)}
                  >
                    <Glyph name="chevron-down" size={15} />
                  </IconButton>
                  <IconButton
                    variant="ghost"
                    label={text.remove}
                    disabled={pending}
                    onClick={() => onRemove(index)}
                  >
                    <Glyph name="x" size={15} />
                  </IconButton>
                  {draft.advanced && (
                    <p className="v-muted">
                      {step.hasCustomArguments
                        ? text.customArguments
                        : text.defaultArguments}
                    </p>
                  )}
                </fieldset>
              ))}
            </div>
            <Button
              variant="ghost"
              disabled={pending || draft.steps.length >= profileLimits.steps}
              onClick={onAdd}
            >
              {text.addStep}
            </Button>
            <h2>{text.behavior}</h2>
            <div className="v-profile-behavior">
              <Input
                label={text.hotkey}
                value={draft.hotkey}
                maxLength={profileLimits.hotkey}
                disabled={pending}
                onChange={(event) =>
                  onChange({ hotkey: event.currentTarget.value })
                }
              />
              <Checkbox
                label={text.startup}
                checked={draft.startup}
                disabled={pending}
                onCheckedChange={(startup) =>
                  onChange({ startup: startup === true })
                }
              />
              <Select
                label={text.failure}
                value={draft.policy.failure}
                options={profileFailures.map((value) => ({
                  value,
                  label: failure[value],
                }))}
                disabled={pending}
                onChange={(value) => {
                  if (oneOf(value, profileFailures))
                    onPolicy({ failure: value });
                }}
              />
              <Select
                label={text.running}
                value={draft.policy.alreadyRunning}
                options={profileRunning.map((value) => ({
                  value,
                  label: running[value],
                }))}
                disabled={pending}
                onChange={(value) => {
                  if (oneOf(value, profileRunning))
                    onPolicy({ alreadyRunning: value });
                }}
              />
              <Select
                label={text.cancelPolicy}
                value={draft.policy.cancel}
                options={profileCloses.map((value) => ({
                  value,
                  label: close[value],
                }))}
                disabled={pending}
                onChange={(value) => {
                  if (oneOf(value, profileCloses)) onPolicy({ cancel: value });
                }}
              />
              <Select
                label={text.exitPolicy}
                value={draft.policy.exit}
                options={profileCloses.map((value) => ({
                  value,
                  label: close[value],
                }))}
                disabled={pending}
                onChange={(value) => {
                  if (oneOf(value, profileCloses)) onPolicy({ exit: value });
                }}
              />
              <Select
                label={text.retryPolicy}
                value={draft.policy.retry}
                options={profileRetries.map((value) => ({
                  value,
                  label: retry[value],
                }))}
                disabled={pending}
                onChange={(value) => {
                  if (oneOf(value, profileRetries)) onPolicy({ retry: value });
                }}
              />
              <Input
                label={text.retries}
                description={text.retriesHelp}
                type="number"
                min={0}
                max={profileLimits.retries}
                value={draft.policy.retries}
                disabled={pending}
                onChange={(event) => {
                  const retries = Number(event.currentTarget.value);
                  if (
                    Number.isInteger(retries) &&
                    retries >= 0 &&
                    retries <= profileLimits.retries
                  )
                    onPolicy({ retries });
                }}
              />
              <Input
                label={text.firstDelay}
                type="number"
                min={0}
                max={profileLimits.delay}
                value={draft.policy.firstStepDelay}
                disabled={pending}
                onChange={(event) => {
                  const firstStepDelay = Number(event.currentTarget.value);
                  if (
                    Number.isInteger(firstStepDelay) &&
                    firstStepDelay >= 0 &&
                    firstStepDelay <= profileLimits.delay
                  )
                    onPolicy({ firstStepDelay });
                }}
              />
              {(registration || !resident) && (
                <p className="v-muted">{registration ?? text.noResident}</p>
              )}
            </div>
          </div>
        </section>
      </div>
    </Page>
  );
}

export function ArgumentLossDialog({
  count,
  changedRevision = false,
  onCancel,
  onConfirm,
}: {
  count: number;
  changedRevision?: boolean;
  onCancel: () => void;
  onConfirm: () => void;
}) {
  return (
    <BaseAlertDialog.Root
      open={count > 0}
      onOpenChange={(open) => {
        if (!open) onCancel();
      }}
    >
      <BaseAlertDialog.Portal>
        <BaseAlertDialog.Backdrop className="v-backdrop" />
        <BaseAlertDialog.Popup className="v-dialog">
          <BaseAlertDialog.Title>
            {text.argumentLossTitle}
          </BaseAlertDialog.Title>
          <BaseAlertDialog.Description>
            {changedRevision
              ? text.argumentLossRevision(count)
              : text.argumentLoss(count)}
          </BaseAlertDialog.Description>
          <div className="v-launcher-actions">
            <Button onClick={onCancel}>{text.cancel}</Button>
            <Button variant="danger" onClick={onConfirm}>
              {text.confirmArgumentLoss}
            </Button>
          </div>
        </BaseAlertDialog.Popup>
      </BaseAlertDialog.Portal>
    </BaseAlertDialog.Root>
  );
}

export function DiscardProfileDialog({
  open,
  onCancel,
  onConfirm,
}: {
  open: boolean;
  onCancel: () => void;
  onConfirm: () => void;
}) {
  return (
    <BaseAlertDialog.Root
      open={open}
      onOpenChange={(value) => {
        if (!value) onCancel();
      }}
    >
      <BaseAlertDialog.Portal>
        <BaseAlertDialog.Backdrop className="v-backdrop" />
        <BaseAlertDialog.Popup
          className="v-dialog"
          finalFocus={() =>
            document.querySelector<HTMLElement>(".v-profile-editor .v-input") ??
            document.querySelector<HTMLElement>("[data-launcher-edit]") ??
            document.querySelector<HTMLElement>(
              ".v-section-tab[aria-selected='true']",
            ) ??
            false
          }
        >
          <BaseAlertDialog.Title>{text.discardTitle}</BaseAlertDialog.Title>
          <BaseAlertDialog.Description>
            {text.discardMessage}
          </BaseAlertDialog.Description>
          <div className="v-launcher-actions">
            <Button onClick={onCancel}>{text.keepEditing}</Button>
            <Button variant="danger" onClick={onConfirm}>
              {text.confirmDiscard}
            </Button>
          </div>
        </BaseAlertDialog.Popup>
      </BaseAlertDialog.Portal>
    </BaseAlertDialog.Root>
  );
}
