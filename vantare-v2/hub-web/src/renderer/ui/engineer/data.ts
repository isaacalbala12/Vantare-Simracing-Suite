import {
  keepPreviousData,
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

/** Los ajustes y el estado del Ingeniero, y cómo cambiarlos. */
export function useEngineer() {
  const { client } = useHost();
  const cache = useQueryClient();
  const [notice, setNotice] = useState<string>();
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
      if (message.kind === "event" && message.event.topic === "engineer")
        cache.setQueryData(key, message.event.value);
    });
    const unsubscribe = client?.subscribe("engineer");
    return () => {
      off?.();
      unsubscribe?.();
    };
  }, [client, cache]);

  const save = useMutation({
    mutationFn: async ({
      settings,
      baseRevision,
    }: {
      settings: EngineerPrefs;
      baseRevision: string;
      rejected?: (why: EngineerKeyRejection) => void;
    }) => {
      const reply = await client?.request({
        method: "engineer.save",
        settings,
        baseRevision,
      });
      if (reply?.method !== "engineer.save")
        throw new Error("Engineer not saved");
      return reply;
    },
    // Se ve al momento; si no se puede guardar, se deshace y se dice.
    onMutate: async ({ settings }) => {
      setNotice(undefined);
      await cache.cancelQueries({ queryKey: key, exact: true });
      const before = cache.getQueryData<EngineerView>(key);
      if (before)
        cache.setQueryData<EngineerView>(key, {
          ...before,
          settings,
          // Recién encendido aún no ha podido fallar.
          starting:
            settings.enabled && (!before.settings.enabled || before.starting),
        });
      return { before };
    },
    onSuccess: (reply, { rejected }) => {
      cache.setQueryData(key, reply.value);
      if (reply.rejected) rejected?.(reply.rejected);
    },
    onError: (error, _sent, context) => {
      if (
        error instanceof HostFailure &&
        error.detail.kind === "engineerConflict"
      ) {
        cache.setQueryData(key, error.detail.current);
        setNotice(text.changedOutside);
        return;
      }
      cache.setQueryData(key, context?.before);
      setNotice(text.notSaved);
    },
  });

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
    saving: save.isPending,
    restart: () => restart.mutate(),
    restarting: restart.isPending,
    change(
      patch: Partial<EngineerPrefs>,
      rejected?: (why: EngineerKeyRejection) => void,
    ) {
      const current = cache.getQueryData<EngineerView>(key);
      if (!current || save.isPending) return;
      save.mutate({
        settings: { ...current.settings, ...patch },
        baseRevision: current.revision,
        rejected,
      });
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
