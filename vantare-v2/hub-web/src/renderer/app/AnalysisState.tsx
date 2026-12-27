import { useQuery } from "@tanstack/react-query";
import { useEffect, useMemo, useSyncExternalStore } from "react";
import { AnalysisController } from "./AnalysisController";
import { coreKey, offline, useHost } from "./Host";
export function useAnalysis() {
  const { client } = useHost();
  const { data: core = offline } = useQuery({
    queryKey: coreKey,
    enabled: false,
    queryFn: async () => offline,
  });
  const allowed =
    core.access.verified && !core.access.blocked && core.access.analysis;
  const controller = useMemo(
    () => (client && allowed ? new AnalysisController(client) : undefined),
    [client, allowed],
  );
  useEffect(() => {
    if (!controller) return;
    let closing = false;
    const visibility = () =>
      controller.setRecordingStatusVisible(!document.hidden && !closing);
    const stop = () => {
      closing = true;
      controller.stopRecordingStatus();
    };
    const unsubscribe = client?.listen?.((message) => {
      if (message.kind === "closeRequested") stop();
    });
    const revoke = client?.onCloseVeto?.(() => {
      closing = false;
      visibility();
    });
    visibility();
    controller.load();
    document.addEventListener("visibilitychange", visibility);
    window.addEventListener("pagehide", stop);
    return () => {
      document.removeEventListener("visibilitychange", visibility);
      window.removeEventListener("pagehide", stop);
      unsubscribe?.();
      revoke?.();
      controller.dispose();
    };
  }, [client, controller]);
  const snapshot = useSyncExternalStore(
    controller?.subscribe ?? noop,
    controller?.snapshot ?? emptySnapshot,
  );
  return { ...snapshot, controller, access: core.access };
}
const empty = {
  rows: [],
  inspections: {},
  rowErrors: {},
  loading: false,
  opening: false,
};
const emptySnapshot = () => empty;
const noop = () => () => {};
