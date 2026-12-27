import type {
  CoreStatus,
  HostToUi,
  Request,
  TriageItem,
} from "../contract/generated/contract";
import { testingIdLimits } from "../contract/generated/contract";

/** Registro de muestra, como lo escribe el núcleo. */
export const mockLog = (sequence: number, items: readonly TriageItem[]) =>
  JSON.stringify(
    {
      p_id: `15350000-0000-0000-0000-${sequence.toString(16).padStart(12, "0")}`,
      p_channel: "nightly",
      p_title: "[contenido retirado por privacidad]",
      p_body: "[contenido retirado por privacidad]",
      p_context: {
        app_version: "0.0.0",
        app_channel: "nightly",
        game: "none",
        game_version: null,
        system: {},
        telemetry_summary: null,
        posthog_session_id: null,
        consent: {
          version: "triage-v2",
          items: items.map((item) =>
            item === "session" ? "telemetry_summary" : item,
          ),
          accepted_at: "2026-11-10T12:00:00Z",
        },
      },
      p_attachments: [],
    },
    null,
    2,
  );

export function createTriageMock(scene: string, core: CoreStatus) {
  let sequence = 0;
  let busy = scene === "testing-tester-triage-busy";
  return (
    id: number,
    request: Extract<Request, { method: "triage.prepare" }>,
  ): HostToUi => {
    const fail = (
      kind: "denied" | "coreUnavailable" | "rejected" | "busy",
    ): HostToUi => ({ kind: "failure", id, error: { kind } });
    if (!core.access.verified || core.access.blocked || !core.access.tester)
      return fail("denied");
    if (core.services !== "connected" || scene.endsWith("-offline"))
      return fail("coreUnavailable");
    if (busy) {
      busy = false;
      return fail("busy");
    }
    if (!request.consent) return fail("rejected");
    sequence++;
    return {
      kind: "response",
      id,
      result: {
        method: request.method,
        value: {
          id: sequence.toString(16).padStart(testingIdLimits.previewId, "0"),
          payload: mockLog(sequence, request.selection.items),
        },
      },
    };
  };
}
