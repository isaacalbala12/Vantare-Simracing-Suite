import { useCallback, useSyncExternalStore } from "react";
import { createStore, type StoreApi } from "zustand/vanilla";
import { useDrafts } from "../app/drafts";
import { undoText } from "../i18n/undo.es";
import { useToastManager } from "./Layers";

/** Lo que dura «Deshacer» a la vista. */
export const undoMs = 5000;

/**
 * El aviso con «Deshacer», el mismo para todo el Hub. `undo` si se pulsa;
 * `commit` cuando el aviso se va sin haberlo pulsado. Es de la persona que
 * quitó algo: si la cuenta cambia, el aviso se cierra, no se hace ni lo uno ni
 * lo otro y se llama a `forget`.
 */
export function useUndo() {
  const toast = useToastManager();
  const drafts = useDrafts();
  return useCallback(
    ({
      title,
      undo,
      commit,
      forget,
    }: {
      title: string;
      undo: () => void;
      commit?: () => void;
      forget?: () => void;
    }) => {
      const epoch = drafts.epoch();
      let settled = false;
      let id = "";
      // La primera salida gana; las demás no hacen nada.
      const settle = (then?: () => void) => {
        if (settled) return;
        settled = true;
        unsubscribe();
        toast.close(id);
        if (drafts.epoch() === epoch) then?.();
        else forget?.();
      };
      const unsubscribe = drafts.subscribe(() => {
        if (drafts.epoch() !== epoch) settle();
      });
      id = toast.add({
        title,
        timeout: undoMs,
        actionProps: {
          children: undoText.undo,
          onClick: () => settle(undo),
        },
        onClose: () => settle(commit),
      });
      /** Da el plazo por pasado. */
      return () => settle(commit);
    },
    [toast, drafts],
  );
}

type Held = {
  ids: ReadonlySet<string>;
  queue: Promise<unknown>;
  /** Los que aún se pueden deshacer: llamar a uno lo borra ya. */
  waiting: Map<string, () => void>;
  /** Los que se están borrando; cada uno dice si lo consiguió. */
  running: Set<Promise<boolean>>;
};
const stores = new WeakMap<object, StoreApi<Held>>();
function storeOf(scope: object) {
  let store = stores.get(scope);
  if (!store) {
    store = createStore<Held>(() => ({
      ids: new Set(),
      queue: Promise.resolve(),
      waiting: new Map(),
      running: new Set(),
    }));
    stores.set(scope, store);
  }
  return store;
}

/**
 * Borra ya lo que estaba esperando en `scope` y espera a que termine. Para
 * antes de usar o enviar aquello de lo que se quitó algo. `had`: quedaba algo;
 * `ok`: no ha fallado ningún borrado.
 */
export async function flushRemovals(scope: object) {
  const { waiting, running } = storeOf(scope).getState();
  const had = waiting.size > 0 || running.size > 0;
  for (const now of [...waiting.values()]) now();
  const results = await Promise.all([...running]);
  return { had, ok: results.every(Boolean) };
}

/**
 * Para lo que no se puede recuperar una vez borrado: se quita de la vista al
 * momento y se borra de verdad al pasar el plazo. Si Vantare se cierra antes,
 * no se ha borrado nada. `alive` deja de ser cierto si cambia la cuenta: el
 * borrado lo comprueba después de cada espera.
 */
export function useDelayedRemoval(scope: object) {
  const store = storeOf(scope);
  const ids = useSyncExternalStore(store.subscribe, () => store.getState().ids);
  const drafts = useDrafts();
  const offer = useUndo();
  const hold = (id: string, held: boolean) => {
    const next = new Set(store.getState().ids);
    if (held) next.add(id);
    else next.delete(id);
    store.setState({ ids: next });
  };
  return {
    hidden: ids,
    remove(
      id: string,
      title: string,
      commit: (alive: () => boolean) => Promise<unknown>,
    ) {
      const epoch = drafts.epoch();
      const alive = () => drafts.epoch() === epoch;
      const release = () => {
        store.getState().waiting.delete(id);
        hold(id, false);
      };
      hold(id, true);
      const now = offer({
        title,
        undo: release,
        forget: release,
        commit: () => {
          const { waiting, running, queue } = store.getState();
          waiting.delete(id);
          // De uno en uno: cada borrado parte de lo que dejó el anterior.
          const done = queue
            .then(() => (alive() ? commit(alive) : undefined))
            .then(
              () => true,
              () => false,
            )
            .finally(() => {
              running.delete(done);
              hold(id, false);
            });
          running.add(done);
          store.setState({ queue: done });
        },
      });
      store.getState().waiting.set(id, now);
    },
  };
}
