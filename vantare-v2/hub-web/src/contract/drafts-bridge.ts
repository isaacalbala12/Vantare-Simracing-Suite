import { record } from "./validation-common";

// Lo que hay a medias cuando el Hub se cierra por salir a pista. Va por el mismo
// puerto que la respuesta de cierre (así llega antes) y se queda en el proceso
// principal: nunca se reenvía al anfitrión ni a ningún servicio.
export const draftsLimits = { bytes: 256 * 1024, days: 30, version: 1 };

export type KeptDrafts = Record<string, unknown>;
export type DraftsMessage =
  | { kind: "drafts.keep"; person: string; drafts: KeptDrafts }
  | { kind: "drafts.restore"; person: string }
  | { kind: "drafts.restored"; person: string; drafts: KeptDrafts | null };

export const isPersonPrint = (value: unknown): value is string =>
  typeof value === "string" && /^[0-9a-f]{64}$/.test(value);

export function isDraftsMessage(value: unknown): value is DraftsMessage {
  if (!record(value) || !isPersonPrint(value.person)) return false;
  switch (value.kind) {
    case "drafts.keep":
      return record(value.drafts);
    case "drafts.restore":
      return true;
    case "drafts.restored":
      return value.drafts === null || record(value.drafts);
    default:
      return false;
  }
}
