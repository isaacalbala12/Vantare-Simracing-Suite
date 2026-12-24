import { skipToken, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef, useState, useSyncExternalStore } from "react";
import type {
  CanvasView,
  CoreStatus,
  HomeLayoutView,
  StudioView,
} from "../../../contract/generated/contract";
import { coreKey, homePhotosKey, offline, useHost } from "../../app/Host";
import {
  decodePhoto,
  type PreviewPhoto,
  previewAuthority,
} from "../studio/previewPhoto";
import { previewFingerprint } from "../studio/usePreviewPhoto";

type RetainedPhotos = {
  visit: symbol;
  key: string;
  photos: Map<string, PreviewPhoto>;
};
type Snapshot = StudioView & { canvas: CanvasView };
export type HomePhotos = {
  snapshot: Snapshot;
  photos: Map<string, PreviewPhoto>;
};
// Seen one at a time and kept by the host; beyond this the drawing is enough.
const maxPhotos = 24;

function useDocumentVisible() {
  return useSyncExternalStore(
    (changed) => {
      document.addEventListener("visibilitychange", changed);
      return () => document.removeEventListener("visibilitychange", changed);
    },
    () => !document.hidden,
  );
}

export function useHomePhotos(
  layout: HomeLayoutView | undefined,
): HomePhotos | undefined {
  const { client, issue } = useHost();
  const cache = useQueryClient();
  const { data: core = offline } = useQuery<CoreStatus>({
    queryKey: coreKey,
    queryFn: skipToken,
  });
  const account = core.accountGeneration;
  const allowed = !!client && !issue && previewAuthority(core, account);
  const count = layout?.state === "ready" ? layout.widgets.length : 0;
  const eligible = count > 0 && count <= maxPhotos;
  const layoutKey =
    eligible && layout
      ? JSON.stringify([
          layout.width,
          layout.height,
          layout.widgets.map(({ kind, x, y, w, h, opacity }) => [
            kind,
            x,
            y,
            w,
            h,
            opacity,
          ]),
        ])
      : undefined;
  const kinds = eligible
    ? layout?.widgets.map(({ kind }) => kind).join(",")
    : undefined;
  const hasLayout = layout !== undefined;
  const started = useRef<string>(undefined);
  // A Hub opened to the tray, or behind the game, asks when it is first seen.
  const seen = useDocumentVisible() || !!started.current;
  const [complete, setComplete] = useState<{
    key: string;
    layoutKey: string;
    snapshot: Snapshot;
  }>();

  useEffect(() => {
    if (!layoutKey || (started.current && started.current !== layoutKey)) {
      if (hasLayout || started.current)
        cache.removeQueries({ queryKey: homePhotosKey, exact: true });
      return;
    }
    if (!allowed || !client || !seen || started.current) return;
    started.current = layoutKey;
    // The only retained set lives with the renderer's existing QueryClient.
    // An empty slot also lets the existing core handler revoke in-flight work.
    cache.setQueryDefaults(homePhotosKey, { gcTime: Infinity });
    const visit = Symbol();
    cache.setQueryData<RetainedPhotos>(homePhotosKey, (prior) => ({
      key: prior?.key ?? "",
      photos: prior?.photos ?? new Map(),
      visit,
    }));
    let active = true;
    const staged = new Map<string, PreviewPhoto>();
    const valid = () =>
      active &&
      cache.getQueryData<RetainedPhotos>(homePhotosKey)?.visit === visit &&
      previewAuthority(cache.getQueryData<CoreStatus>(coreKey), account);

    void (async () => {
      try {
        const reply = await client.request({ method: "studio.get" });
        if (!valid() || reply.method !== "studio.get") return;
        // Home only draws what the driver sees on track.
        const value = {
          ...reply.value,
          instances: reply.value.instances.filter(({ visible }) => visible),
        };
        if (
          value.state !== "ready" ||
          !value.canvas ||
          value.instances.map(({ kind }) => kind).join(",") !== kinds
        ) {
          cache.removeQueries({ queryKey: homePhotosKey, exact: true });
          return;
        }
        const snapshot = { ...value, canvas: value.canvas };
        const key = JSON.stringify([
          account,
          snapshot.instances.map((item) => [item.id, previewFingerprint(item)]),
        ]);
        const prior = cache.getQueryData<RetainedPhotos>(homePhotosKey);
        // A widget left without a photo gets another chance on the next visit.
        if (
          prior?.key === key &&
          prior.photos.size === snapshot.instances.length
        ) {
          setComplete({ key, layoutKey, snapshot });
          return;
        }
        cache.setQueryData<RetainedPhotos>(homePhotosKey, {
          key: "",
          photos: new Map(),
          visit,
        });
        for (const item of snapshot.instances) {
          if (!valid()) return;
          const photo = await client
            .request({
              method: "preview.render",
              target: {
                kind: "instance",
                id: item.id,
                baseRevision: snapshot.revision,
              },
              scene: "demo",
              scale: "1",
            })
            .then((response) => (valid() ? decodePhoto(response) : undefined))
            // Only this widget keeps its drawing.
            .catch(() => undefined);
          if (!valid()) return;
          if (photo) staged.set(item.id, photo);
        }
        if (!staged.size) return;
        cache.setQueryData<RetainedPhotos>(homePhotosKey, {
          key,
          photos: new Map(staged),
          visit,
        });
        setComplete({ key, layoutKey, snapshot });
      } catch {
        // Without Studio every widget keeps its drawing until the next visit.
      } finally {
        staged.clear();
      }
    })();
    return () => {
      active = false;
      staged.clear();
    };
  }, [account, allowed, cache, client, hasLayout, kinds, layoutKey, seen]);

  if (!allowed || !complete || complete.layoutKey !== layoutKey) return;
  const retained = cache.getQueryData<RetainedPhotos>(homePhotosKey);
  if (retained?.key === complete.key)
    return { snapshot: complete.snapshot, photos: retained.photos };
}
