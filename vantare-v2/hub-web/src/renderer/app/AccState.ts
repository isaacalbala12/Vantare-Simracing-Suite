import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import type { AccView } from "../../contract/generated/contract";
import { useHost } from "./Host";

const key = ["acc"];

/**
 * El ajuste de ACC. Se vuelve a mirar mientras se ve, porque el juego se abre y
 * se cierra por fuera. Sin ACC instalado no hay nada que enseñar.
 */
export function useAcc() {
  const { client } = useHost();
  const cache = useQueryClient();
  const query = useQuery({
    queryKey: key,
    enabled: !!client,
    refetchInterval: (query) =>
      query.state.data?.state === "absent" ? 30_000 : 3000,
    retry: false,
    queryFn: async (): Promise<AccView> => {
      const reply = await client?.request({ method: "acc.get" });
      if (reply?.method !== "acc.get") throw new Error("ACC unavailable");
      return reply.value;
    },
  });
  const change = useMutation({
    mutationFn: async (method: "acc.enable" | "acc.disable") => {
      const reply = await client?.request({ method });
      if (reply?.method !== method) throw new Error("ACC unavailable");
      cache.setQueryData(key, reply.value);
    },
  });
  const view = query.data?.state === "absent" ? undefined : query.data;
  return { view, change };
}
