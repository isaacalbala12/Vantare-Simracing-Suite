import type { AccView } from "../../contract/generated/contract";
import type { MockContext, MockHandler } from "../context";

const off: AccView = {
  state: "off",
  reason: null,
  gameOpen: false,
  port: true,
  password: true,
};
const on: AccView = {
  ...off,
  state: "byVantare",
  port: false,
  password: false,
};
/** Escenas `acc-…`; en las demás no hay ACC y no se enseña nada. */
const scenes: Record<string, AccView> = {
  "acc-off": off,
  "acc-abierto": { ...off, gameOpen: true },
  "acc-activado": on,
  "acc-ya": { ...on, state: "already" },
  "acc-bloqueado": {
    ...off,
    state: "blocked",
    reason: "readOnly",
    port: false,
    password: false,
  },
};

export function create(context: MockContext): MockHandler {
  let view = scenes[context.sceneName] ?? { ...on, state: "absent" };
  return (message) => {
    if (message.kind !== "request") return undefined;
    const { id, request } = message;
    if (
      request.method !== "acc.get" &&
      request.method !== "acc.enable" &&
      request.method !== "acc.disable"
    )
      return undefined;
    if (request.method === "acc.enable") view = on;
    if (request.method === "acc.disable") view = off;
    return {
      kind: "response",
      id,
      result: { method: request.method, value: view },
    };
  };
}
