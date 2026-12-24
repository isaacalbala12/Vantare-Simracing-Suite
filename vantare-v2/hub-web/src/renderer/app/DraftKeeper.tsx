import { useEffect, useRef } from "react";
import { draftsRecovered } from "../i18n/strategy";
import { useToastManager } from "../ui/Layers";
import { useAccountSession } from "./AccountSession";
import { useDrafts } from "./drafts";
import { useHost } from "./Host";
import { collectDrafts, restoreDrafts } from "./kept-drafts";
import { useUi } from "./UiState";

/**
 * Al salir a pista el Hub se cierra: lo que hay a medias queda en disco, solo
 * con huella de la persona, y vuelve cuando esa misma persona lo abre.
 */
export function DraftKeeper() {
  const { client } = useHost();
  const drafts = useDrafts();
  const session = useAccountSession();
  const toast = useToastManager();
  const section = useUi((state) => state.section);
  const navigate = useUi((state) => state.navigate);
  const current = useRef({ section, toast });
  current.current = { section, toast };
  useEffect(
    () =>
      client?.addLiveSave(() => {
        const person = drafts.person;
        if (person?.name != null && person.print) {
          const kept = collectDrafts(drafts, current.current.section);
          if (kept) client.keepDrafts(person.print, kept);
        }
        return undefined;
      }),
    [client, drafts],
  );
  const asked = useRef<string | undefined>(undefined);
  useEffect(() => {
    if (!client) return;
    function recover() {
      const { confirmed, generation } = session.getSnapshot();
      const print = drafts.person?.print;
      if (!confirmed || !print || asked.current === print) return;
      asked.current = print;
      void client?.restoreDrafts(print).then((kept) => {
        if (!kept || session.getSnapshot().generation !== generation) return;
        const where = restoreDrafts(drafts, kept);
        if (!where) return;
        navigate(where);
        current.current.toast.add({ title: draftsRecovered });
      });
    }
    recover();
    return session.subscribe(recover);
  }, [client, drafts, session, navigate]);
  return null;
}
