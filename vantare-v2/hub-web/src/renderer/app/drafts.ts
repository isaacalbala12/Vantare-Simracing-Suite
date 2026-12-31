import { type QueryClient, QueryClientContext } from "@tanstack/react-query";
import {
  type Dispatch,
  type SetStateAction,
  useCallback,
  useContext,
  useState,
  useSyncExternalStore,
} from "react";
import type { Person } from "./AccountSession";
import { createMemory } from "./kept";

// Lo que se está escribiendo y aún no se ha guardado. Vive en memoria, por encima
// de las pantallas, y es de una sola persona: la sesión de cuenta lo vacía cuando
// cambia (AccountSession). Nunca va a disco.
// Las consultas que guardan datos de la persona entre pantallas.
const personal = [["engineer"], ["home"], ["launcher", "recent"]];

function createDrafts(owner?: QueryClient) {
  const memory = createMemory();
  const values = new Map<string, unknown>();
  const listeners = new Set<() => void>();
  let epoch = 0;
  const publish = () => {
    for (const listener of listeners) listener();
  };
  return {
    memory,
    /** De quién es lo guardado; lo apunta la sesión de cuenta. */
    person: undefined as Person | undefined,
    epoch: () => epoch,
    subscribe(listener: () => void) {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    get<T>(key: string) {
      return values.get(key) as T | undefined;
    },
    set(key: string, value: unknown) {
      if (Object.is(values.get(key), value)) return;
      if (value === undefined) values.delete(key);
      else values.set(key, value);
      publish();
    },
    entries: () => [...values],
    some: (prefix: string) =>
      [...values.keys()].some((key) => key.startsWith(prefix)),
    remove(prefix: string) {
      let removed = false;
      for (const key of [...values.keys()])
        if (key.startsWith(prefix)) removed = values.delete(key);
      if (removed) publish();
    },
    clear() {
      // Lo que quede a medias de la persona anterior ya no puede escribir.
      epoch++;
      values.clear();
      memory.clear();
      for (const queryKey of personal) owner?.removeQueries({ queryKey });
      publish();
    },
  };
}
export type Drafts = ReturnType<typeof createDrafts>;
const stores = new WeakMap<QueryClient, Drafts>();
export function useDrafts(): Drafts {
  const owner = useContext(QueryClientContext);
  // La presentación inicial monta la cuenta sin caché: nada que compartir allí.
  const [own] = useState(() => createDrafts());
  if (!owner) return own;
  let drafts = stores.get(owner);
  if (!drafts) {
    drafts = createDrafts(owner);
    stores.set(owner, drafts);
  }
  return drafts;
}

/** Como `useState`, pero sobrevive a que la pantalla se desmonte. */
export function useDraft<T>(
  key: string,
  initial: T,
): [T, Dispatch<SetStateAction<T>>] {
  const drafts = useDrafts();
  const epoch = useSyncExternalStore(drafts.subscribe, drafts.epoch);
  const stored = useSyncExternalStore(drafts.subscribe, () =>
    drafts.get<T>(key),
  );
  const set = useCallback(
    (next: SetStateAction<T>) => {
      if (epoch !== drafts.epoch()) return;
      const current = drafts.get<T>(key) ?? initial;
      const value =
        typeof next === "function"
          ? (next as (current: T) => T)(current)
          : next;
      // Sin cambios no se avisa: un aviso repinta en el acto, fuera del lote de React.
      if (!Object.is(value, current)) drafts.set(key, value);
    },
    [drafts, key, epoch, initial],
  );
  return [stored ?? initial, set];
}
