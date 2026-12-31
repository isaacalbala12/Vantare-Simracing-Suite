import { useEffect } from "react";
import { keptText } from "../i18n/kept.es";
import { useToastManager } from "../ui/Layers";
import { useMemory } from "./kept";

/** Lo de la pantalla es lo anterior y no se ha podido poner al día: se dice. */
export function useRefreshFailed(failed: boolean) {
  const memory = useMemory();
  useEffect(() => {
    if (failed) memory.refreshFailed();
  }, [failed, memory]);
}

/** El único que lo dice; vive junto a las pantallas, con los avisos a mano. */
export function RefreshFailedNotice() {
  const memory = useMemory();
  const { add } = useToastManager();
  useEffect(
    () =>
      memory.onRefreshFailed(() => {
        add({
          id: "refresh-failed",
          title: keptText.refreshFailed,
          type: "warn",
        });
      }),
    [memory, add],
  );
  return null;
}
