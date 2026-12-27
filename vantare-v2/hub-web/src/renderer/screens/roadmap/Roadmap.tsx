import { useQueryClient } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import type { RoadmapPublication } from "../../../contract/generated/contract";
import { useHost } from "../../app/Host";
import { SectionChrome } from "../../app/SectionChrome";
import { useUi } from "../../app/UiState";
import { useUpdates } from "../../app/UpdatesState";
import { useVersionInfo } from "../../app/VersionInfo";
import { roadmap as text } from "../../i18n/roadmap";
import { useRestart } from "../../ui/ajustes/Version";
import { RoadmapLayout } from "../../ui/RoadmapLayout";
import { pollRoadmap } from "./poll";
import { readSeen, writeSeen } from "./seen";

/** La hoja de ruta publicada y si el último intento de traerla ha fallado. */
function usePublication() {
  const { client } = useHost();
  const cache = useQueryClient();
  const [state, setState] = useState<{
    publication: RoadmapPublication | null;
    loading: boolean;
    failed: boolean;
  }>(() => ({
    publication: cache.getQueryData<RoadmapPublication>(["roadmap"]) ?? null,
    loading: true,
    failed: false,
  }));
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    if (!client) return;
    return pollRoadmap(
      client,
      (value, failed, loading) => {
        if (value?.publication)
          cache.setQueryData(["roadmap"], value.publication);
        setState((before) => ({
          publication:
            cache.getQueryData<RoadmapPublication>(["roadmap"]) ?? null,
          loading,
          // Mientras se vuelve a pedir, el fallo sigue siendo lo último sabido.
          failed: loading ? before.failed : failed,
        }));
      },
      undefined,
      // Quien pulsa «Volver a intentarlo» no espera los cinco minutos.
      attempt ? { lastRefresh: -Infinity } : undefined,
    );
  }, [client, cache, attempt]);
  return { ...state, retry: () => setAttempt((n) => n + 1) };
}

export function Roadmap() {
  const roadmap = usePublication();
  const updates = useUpdates();
  const version = useVersionInfo();
  const restart = useRestart();
  const navigate = useUi((ui) => ui.navigate);
  const openSettings = useUi((ui) => ui.openSettings);
  // Lo visto antes de entrar; la marca nueva no cambia lo que se está leyendo.
  const [seen] = useState(readSeen);
  const news = updates.data?.news;
  useEffect(() => {
    if (news) writeSeen([...new Set(news.map((note) => note.tag))]);
  }, [news]);
  return (
    <>
      <SectionChrome title={text.title} rail={false} />
      <RoadmapLayout
        view={updates.data}
        unreadable={updates.isError}
        info={version.info}
        seen={seen}
        roadmap={roadmap}
        restart={restart}
        onRetry={() => {
          if (updates.isError) void updates.refetch();
          roadmap.retry();
        }}
        onHistory={() => openSettings("help", "changes")}
        onReport={() => navigate("testing")}
      />
    </>
  );
}
