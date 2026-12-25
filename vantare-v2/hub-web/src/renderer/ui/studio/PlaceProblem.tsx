import { placeText as t } from "../../i18n/studio-place";
import { dismissPlaceProblem, usePlace } from "../../screens/studio/place";
import { Button } from "../Button";
import { Callout } from "../Data";

/** Por qué no se abrió o se cerró sola la ventana de colocar. */
export function PlaceProblem() {
  const { problem } = usePlace();
  if (!problem) return null;
  return (
    <div role="alert">
      <Callout
        title={t.problems[problem]}
        actions={
          <Button size="sm" variant="ghost" onClick={dismissPlaceProblem}>
            {t.dismiss}
          </Button>
        }
      />
    </div>
  );
}
