import { accMethods } from "../generated/acc";
import { exact, oneOf, record } from "../validation-common";

export { accMethods as methods } from "../generated/acc";
export function isRequest(value: Record<string, unknown>): boolean {
  return exact(value, ["method"]);
}
export function isReply(value: Record<string, unknown>): boolean {
  const view = value.value;
  return (
    oneOf(value.method, accMethods) &&
    exact(value, ["method", "value"]) &&
    record(view) &&
    exact(view, ["state", "reason", "gameOpen", "port", "password"]) &&
    oneOf(view.state, ["absent", "off", "byVantare", "already", "blocked"]) &&
    (view.reason === null ||
      oneOf(view.reason, [
        "noFolder",
        "unreadable",
        "link",
        "readOnly",
        "tooLarge",
        "copy",
      ])) &&
    typeof view.gameOpen === "boolean" &&
    typeof view.port === "boolean" &&
    typeof view.password === "boolean"
  );
}
export function isError(_value: Record<string, unknown>): boolean {
  return false;
}
export function isEvent(_value: Record<string, unknown>): boolean {
  return false;
}
