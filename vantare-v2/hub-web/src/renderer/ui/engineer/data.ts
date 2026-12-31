import {
  keepPreviousData,
  type QueryClient,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";
import { useCallback, useEffect, useSyncExternalStore } from "react";
import { createStore, type StoreApi } from "zustand/vanilla";
import {
  type EngineerKeyRejection,
  type EngineerPrefs,
  type EngineerView,
  engineerFamilies,
} from "../../../contract/generated/contract";
import { useDrafts } from "../../app/drafts";
import { useHost } from "../../app/Host";
import { HostFailure } from "../../bridge/client";
import { engineer as text } from "../../i18n/engineer.es";

const key = ["engineer"] as const;

/**
 * Los tipos de aviso que se eligen. «Vuelta completada» ya no existe: `laps`
 * sigue en el contrato para leer lo guardado y el historial de antes.
 */
export const shownFamilies = engineerFamilies.filter(
  (family) => family !== "laps",
);

type Change = {
  patch: Partial<EngineerPrefs>;
  rejected?: (why: EngineerKeyRejection) => void;
};
type Saver = {
  /** De quién es: la época de `useDrafts()` al empezar. */
  epoch: number;
  /** Lo último que el núcleo dio por guardado. */
  saved: EngineerView;
  flying?: Partial<EngineerPrefs>;
  next?: Change;
};
// Fuera del gancho: salir de la pantalla a mitad no pierde lo pendiente.
const savers = new WeakMap<QueryClient, Saver>();

/** Cómo va lo guardado. Vive junto al `Saver`: se lee al volver. */
type Status = { epoch: number; saving: boolean; notice?: string };
const idle: Status = { epoch: -1, saving: false };
const statuses = new WeakMap<QueryClient, StoreApi<Status>>();
function statusOf(cache: QueryClient) {
  let status = statuses.get(cache);
  if (!status) {
    status = createStore<Status>(() => idle);
    statuses.set(cache, status);
  }
  return status;
}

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
  const drafts = useDrafts();
  const status = statusOf(cache);
  // Como el `Saver`, es de una persona: la siguiente no ve nada de la anterior.
  const read = () => {
    const current = status.getState();
    return current.epoch === drafts.epoch() ? current : idle;
  };
  const subscribe = useCallback(
    (refresh: () => void) => {
      const off = status.subscribe(refresh);
      const offDrafts = drafts.subscribe(refresh);
      return () => {
        off();
        offDrafts();
      };
    },
    [status, drafts],
  );
  const { saving, notice } = useSyncExternalStore(subscribe, read);
  const tell = (epoch: number, change: Partial<Status>) => {
    // Lo de quien ya se fue no se apunta.
    if (epoch === drafts.epoch())
      status.setState({ ...read(), ...change, epoch }, true);
  };
  // El de la persona anterior ya no cuenta: ni se le añade ni se le pinta.
  const saverOf = useCallback(() => {
    const saver = savers.get(cache);
    return saver?.epoch === drafts.epoch() ? saver : undefined;
  }, [cache, drafts]);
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
      const saver = saverOf();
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
  }, [client, cache, saverOf]);

  // Se manda un guardado cada vez. Lo que se cambie mientras tanto se junta y
  // sale a continuación, encima de lo que de verdad quedó guardado.
  async function drain(saver: Saver) {
    // Si cambia la persona, lo que quede no se manda ni se pinta.
    const theirs = () => drafts.epoch() !== saver.epoch;
    await cache.cancelQueries({ queryKey: key, exact: true });
    while (saver.next && !theirs()) {
      const { patch, rejected } = saver.next;
      saver.next = undefined;
      saver.flying = patch;
      try {
        const reply = await client?.request({
          method: "engineer.save",
          settings: { ...saver.saved.settings, ...patch },
          baseRevision: saver.saved.revision,
        });
        if (theirs()) break;
        if (reply?.method !== "engineer.save")
          throw new Error("Engineer not saved");
        saver.saved = reply.value;
        if (reply.rejected) rejected?.(reply.rejected);
      } catch (error) {
        if (theirs()) break;
        if (
          error instanceof HostFailure &&
          error.detail.kind === "engineerConflict"
        ) {
          saver.saved = error.detail.current;
          saver.next = undefined;
          tell(saver.epoch, { notice: text.changedOutside });
        } else tell(saver.epoch, { notice: text.notSaved });
      }
      saver.flying = undefined;
      cache.setQueryData(key, shown(saver));
    }
    // Otra persona puede haber empezado ya el suyo.
    if (savers.get(cache) !== saver) return;
    savers.delete(cache);
    tell(saver.epoch, { saving: false });
  }

  const restart = useMutation({
    mutationFn: async () => {
      const reply = await client?.request({ method: "engineer.restart" });
      if (reply?.method !== "engineer.restart")
        throw new Error("Engineer not restarted");
      return reply.value;
    },
    onMutate: () => {
      const epoch = drafts.epoch();
      tell(epoch, { notice: undefined });
      return epoch;
    },
    onSuccess: (value, _, epoch) => {
      if (epoch === drafts.epoch()) cache.setQueryData(key, value);
    },
    onError: (_, __, epoch) => {
      if (epoch !== undefined) tell(epoch, { notice: text.notRestarted });
    },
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
      const busy = saverOf();
      const saver: Saver = busy ?? { epoch: drafts.epoch(), saved: current };
      saver.next = {
        patch: { ...saver.next?.patch, ...patch },
        rejected: rejected ?? saver.next?.rejected,
      };
      // Se ve al momento; si no se puede guardar, se deshace y se dice.
      cache.setQueryData(key, shown(saver));
      if (busy) return;
      savers.set(cache, saver);
      tell(saver.epoch, { saving: true, notice: undefined });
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
