import { useEffect } from "react";
import { useStudio } from "../../screens/studio/state";
import { widgetName } from "./Widgets";

/**
 * Quitar un widget se hace al momento: tiene vuelta atrás, así que no se
 * pregunta. El aviso de «Quitado» ofrece «Deshacer».
 */
export function RemoveWidget() {
  const state = useStudio(),
    view = state.view;
  // biome-ignore lint/correctness/useExhaustiveDependencies: cada petición se atiende una sola vez.
  useEffect(() => {
    if (!state.removing) return;
    state.setRemoving(null);
    const item = view?.instances.find((item) => item.id === state.removing);
    if (
      state.pending ||
      !view ||
      !item ||
      view.state !== "ready" ||
      view.plan === "unverified" ||
      item.locked
    )
      return;
    const name = widgetName(item, view);
    const cards = Array.from(
      document.querySelectorAll<HTMLElement>(
        ".v-studio-grid [data-widget], .v-studio-list [data-widget]",
      ),
    );
    state.focusAfter.current = {
      id: item.id,
      index: Math.max(
        0,
        cards.findIndex((card) => card.dataset.widget === item.id),
      ),
    };
    void state
      .execute({
        method: "studio.remove",
        id: item.id,
        baseRevision: view.revision,
      })
      .then((value) => {
        if (value) {
          state.setSelected((current) =>
            current === item.id ? null : current,
          );
          state.setNotice({
            kind: "removed",
            name,
            revision: value.revision,
          });
        } else state.focusAfter.current = undefined;
      });
  }, [state.removing]);
  return null;
}
