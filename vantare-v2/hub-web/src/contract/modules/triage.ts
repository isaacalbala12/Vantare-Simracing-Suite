import { isTriagePreview, isTriageRequest } from "../triage-validation";
import { exact } from "../validation-common";

export { triageMethods as methods } from "../generated/triage";
export const isRequest = isTriageRequest;
export function isReply(value: Record<string, unknown>) {
  return (
    exact(value, ["method", "value"]) &&
    value.method === "triage.prepare" &&
    isTriagePreview(value.value)
  );
}
export function isError(_value: Record<string, unknown>) {
  return false;
}
export function isEvent(_value: Record<string, unknown>) {
  return false;
}
