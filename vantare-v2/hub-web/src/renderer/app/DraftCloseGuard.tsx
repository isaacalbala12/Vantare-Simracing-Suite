import { useEffect, useRef } from "react";
import { strategyCloseUnsaved } from "../i18n/strategy";
import { useToastManager } from "../ui/Layers";
import { useDrafts } from "./drafts";
import { useHost } from "./Host";

/**
 * Lo escrito en Estrategia sigue ahí aunque se mire otra sección: la X avisa una
 * vez y, si se vuelve a cerrar sin haber escrito nada más, deja salir.
 */
export function DraftCloseGuard() {
  const { client } = useHost();
  const drafts = useDrafts();
  const toast = useToastManager();
  // Fuera del efecto: el propio aviso cambia el gestor y lo vuelve a montar.
  const warned = useRef(false);
  useEffect(() => {
    const stop = drafts.subscribe(() => {
      warned.current = false;
    });
    const remove = client?.addCloseGuard((reason) => {
      if (reason === "live" || warned.current || !drafts.some("strategy.form."))
        return true;
      warned.current = true;
      toast.add({ title: strategyCloseUnsaved, type: "warn" });
      return false;
    });
    return () => {
      stop();
      remove?.();
    };
  }, [client, drafts, toast]);
  return null;
}
