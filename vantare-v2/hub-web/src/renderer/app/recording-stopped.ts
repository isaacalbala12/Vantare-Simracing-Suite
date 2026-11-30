import type { AnalysisRecordingStatus } from "../../contract/generated/analysis";

/** Issue 2916: the recordings the Core stopped because saving failed, each
 * identified by its start time: the latest one and, after Vantare or the PC
 * restarted, the one before it (`previous`). The same recording counts once. A
 * normal finish, losses under load and a cut close (`finishTimeout`) are not
 * this. */
export function stoppedByError(
  status: AnalysisRecordingStatus | null | undefined,
) {
  const stops = new Set<number>();
  if (status?.cause === "writerDown" && status.state !== "recording")
    stops.add(status.startedAtMs);
  if (status?.previous?.cause === "writerDown")
    stops.add(status.previous.startedAtMs);
  return [...stops];
}

// The host stores no dismissed notices, so this window's storage keeps those of
// the last dismissal. If storage fails, it only lasts while the window is open.
const key = "vantare.analysis.recording-stopped.dismissed";

export function dismissedStops() {
  try {
    return localStorage.getItem(key)?.split(",").map(Number) ?? [];
  } catch {
    return [];
  }
}

export function rememberDismissedStops(startedAtMs: readonly number[]) {
  try {
    localStorage.setItem(key, startedAtMs.join(","));
  } catch {
    // Dismissed for this window only.
  }
}
