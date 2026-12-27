import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import type { VersionRequest } from "../../contract/version-bridge";

const key = ["version-info"] as const;
const ask = async (op: VersionRequest["op"]) =>
  (await window.vantare?.version?.({ op })) ?? null;

/** Desde cuándo, la última búsqueda y la descarga. Nulo si no está instalado. */
export function useVersionInfo() {
  const cache = useQueryClient();
  // La última búsqueda que había al pedir otra: hasta que cambie, se busca.
  const [asked, setAsked] = useState<{ before: number; at: number }>();
  const query = useQuery({
    queryKey: key,
    retry: false,
    queryFn: () => ask("info"),
    refetchInterval: ({ state }) =>
      asked ||
      state.data?.state === "searching" ||
      state.data?.state === "downloading"
        ? 1000
        : 5000,
  });
  const info = query.data ?? null;
  // Si el lanzador no contesta en medio minuto, se deja de esperar.
  const waiting =
    !!asked &&
    query.dataUpdatedAt - asked.at < 30_000 &&
    (info?.checkedAt ?? 0) <= asked.before &&
    info?.state !== "downloading";
  if (asked && !waiting && query.dataUpdatedAt > asked.at) setAsked(undefined);
  const request = useMutation({
    mutationFn: ask,
    onMutate: () => setAsked({ before: info?.checkedAt ?? 0, at: Date.now() }),
    onSuccess: (value) => cache.setQueryData(key, value),
  });
  return {
    info,
    searching: waiting || info?.state === "searching",
    search: () => request.mutate("search"),
    download: () => request.mutate("download"),
  };
}
