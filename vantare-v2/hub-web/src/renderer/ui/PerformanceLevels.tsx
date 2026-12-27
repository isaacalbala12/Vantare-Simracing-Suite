import { Radio } from "@base-ui/react/radio";
import { RadioGroup } from "@base-ui/react/radio-group";
import {
  type PerformanceLevel,
  performanceLevels,
  tableHz,
  widgetHz,
} from "../../contract/generated/contract";
import { t } from "../i18n/es";
import { performanceText as text } from "../i18n/performance.es";

import "./performance.css";

export function PerformanceLevels({
  value,
  disabled,
  pending,
  studioLock,
  onChange,
  onStudio,
  variant = "settings",
  automatic = false,
}: {
  value: PerformanceLevel;
  variant?: "settings" | "onboarding";
  automatic?: boolean;
  disabled: boolean;
  pending: boolean;
  studioLock?: string;

  onChange: (value: PerformanceLevel) => void;
  onStudio: () => void;
}) {
  return (
    <RadioGroup
      className={
        variant === "onboarding"
          ? "v-performance-levels v-ob-performance-levels"
          : "v-performance-levels"
      }
      aria-label={t("track.level")}
      value={variant === "onboarding" && automatic ? "" : value}
      disabled={disabled}
      aria-busy={pending || undefined}
      aria-disabled={disabled || pending || undefined}
      onValueChange={(next) => {
        const level = performanceLevels.find((level) => level === next);

        if (!pending && level) onChange(level);
      }}
    >
      {variant !== "onboarding" && (
        <div className="v-performance-level v-performance-auto">
          <strong>{t("track.automatic")}</strong>
          <small>{text.automaticHelp}</small>
        </div>
      )}
      {performanceLevels.map((level, index) => {
        const cadence = `${widgetHz[index] === 0 ? text.everyPhoto : `${text.upTo} ${widgetHz[index]} Hz`}, ${text.tablesAt} ${tableHz[index]} Hz`;

        return (
          <Radio.Root
            className="v-performance-level v-choice-key"
            key={level}
            value={level}
            aria-label={t(`track.${level}`)}
            aria-description={cadence}
          >
            <span className="v-performance-level-title">
              <strong>{t(`track.${level}`)}</strong>
              <span>{index + 1}</span>
            </span>
            <small className="v-performance-cadence">{cadence}</small>
            <span className="v-performance-meter" aria-hidden="true">
              {performanceLevels.map((segment, position) => (
                <i
                  key={segment}
                  data-filled={
                    position < performanceLevels.length - index || undefined
                  }
                />
              ))}
            </span>
          </Radio.Root>
        );
      })}
      {variant !== "onboarding" && (
        <button
          type="button"
          className="v-performance-level v-performance-custom v-choice-key"
          disabled={Boolean(studioLock)}
          aria-description={studioLock}
          onClick={onStudio}
        >
          <strong>
            {t("track.custom")}
            <span className="v-a11y-separator">{","}</span>
          </strong>{" "}
          <small>{text.customHelp}</small>
        </button>
      )}
    </RadioGroup>
  );
}
