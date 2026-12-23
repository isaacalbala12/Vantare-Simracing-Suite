import { createContext, useContext } from "react";
import type { AccountView } from "../../contract/generated/account";

// El contrato no trae una huella de la persona: se distingue por si hay sesión y
// por el nombre. Ante la duda es otra persona.
function personOf(value: AccountView, previous?: string) {
  if (value.session === "pending") return previous;
  return value.session === "signedOut" ? "out" : `in:${value.name}`;
}

/**
 * `generation` solo sube cuando la persona puede haber cambiado; `publication`,
 * además, con cada cuenta que publica el puente (los avisos, que no los escribe
 * nadie, se borran con cualquiera).
 */
export function createAccountSession(
  drafts: { person?: string; clear(): void } = { clear() {} },
) {
  let snapshot = {
    generation: 0,
    publication: 0,
    confirmed: false,
    ready: false,
  };
  const listeners = new Set<() => void>();
  function publish(change: Partial<typeof snapshot>) {
    snapshot = { ...snapshot, ...change };
    for (const listener of listeners) listener();
  }
  function invalidate() {
    drafts.clear();
    publish({
      generation: snapshot.generation + 1,
      publication: snapshot.publication + 1,
      confirmed: false,
      ready: false,
    });
  }
  return {
    getSnapshot: () => snapshot,
    subscribe(listener: () => void) {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    invalidate,
    published() {
      publish({ publication: snapshot.publication + 1 });
    },
    confirm(value: AccountView) {
      const previous = drafts.person;
      const person = personOf(value, previous);
      drafts.person = person;
      if (previous !== undefined && person !== previous) invalidate();
      publish({
        confirmed:
          value.session === "signedIn" &&
          value.gate === "none" &&
          !value.blocked,
        // The local pilot also exists in the stable signed-out namespace.
        ready:
          value.session !== "pending" &&
          value.gate === "none" &&
          !value.blocked,
      });
    },
  };
}
export type AccountSession = ReturnType<typeof createAccountSession>;
export const AccountSessionContext = createContext<AccountSession | undefined>(
  undefined,
);
export function useAccountSession() {
  const session = useContext(AccountSessionContext);
  if (!session) throw new Error("Missing AccountProvider session");
  return session;
}
