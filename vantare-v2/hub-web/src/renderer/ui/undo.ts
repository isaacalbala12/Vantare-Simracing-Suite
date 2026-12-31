import { useCallback, useSyncExternalStore } from "react";
import { createStore, type StoreApi } from "zustand/vanilla";
import { undoText } from "../i18n/undo.es";
import { useToastManager } from "./Layers";

/** Lo que dura «Deshacer» a la vista. */
export const undoMs = 5000;

/**
 * El aviso con «Deshacer», el mismo para todo el Hub. `undo` si se pulsa;
 * `commit` cuando el aviso se va sin haberlo pulsado.
 */
export function useUndo() {
  const toast = useToastManager();
  return useCallback(
    ({
      title,
      undo,
      commit,
    }: {
      title: string;
      undo: () => void;
      commit?: () => void;
    }) => {
      let undone = false;
      const id = toast.add({
        title,
        timeout: undoMs,
        actionProps: {
          children: undoText.undo,
          onClick: () => {
            undone = true;
            toast.close(id);
            undo();
          },
        },
        onClose: () => {
          if (!undone) commit?.();
        },
      });
    },
    [toast],
  );
}

type Held = { ids: ReadonlySet<string>; queue: Promise<unknown> };
const stores = new WeakMap<object, StoreApi<Held>>();
function storeOf(scope: object) {
  let store = stores.get(scope);
  if (!store) {
    store = createStore<Held>(() => ({
      ids: new Set(),
      queue: Promise.resolve(),
    }));
    stores.set(scope, store);
  }
  return store;
}

/**
 * Para lo que no se puede recuperar una vez borrado: se quita de la vista al
 * momento y se borra de verdad al pasar el plazo. Si Vantare se cierra antes,
 * no se ha borrado nada.
 */
export function useDelayedRemoval(scope: object) {
  const store = storeOf(scope);
  const ids = useSyncExternalStore(store.subscribe, () => store.getState().ids);
  const offer = useUndo();
  const hold = (id: string, held: boolean) => {
    const next = new Set(store.getState().ids);
    if (held) next.add(id);
    else next.delete(id);
    store.setState({ ids: next });
  };
  return {
    hidden: ids,
    remove(id: string, title: string, commit: () => Promise<unknown>) {
      hold(id, true);
      offer({
        title,
        undo: () => hold(id, false),
        // De uno en uno: cada borrado parte de lo que dejó el anterior.
        commit: () => {
          const queue = store
            .getState()
            .queue.then(commit)
            .catch(() => undefined)
            .finally(() => hold(id, false));
          store.setState({ queue });
        },
      });
    },
  };
}
