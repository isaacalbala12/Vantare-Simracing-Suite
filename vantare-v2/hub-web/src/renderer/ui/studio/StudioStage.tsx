import { Stage } from "./Stage";
import type { ReturnTypeOfStudioFocus } from "./StudioFocus";
import { widgetName } from "./Widgets";

export function StudioStage({ model }: { model: ReturnTypeOfStudioFocus }) {
  const { state, selected } = model;
  const view = state.view;
  if (!selected || !view) return null;
  return (
    <Stage
      view={view}
      item={selected}
      name={widgetName(selected, view)}
      blocked={model.blocked}
      pending={state.pending}
      onShow={() => model.toggle(selected.id)}
    />
  );
}
