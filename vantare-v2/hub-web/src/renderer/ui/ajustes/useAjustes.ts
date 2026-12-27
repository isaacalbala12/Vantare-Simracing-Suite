import { useEffect, useRef, useState } from "react";
import type { SettingsPatch } from "../../../contract/generated/contract";
import { useSettings } from "../../app/SettingsState";

/**
 * Cambia al momento y guarda después. Si no se pudo, lo dice la fila de ese
 * ajuste y se vuelve a lo guardado: no queda nada pendiente.
 */
export function useAjustes() {
  const state = useSettings();
  const sent = useRef<SettingsPatch["field"] | undefined>(undefined);
  const [failed, setFailed] = useState<SettingsPatch["field"]>();
  const { error, pending, discard } = state;
  useEffect(() => {
    if (!sent.current || pending) return;
    if (!error) {
      sent.current = undefined;
      return;
    }
    setFailed(sent.current);
    sent.current = undefined;
    discard();
  }, [error, pending, discard]);
  const view = state.view;
  return {
    ...state,
    failed,
    disabled: !view || view.protected || Boolean(error),
    change(patch: SettingsPatch) {
      sent.current = patch.field;
      setFailed(undefined);
      state.update(patch);
    },
  };
}
export type Ajustes = ReturnType<typeof useAjustes>;
