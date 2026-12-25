// Si la ventana de "Colocar en pantalla" está abierta y, si se cerró sola, por
// qué. Lo dice el proceso principal.
import { useSyncExternalStore } from "react";
import type { PlaceOpen, PlaceState } from "../../../contract/place-bridge";

type Problem = Exclude<PlaceOpen, "opened"> | "monitor";
type Snapshot = { placing: boolean; problem?: Problem };

let snapshot: Snapshot = { placing: false };
const listeners = new Set<() => void>();
let unsubscribe: (() => void) | undefined;
function set(next: Snapshot) {
  snapshot = next;
  for (const listener of listeners) listener();
}
const receive = ({ open, reason }: PlaceState) =>
  set({
    placing: open,
    problem: reason && reason !== "done" ? reason : undefined,
  });
function subscribe(listener: () => void) {
  listeners.add(listener);
  unsubscribe ??= window.vantare?.onPlace?.(receive);
  return () => {
    listeners.delete(listener);
    // La suscripción al puente dura mientras haya alguien mirando.
    if (listeners.size === 0) {
      unsubscribe?.();
      unsubscribe = undefined;
    }
  };
}
export const usePlace = () => useSyncExternalStore(subscribe, () => snapshot);

export async function openPlace() {
  set({ placing: snapshot.placing });
  const result = (await window.vantare
    ?.place?.("open")
    .catch(() => "failed")) as PlaceOpen | undefined;
  if (result && result !== "opened") set({ placing: false, problem: result });
}
export const closePlace = () => void window.vantare?.place?.("close");
export const dismissPlaceProblem = () => set({ placing: snapshot.placing });
