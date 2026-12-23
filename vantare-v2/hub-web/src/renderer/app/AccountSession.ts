import { createContext, useContext } from "react";
import type { AccountView } from "../../contract/generated/account";

// El contrato no trae una huella de la persona: se distingue por si hay sesión y
// por el nombre. Ante la duda es otra persona.
function personOf(value: AccountView, previous?: string) {
  if (value.session === "pending") return previous;
  return value.session === "signedOut" ? "out" : `in:${value.name}`;
}

/** `generation` solo sube cuando la persona puede haber cambiado. */
export function createAccountSession(
  drafts: { person?: string; clear(): void } = { clear() {} },
) {
  let snapshot = { generation: 0, confirmed: false, ready: false };
  const listeners = new Set<() => void>();
  function publish(
    confirmed: boolean,
    generation = snapshot.generation,
    ready = confirmed,
  ) {
    snapshot = { generation, confirmed, ready };
    for (const listener of listeners) listener();
  }
  function invalidate() {
    drafts.clear();
    publish(false, snapshot.generation + 1);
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
    confirm(value: AccountView) {
      const previous = drafts.person;
      const person = personOf(value, previous);
      drafts.person = person;
      if (previous !== undefined && person !== previous) invalidate();
      publish(
        value.session === "signedIn" && value.gate === "none" && !value.blocked,
        snapshot.generation,
        // The local pilot also exists in the stable signed-out namespace.
        value.session !== "pending" && value.gate === "none" && !value.blocked,
      );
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
