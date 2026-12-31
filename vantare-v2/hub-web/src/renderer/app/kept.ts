import {
  type Dispatch,
  type SetStateAction,
  useCallback,
  useRef,
  useState,
  useSyncExternalStore,
} from "react";
import { useDrafts } from "./drafts";

// Lo último que enseñó cada pantalla y dónde estaba, para verlo al momento al
// volver. Solo en memoria. Va colgado de lo que se está escribiendo (drafts.ts),
// así que se vacía con ello cuando cambia la persona.
export function createMemory() {
  const values = new Map<string, unknown>();
  const listeners = new Set<() => void>();
  const failures = new Set<() => void>();
  let epoch = 0;
  return {
    epoch: () => epoch,
    subscribe(listener: () => void) {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    onRefreshFailed(listener: () => void) {
      failures.add(listener);
      return () => {
        failures.delete(listener);
      };
    },
    refreshFailed() {
      for (const listener of failures) listener();
    },
    has: (key: string) => values.has(key),
    get<T>(key: string) {
      return values.get(key) as T | undefined;
    },
    // Guardar no avisa a nadie: cada pantalla pinta lo suyo con su estado.
    set(key: string, value: unknown) {
      values.set(key, value);
    },
    delete(key: string) {
      values.delete(key);
    },
    clear() {
      epoch++;
      values.clear();
      for (const listener of listeners) listener();
    },
  };
}
export type Memory = ReturnType<typeof createMemory>;

export function useMemory(): Memory {
  return useDrafts().memory;
}

/**
 * Como `useState`, pero al volver a la pantalla arranca con lo último que tenía.
 * `restore` quita de lo recordado lo que no puede darse por cierto (estado en
 * directo). La clave es fija durante la vida del componente.
 */
export function useKept<T>(
  key: string,
  initial: T,
  restore?: (value: T) => T,
): [T, Dispatch<SetStateAction<T>>] {
  const memory = useMemory();
  const epoch = useSyncExternalStore(memory.subscribe, memory.epoch);
  const first = useRef(initial);
  const [held, setHeld] = useState(() => {
    const value = memory.has(key) ? (memory.get(key) as T) : initial;
    return {
      epoch,
      value: restore && memory.has(key) ? restore(value) : value,
    };
  });
  const current = useRef(held);
  current.current = held;
  // Otra persona: fuera también lo que esta pantalla tenga delante.
  if (held.epoch !== epoch) setHeld({ epoch, value: first.current });
  const set = useCallback(
    (next: SetStateAction<T>) => {
      // Una respuesta pedida por la persona anterior ya no escribe.
      if (epoch !== memory.epoch()) return;
      const before = current.current.value;
      const value =
        typeof next === "function" ? (next as (value: T) => T)(before) : next;
      current.current = { epoch, value };
      memory.set(key, value);
      setHeld(current.current);
    },
    [memory, key, epoch],
  );
  return [held.epoch === epoch ? held.value : first.current, set];
}
