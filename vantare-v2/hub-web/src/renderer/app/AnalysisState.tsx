import { useQuery } from "@tanstack/react-query";
import { useEffect, useMemo, useSyncExternalStore } from "react";
import {
  AnalysisController,
  type AnalysisSnapshot,
  keepable,
} from "./AnalysisController";
import { coreKey, offline, useHost } from "./Host";
import { useMemory } from "./kept";
export function useAnalysis() {
  const { client } = useHost();
  const { data: core = offline } = useQuery({
    queryKey: coreKey,
    enabled: false,
    queryFn: async () => offline,
  });
  const allowed =
    core.access.verified && !core.access.blocked && core.access.analysis;
  const memory = useMemory();
  const epoch = useSyncExternalStore(memory.subscribe, memory.epoch);
  const controller = useMemo(
    () =>
      client && allowed && epoch === memory.epoch()
        ? new AnalysisController(
            client,
            globalThis,
            memory.get<AnalysisSnapshot>(key),
          )
        : undefined,
    [client, allowed, memory, epoch],
  );
  // Sin permiso se olvida.
  useEffect(() => {
    if (core.access.verified && !allowed) memory.delete(key);
  }, [core.access.verified, allowed, memory]);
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
      const last = keepable(controller.snapshot());
      // Cambiada la persona, lo suyo ya no se guarda.
      if (last && epoch === memory.epoch()) memory.set(key, last);
      controller.dispose();
    };
  }, [client, controller, memory, epoch]);
  const snapshot = useSyncExternalStore(
    controller?.subscribe ?? noop,
    controller?.snapshot ?? emptySnapshot,
  );
  return { ...snapshot, controller, access: core.access };
}
const key = "analysis.snapshot";
const empty = {
  rows: [],
  inspections: {},
  rowErrors: {},
  loading: false,
  opening: false,
};
const emptySnapshot = () => empty;
const noop = () => () => {};
