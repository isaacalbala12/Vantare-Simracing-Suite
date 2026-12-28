import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import type { AccView } from "../../contract/generated/contract";
import { useHost } from "./Host";

const key = ["acc"];

/**
 * El ajuste de ACC. El juego se abre y se cierra por fuera: con su fila de
 * Ajustes a la vista (`watching`) se mira cada 3 s; en lo demás, cada 30. Sin
 * ACC instalado no hay nada que enseñar.
 */
export function useAcc(watching = false) {
  const { client } = useHost();
  const cache = useQueryClient();
  const query = useQuery({
    queryKey: key,
    enabled: !!client,
    refetchOnMount: watching ? "always" : true,
    refetchInterval: (query) =>
      watching && query.state.data?.state !== "absent" ? 3000 : 30_000,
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
