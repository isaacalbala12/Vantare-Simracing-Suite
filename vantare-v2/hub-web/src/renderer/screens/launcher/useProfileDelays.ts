import { useQueryClient } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import type { LauncherView } from "../../../contract/generated/contract";
import { useHost } from "../../app/Host";

/** Segundos de espera antes de cada programa, por perfil. */
export type ProfileDelays = Readonly<Record<string, readonly number[]>>;

/**
 * La lista de perfiles no trae las esperas: se leen perfil a perfil, de una en
 * una. Cada lectura sustituye en el núcleo las claves de la anterior, así que
 * solo se hace sin borradores (`allowed`) y luego se olvida la ficha guardada.
 */
export function useProfileDelays(
  view: LauncherView | undefined,
  allowed: boolean,
): ProfileDelays {
  const { client } = useHost();
  const query = useQueryClient();
  const revision = view?.revision ?? "";
  const [read, setRead] = useState<{
    revision: string;
    delays: ProfileDelays;
  }>(() => ({
    revision,
    delays:
      query.getQueryData<ProfileDelays>(["launcher-delays", revision]) ?? {},
  }));
  const ids = view?.protected
    ? ""
    : JSON.stringify(view?.profiles.map((profile) => profile.id) ?? []);
  useEffect(() => {
    if (!client || !allowed || !ids) return;
    const key = ["launcher-delays", revision];
    let delays = query.getQueryData<ProfileDelays>(key) ?? {};
    setRead({ revision, delays });
    let stopped = false;
    void (async () => {
      for (const id of JSON.parse(ids) as string[]) {
        if (stopped) return;
        if (delays[id]) continue;
        query.removeQueries({ queryKey: ["launcher-card"] });
        try {
          const reply = await client.request({
            method: "launcher.profile.get",
            id,
          });
          if (reply.method !== "launcher.profile.get") continue;
          const { steps, policy } = reply.value.draft;
          delays = {
            ...delays,
            [id]: steps.map((step, index) =>
              index ? step.delaySeconds : policy.firstStepDelay,
            ),
          };
          query.setQueryData(key, delays);
          if (!stopped) setRead({ revision, delays });
        } catch {
          // Sin la lectura, el carril sale sin esperas.
        }
      }
    })();
    return () => {
      stopped = true;
    };
  }, [client, query, allowed, ids, revision]);
  return read.revision === revision ? read.delays : {};
}
