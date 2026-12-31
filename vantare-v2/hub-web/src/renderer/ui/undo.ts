import { useCallback, useSyncExternalStore } from "react";
import { createStore, type StoreApi } from "zustand/vanilla";
import { useDrafts } from "../app/drafts";
import { useHost } from "../app/Host";
import { type Client, HostFailure } from "../bridge/client";
import { undoText } from "../i18n/undo.es";
import { useToastManager } from "./Layers";

/** Lo que dura «Deshacer» a la vista. */
export const undoMs = 5000;

/** Lo que el aviso de `Layers` avisa mientras se tiene encima. */
export type UndoHold = {
  hold: (by: "pointer" | "focus", on: boolean) => void;
};

/**
 * El aviso con «Deshacer», el mismo para todo el Hub. `undo` si se pulsa;
 * `commit` al pasar el plazo o cerrar el aviso sin haberlo pulsado. Es de la
 * persona que quitó algo: si la cuenta cambia, el aviso se cierra, no se hace
 * ni lo uno ni lo otro y se llama a `forget`. `until` lo retira igual cuando
 * el mismo dato cambia después.
 *
 * El plazo lo cuenta esto y no el aviso: Base UI lo para cuando la ventana
 * pierde el foco. Solo lo paran el puntero o el teclado encima del aviso.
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
      until,
    }: {
      title: string;
      undo: () => void;
      commit?: () => void;
      forget?: () => void;
      /** Llama a `withdraw` cuando deshacer ya pisaría algo; devuelve la baja. */
      until?: (withdraw: () => void) => () => void;
    }) => {
      const epoch = drafts.epoch();
      let settled = false;
      let id = "";
      let left = undoMs;
      let since = 0;
      let timer: ReturnType<typeof setTimeout> | undefined;
      const held = new Set<string>();
      // La primera salida gana; las demás no hacen nada.
      const settle = (then?: () => void) => {
        if (settled) return;
        settled = true;
        clearTimeout(timer);
        unsubscribe();
        unwatch?.();
        toast.close(id);
        if (drafts.epoch() === epoch) then?.();
        else forget?.();
      };
      const count = () => {
        since = Date.now();
        timer = setTimeout(() => settle(commit), left);
      };
      const data: UndoHold = {
        hold(by, on) {
          const was = held.size > 0;
          if (on) held.add(by);
          else held.delete(by);
          if (settled || was === held.size > 0) return;
          if (was) return count();
          clearTimeout(timer);
          left -= Date.now() - since;
        },
      };
      const unsubscribe = drafts.subscribe(() => {
        if (drafts.epoch() !== epoch) settle();
      });
      let unwatch: (() => void) | undefined;
      id = toast.add({
        title,
        timeout: 0,
        data,
        actionProps: {
          children: undoText.undo,
          onClick: () => settle(undo),
        },
        onClose: () => settle(commit),
      });
      count();
      unwatch = until?.(() => settle(forget));
      return {
        /** Da el plazo por pasado. */
        apply: () => settle(commit),
        /** Retira el aviso sin hacer nada. */
        cancel: () => settle(forget),
      };
    },
    [toast, drafts],
  );
}

/**
 * `unanswered`: el núcleo no ha dicho nada, o ya no es la misma persona; no
 * retiene el cierre.
 */
type Outcome = "done" | "failed" | "unanswered";
type Held = {
  ids: ReadonlySet<string>;
  queue: Promise<unknown>;
  /** Los que aún se pueden deshacer. */
  waiting: Map<string, { apply: () => void; cancel: () => void }>;
  /** Los que se están borrando; cada uno dice cómo acabó. */
  running: Set<Promise<Outcome>>;
  /** Uno ha fallado con respuesta mientras Vantare se cerraba. */
  refused: boolean;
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
      refused: false,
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
  for (const removal of [...waiting.values()]) removal.apply();
  const results = await Promise.all([...running]);
  return { had, ok: results.every((result) => result === "done") };
}

/**
 * Anula lo que aún esperaba en `scope` y deja terminar lo que ya se estaba
 * borrando. Para cuando se tira entero aquello de lo que se quitó algo.
 */
export async function cancelRemovals(scope: object) {
  const { waiting, running } = storeOf(scope).getState();
  for (const removal of [...waiting.values()]) removal.cancel();
  await Promise.all([...running]);
}

// Lo que ya se ha apuntado para aplicarse al cerrar, por conexión.
const closing = new WeakMap<Client, WeakSet<object>>();
function applyOnClose(client: Client, scope: object) {
  const scopes = closing.get(client) ?? new WeakSet();
  closing.set(client, scopes);
  if (scopes.has(scope)) return;
  scopes.add(scope);
  const store = storeOf(scope);
  client.onCloseSettled(() => store.setState({ refused: false }));
  client.addCloseTask((vetoable) => {
    const { waiting, running, refused } = store.getState();
    if (refused && vetoable) return Promise.resolve(false);
    if (waiting.size + running.size === 0) return;
    for (const removal of [...waiting.values()]) removal.apply();
    const all = [...running];
    return new Promise((resolve) => {
      if (vetoable)
        for (const done of all)
          void done.then((result) => result === "failed" && resolve(false));
      void Promise.all(all).then(() => resolve(true));
    });
  });
}

/**
 * Para lo que no se puede recuperar una vez borrado: se quita de la vista al
 * momento y se borra de verdad al pasar el plazo, o al cerrar Vantare si es
 * antes. `alive` deja de ser cierto si cambia la cuenta: el
 * borrado lo comprueba después de cada espera.
 */
export function useDelayedRemoval(scope: object) {
  const store = storeOf(scope);
  const ids = useSyncExternalStore(store.subscribe, () => store.getState().ids);
  const drafts = useDrafts();
  const offer = useUndo();
  const { client } = useHost();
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
      if (client) applyOnClose(client, scope);
      const removal = offer({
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
              (): Outcome => "done",
              (error: unknown): Outcome => {
                // De quien ya se fue no es un fallo que retenga el cierre.
                if (
                  !alive() ||
                  (error instanceof HostFailure &&
                    error.detail.kind === "coreUnavailable")
                )
                  return "unanswered";
                if (client?.isClosing) store.setState({ refused: true });
                return "failed";
              },
            )
            .finally(() => {
              running.delete(done);
              hold(id, false);
            });
          running.add(done);
          store.setState({ queue: done });
        },
      });
      store.getState().waiting.set(id, removal);
    },
  };
}
