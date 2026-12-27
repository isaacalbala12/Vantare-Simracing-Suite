import type { MockContext, MockHandler } from "../context";
import { createTriageMock } from "../triage";
export function create(context: MockContext): MockHandler {
  const reply = createTriageMock(context.sceneName, context.core);
  return (value) =>
    value.kind === "request" && value.request.method === "triage.prepare"
      ? reply(value.id, value.request)
      : undefined;
}
