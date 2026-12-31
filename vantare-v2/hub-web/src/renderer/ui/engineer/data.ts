import {
  keepPreviousData,
  type QueryClient,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";
import { useEffect, useState } from "react";
import type {
  EngineerKeyRejection,
  EngineerPrefs,
  EngineerView,
} from "../../../contract/generated/contract";
import { useHost } from "../../app/Host";
import { HostFailure } from "../../bridge/client";
import { engineer as text } from "../../i18n/engineer.es";

const key = ["engineer"] as const;

type Change = {
  patch: Partial<EngineerPrefs>;
  rejected?: (why: EngineerKeyRejection) => void;
};
type Saver = {
  /** Lo último que el núcleo dio por guardado. */
  saved: EngineerView;
  flying?: Partial<EngineerPrefs>;
  next?: Change;
};
// Fuera del gancho: salir de la pantalla a mitad no pierde lo pendiente.
const savers = new WeakMap<QueryClient, Saver>();

/** Lo guardado con lo pendiente encima. */
function shown({ saved, flying, next }: Saver): EngineerView {
  const settings = { ...saved.settings, ...flying, ...next?.patch };
  return {
    ...saved,
    settings,
    // Recién encendido aún no ha podido fallar.
    starting: settings.enabled && (!saved.settings.enabled || saved.starting),
  };
}

/** Los ajustes y el estado del Ingeniero, y cómo cambiarlos. */
export function useEngineer() {
  const { client } = useHost();
  const cache = useQueryClient();
  const [notice, setNotice] = useState<string>();
  const [saving, setSaving] = useState(() => savers.has(cache));
  const query = useQuery({
    queryKey: key,
    enabled: !!client,
    staleTime: 0,
    gcTime: Number.POSITIVE_INFINITY,
    queryFn: async () => {
      const reply = await client?.request({ method: "engineer.get" });
      if (reply?.method !== "engineer.get")
        throw new Error("Engineer unavailable");
      return reply.value;
    },
  });
  useEffect(() => {
    const off = client?.listen((message) => {
      if (message.kind !== "event" || message.event.topic !== "engineer")
        return;
      const saver = savers.get(cache);
      if (!saver) return void cache.setQueryData(key, message.event.value);
      // Mientras se guarda, lo que el usuario ha cambiado sigue a la vista.
      saver.saved = message.event.value;
      cache.setQueryData(key, shown(saver));
    });
    const unsubscribe = client?.subscribe("engineer");
    return () => {
      off?.();
      unsubscribe?.();
    };
  }, [client, cache]);

  // Se manda un guardado cada vez. Lo que se cambie mientras tanto se junta y
  // sale a continuación, encima de lo que de verdad quedó guardado.
  async function drain(saver: Saver) {
    await cache.cancelQueries({ queryKey: key, exact: true });
    while (saver.next) {
      const { patch, rejected } = saver.next;
      saver.next = undefined;
      saver.flying = patch;
      try {
        const reply = await client?.request({
          method: "engineer.save",
          settings: { ...saver.saved.settings, ...patch },
          baseRevision: saver.saved.revision,
        });
        if (reply?.method !== "engineer.save")
          throw new Error("Engineer not saved");
        saver.saved = reply.value;
        if (reply.rejected) rejected?.(reply.rejected);
      } catch (error) {
        if (
          error instanceof HostFailure &&
          error.detail.kind === "engineerConflict"
        ) {
          saver.saved = error.detail.current;
          saver.next = undefined;
          setNotice(text.changedOutside);
        } else setNotice(text.notSaved);
      }
      saver.flying = undefined;
      cache.setQueryData(key, shown(saver));
    }
    savers.delete(cache);
    setSaving(false);
  }

  const restart = useMutation({
    mutationFn: async () => {
      const reply = await client?.request({ method: "engineer.restart" });
      if (reply?.method !== "engineer.restart")
        throw new Error("Engineer not restarted");
      return reply.value;
    },
    onMutate: () => setNotice(undefined),
    onSuccess: (value) => cache.setQueryData(key, value),
    onError: () => setNotice(text.notRestarted),
  });

  const view = query.data;
  return {
    view,
    failed: query.isError,
    reload: () => void query.refetch(),
    notice,
    saving,
    restart: () => restart.mutate(),
    restarting: restart.isPending,
    change(
      patch: Partial<EngineerPrefs>,
      rejected?: (why: EngineerKeyRejection) => void,
    ) {
      const current = cache.getQueryData<EngineerView>(key);
      if (!current) return;
      const busy = savers.get(cache);
      const saver: Saver = busy ?? { saved: current };
      saver.next = {
        patch: { ...saver.next?.patch, ...patch },
        rejected: rejected ?? saver.next?.rejected,
      };
      // Se ve al momento; si no se puede guardar, se deshace y se dice.
      cache.setQueryData(key, shown(saver));
      if (busy) return;
      savers.set(cache, saver);
      setNotice(undefined);
      setSaving(true);
      void drain(saver);
    },
  };
}

/** Las sesiones guardadas, la más nueva primero. */
export function useRaces() {
  const { client } = useHost();
  return useQuery({
    queryKey: [...key, "history"],
    enabled: !!client,
    staleTime: 0,
    gcTime: Number.POSITIVE_INFINITY,
    queryFn: async () => {
      const reply = await client?.request({ method: "engineer.history.list" });
      if (reply?.method !== "engineer.history.list")
        throw new Error("History unavailable");
      return reply.races;
    },
  });
}

export function useRace(id: string | undefined) {
  const { client } = useHost();
  return useQuery({
    queryKey: [...key, "race", id],
    enabled: !!client && !!id,
    staleTime: 0,
    gcTime: Number.POSITIVE_INFINITY,
    // La carrera anterior sigue en pantalla hasta que llega la elegida.
    placeholderData: keepPreviousData,
    queryFn: async () => {
      const reply = await client?.request({
        method: "engineer.history.get",
        id: id ?? "",
      });
      if (reply?.method !== "engineer.history.get")
        throw new Error("History unavailable");
      return reply.value;
    },
  });
}

/** 9:05 o 1:02:30, del reloj de la sesión. */
export function mmss(seconds: number) {
  const two = (value: number) => String(value).padStart(2, "0");
  const hours = Math.floor(seconds / 3600);
  const minutes = Math.floor(seconds / 60) % 60;
  return hours
    ? `${hours}:${two(minutes)}:${two(seconds % 60)}`
    : `${minutes}:${two(seconds % 60)}`;
}
