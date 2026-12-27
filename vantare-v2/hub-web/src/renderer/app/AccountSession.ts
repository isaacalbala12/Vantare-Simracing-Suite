import { createContext, useContext } from "react";
import type { AccountView } from "../../contract/generated/account";
import type { AccountIdentity } from "../../contract/modules/account";

/** De quién es lo que hay a medias. `name` nulo: sin sesión. */
export interface Person {
  name: string | null;
  print?: string;
}
// Con huella manda la huella; sin ella (puente Rust), la sesión y el nombre. Una
// huella que falta mientras el núcleo se relanza no es otra persona. Ante la
// duda, es otra.
function personOf(value: AccountIdentity, previous?: Person) {
  if (value.session === "pending") return { person: previous, other: false };
  if (value.session === "signedOut")
    return {
      person: { name: null },
      other: previous !== undefined && previous.name !== null,
    };
  const known = previous?.name !== null ? previous?.print : undefined;
  const print = value.person ?? known;
  return {
    person: { name: value.name, print },
    other:
      previous !== undefined &&
      (previous.name === null ||
        (known && value.person
          ? known !== value.person
          : !known && previous.name !== value.name)),
  };
}

/**
 * `generation` solo sube cuando la persona puede haber cambiado; `publication`,
 * además, con cada cuenta que publica el puente (los avisos, que no los escribe
 * nadie, se borran con cualquiera).
 */
export function createAccountSession(
  drafts: { person?: Person; clear(): void } = { clear() {} },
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
      const { person, other } = personOf(value, drafts.person);
      drafts.person = person;
      if (other) invalidate();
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
