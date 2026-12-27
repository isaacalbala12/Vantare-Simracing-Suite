import { useId } from "react";
import type { AnalysisLap } from "../../../contract/generated/analysis";
import type {
  AnalysisController,
  AnalysisSnapshot,
} from "../../app/AnalysisController";
import { comparable } from "../../app/analysis-comparison";
import { comparisonText as t } from "../../i18n/comparison.es";
import { Button } from "../Button";

/** Los botones A y B de una vuelta. */
export function LapChoices({
  lap,
  state,
  controller,
}: {
  lap: AnalysisLap;
  state: AnalysisSnapshot;
  controller?: AnalysisController;
}) {
  const id = useId();
  const disabled = !comparable(lap);
  return (
    <span className="h-an-choices">
      {(["a", "b"] as const).map((side) => (
        <Button
          key={side}
          size="sm"
          className={`h-an-choice v-an-series-${side}`}
          aria-label={t.select(t[side], lap.lap)}
          aria-pressed={state.pair?.[side] === lap.index}
          focusableWhenDisabled
          aria-disabled={disabled}
          aria-describedby={disabled ? id : undefined}
          onClick={() => controller?.select(side, lap.index)}
        >
          {t[side]}
        </Button>
      ))}
      {disabled && (
        <span id={id} className="v-sr-only">
          {t.unavailable}
        </span>
      )}
    </span>
  );
}
