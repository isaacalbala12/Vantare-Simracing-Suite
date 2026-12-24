import { useRef } from "react";
import type {
  LauncherApp,
  ProfileStep,
} from "../../../contract/generated/contract";
import { profileLimits } from "../../../contract/generated/contract";
import type { ResidentStepState } from "../../../contract/generated/launcher_resident";
import { Glyph } from "../../assets/icons/Glyph";
import { launcherText as text } from "../../i18n/launcher";
import { resultsText } from "../../i18n/launcher-results";
import { IconButton } from "../Button";
import { MenuButton } from "../kit";
import { AppMark } from "./Profiles";

/** Los pasos en la propia ficha: orden, espera, quitar y añadir. */
export function StepList({
  steps,
  keys,
  apps,
  states,
  disabled,
  onMove,
  onDelay,
  onRemove,
  onAdd,
}: {
  steps: ProfileStep[];
  keys: string[];
  apps: LauncherApp[];
  /** Cómo quedó cada paso la última vez. */
  states: (ResidentStepState | undefined)[];
  disabled: boolean;
  onMove: (from: number, to: number) => void;
  onDelay: (index: number, seconds: number) => void;
  onRemove: (index: number) => void;
  onAdd: (appId: string) => void;
}) {
  const dragged = useRef<number>(undefined);
  return (
    <>
      <ol className="v-launcher-chain" aria-label={resultsText.steps}>
        {steps.map((step, index) => {
          const app = apps.find((item) => item.id === step.appId) ?? {
            id: step.appId,
            name: resultsText.missingApp,
            available: false,
          };
          const state = states[index];
          return (
            <li
              key={keys[index]}
              onDragOver={(event) => event.preventDefault()}
              onDrop={(event) => {
                event.preventDefault();
                if (!disabled && dragged.current !== undefined)
                  onMove(dragged.current, index);
                dragged.current = undefined;
              }}
            >
              <span
                className="v-launcher-grip"
                aria-hidden="true"
                draggable={!disabled}
                onDragStart={() => {
                  dragged.current = index;
                }}
              >
                ⠿
              </span>
              <AppMark app={app} small />
              <strong>{app.name}</strong>
              {state ? (
                <small data-state={state}>{resultsText.states[state]}</small>
              ) : !app.available ? (
                <small data-state="failed">{text.unavailable}</small>
              ) : null}
              <span className="v-launcher-wait">
                <span aria-hidden="true">{text.wait}</span>
                <input
                  className="v-input"
                  type="number"
                  aria-label={text.delayOf(app.name)}
                  min={0}
                  max={profileLimits.delay}
                  disabled={disabled}
                  value={step.delaySeconds}
                  onChange={(event) => {
                    const value = Number(event.currentTarget.value);
                    if (
                      Number.isInteger(value) &&
                      value >= 0 &&
                      value <= profileLimits.delay
                    )
                      onDelay(index, value);
                  }}
                />
                <span aria-hidden="true">{text.secondsUnit}</span>
              </span>
              <IconButton
                variant="ghost"
                label={text.moveUp(app.name)}
                disabled={disabled || index === 0}
                onClick={() => onMove(index, index - 1)}
              >
                <span className="v-profile-step-up">
                  <Glyph name="chevron-down" size={15} />
                </span>
              </IconButton>
              <IconButton
                variant="ghost"
                label={text.moveDown(app.name)}
                disabled={disabled || index === steps.length - 1}
                onClick={() => onMove(index, index + 1)}
              >
                <Glyph name="chevron-down" size={15} />
              </IconButton>
              <IconButton
                variant="ghost"
                label={text.removeStep(app.name)}
                disabled={disabled}
                onClick={() => onRemove(index)}
              >
                <Glyph name="x" size={15} />
              </IconButton>
            </li>
          );
        })}
      </ol>
      <div className="v-launcher-add">
        <MenuButton
          label={text.addApp}
          variant="ghost"
          size="sm"
          disabled={disabled || steps.length >= profileLimits.steps}
          items={apps.map((app) => ({
            id: app.id,
            label: app.name,
            disabled: !app.available,
            onSelect: () => onAdd(app.id),
          }))}
        >
          <Glyph name="plus" size={14} />
          {text.addApp}
        </MenuButton>
      </div>
    </>
  );
}
