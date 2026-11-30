import type { AnalysisRecordingStatus } from "../../contract/generated/analysis";

/** Issue 2916: the recording the Core stopped because saving failed, identified
 * by its start time. The status only describes the latest recording, so nothing
 * older ever comes back through it. A normal finish, losses under load and a cut
 * close (`finishTimeout`) are not this. */
export function stoppedByError(
  status: AnalysisRecordingStatus | null | undefined,
) {
  return status?.cause === "writerDown" && status.state !== "recording"
    ? status.startedAtMs
    : undefined;
}

// The host stores no dismissed notices, so this window's storage keeps the last
// one. If storage fails, the dismissal only lasts while the window is open.
const key = "vantare.analysis.recording-stopped.dismissed";

export function dismissedStop() {
  try {
    const value = localStorage.getItem(key);
    return value === null ? undefined : Number(value);
  } catch {
    return undefined;
  }
}

export function rememberDismissedStop(startedAtMs: number) {
  try {
    localStorage.setItem(key, String(startedAtMs));
  } catch {
    // Dismissed for this window only.
  }
}
