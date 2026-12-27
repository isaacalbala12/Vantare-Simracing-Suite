import {
  draftKey,
  type EditorSnapshot,
  snapshot,
} from "../screens/launcher/editor-state";
import { useDrafts } from "./drafts";
import { useHost } from "./Host";
import { useUi } from "./UiState";

/** Abre el Lanzador con un perfil nuevo; si había uno a medias, vuelve a ese. */
export function useNewProfile() {
  const { client } = useHost();
  const drafts = useDrafts();
  const navigate = useUi((state) => state.navigate);
  return async () => {
    if (client && !drafts.get<EditorSnapshot>(draftKey)) {
      const epoch = drafts.epoch();
      try {
        const reply = await client.request({
          method: "launcher.profile.get",
          id: null,
        });
        if (
          reply.method === "launcher.profile.get" &&
          epoch === drafts.epoch() &&
          !drafts.get<EditorSnapshot>(draftKey)
        )
          drafts.set(draftKey, snapshot(reply.value, true));
      } catch {
        // El Lanzador se abre igual y allí se ve qué pasa.
      }
    }
    navigate("launcher");
  };
}
