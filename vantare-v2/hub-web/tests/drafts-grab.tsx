import { type Drafts, useDrafts } from "../src/renderer/app/drafts";

/** Lo que vacía la sesión al cambiar de persona, al alcance de la prueba. */
export let drafts: Drafts;
export function GrabDrafts() {
  drafts = useDrafts();
  return null;
}
