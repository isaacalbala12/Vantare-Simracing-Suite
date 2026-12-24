import { useId } from "react";
import type {
  LauncherView,
  ProfileOption,
} from "../../../contract/generated/contract";
import {
  launcherFirstDelays,
  profileFailures,
  profileLimits,
  profileRunning,
} from "../../../contract/generated/contract";
import { oneOf } from "../../../contract/validation-common";
import { launcherText as text } from "../../i18n/launcher";
import { actionText } from "../../i18n/launcher-actions";
import { Select, Switch } from "../Forms";
import "./lanzador.css";

function patch(
  field: ProfileOption["option"],
  raw: string,
): ProfileOption | undefined {
  switch (field) {
    case "alreadyRunning":
      return oneOf(raw, profileRunning)
        ? { option: field, value: raw }
        : undefined;
    case "failure":
      return oneOf(raw, profileFailures)
        ? { option: field, value: raw }
        : undefined;
    case "firstStepDelay": {
      const value = Number(raw);
      return launcherFirstDelays.some((delay) => delay === value)
        ? { option: field, value }
        : undefined;
    }
    case "retries": {
      const value = Number(raw);
      return Number.isInteger(value) &&
        value >= 0 &&
        value <= profileLimits.retries
        ? { option: field, value }
        : undefined;
    }
    case "startup":
      return raw === "true" || raw === "false"
        ? { option: field, value: raw === "true" }
        : undefined;
    default:
      return undefined;
  }
}
export function LauncherOptions({
  view,
  selected,
  onOption,
  pending = false,
  disabled = false,
}: {
  view: LauncherView;
  selected?: string;
  onOption?: (id: string, value: ProfileOption) => void;
  pending?: boolean;
  /** Con cambios sin guardar no se toca el perfil por otro lado. */
  disabled?: boolean;
}) {
  const reasonId = useId();
  const headingId = useId();
  const runningReadOnly = view.running && !view.protected;
  const profile =
    view.profiles.find((item) => item.id === selected) ??
    view.profiles.find((item) => item.favorite) ??
    view.profiles[0];
  const options = profile?.options;
  const delays: number[] = [...launcherFirstDelays];
  if (options && !delays.includes(options.firstStepDelay))
    delays.push(options.firstStepDelay);
  return (
    <>
      {options && (
        <section
          className="v-launcher-quick-options"
          aria-labelledby={headingId}
        >
          <header>
            <h2 id={headingId}>
              {view.running ? text.nextOptions : text.optionsTitle}
            </h2>
          </header>
          {runningReadOnly && (
            <p
              id={reasonId}
              role="status"
              className="v-launcher-options-readonly v-muted"
            >
              {text.runningOptionsReadOnly}
            </p>
          )}
          <div className="v-launcher-options">
            {[
              {
                field: "alreadyRunning" as const,
                label: text.alreadyRunning,
                value: options.alreadyRunning,
                choices: [
                  { value: "reuse", label: text.reuse },
                  { value: "restart", label: text.restart },
                  { value: "ask", label: text.ask },
                ],
              },
              {
                field: "firstStepDelay" as const,
                label: text.firstDelay,
                value: String(options.firstStepDelay),
                choices: delays.map((value) => ({
                  value: String(value),
                  label: text.seconds(value),
                })),
              },
              {
                field: "retries" as const,
                label: text.retries,
                value: String(options.retries),
                choices: Array.from(
                  { length: profileLimits.retries + 1 },
                  (_, value) => ({
                    value: String(value),
                    label: String(value),
                  }),
                ),
              },
              {
                field: "failure" as const,
                label: text.failure,
                value: options.failure,
                choices: [
                  { value: "continue", label: text.keepGoing },
                  { value: "stop", label: text.stop },
                  { value: "ask", label: text.ask },
                ],
              },
              {
                field: "startup" as const,
                label: text.startup,
                value: String(options.startup),
                choices: [
                  { value: "true", label: text.enabled },
                  { value: "false", label: text.disabled },
                ],
              },
            ].map((option) => (
              <div key={option.label}>
                <span>{option.label}</span>
                <Select
                  label={option.label}
                  hideLabel
                  options={option.choices}
                  value={option.value}
                  disabled={!onOption || view.protected || disabled}
                  pending={pending}
                  readOnly={runningReadOnly}
                  aria-describedby={runningReadOnly ? reasonId : undefined}
                  onChange={(raw) => {
                    if (
                      pending ||
                      view.protected ||
                      view.running ||
                      raw === option.value
                    )
                      return;
                    const value = patch(option.field, raw);
                    if (value && profile) onOption?.(profile.id, value);
                  }}
                />
              </div>
            ))}
          </div>
          <div className="v-launcher-quick">
            <Switch
              label={actionText.closeOnExit}
              checked={options.closeOnExit}
              disabled={!onOption || view.protected || disabled}
              pending={pending}
              readOnly={runningReadOnly}
              aria-describedby={runningReadOnly ? reasonId : undefined}
              onCheckedChange={(value) =>
                !pending &&
                !view.protected &&
                !view.running &&
                profile &&
                onOption?.(profile.id, { option: "closeOnExit", value })
              }
            />
          </div>
        </section>
      )}
    </>
  );
}
