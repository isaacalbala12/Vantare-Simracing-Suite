// «En vivo»: la foto de un widget del diseño con los datos del simulador.
import { useQuery } from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";
import type {
  OverlayInstance,
  StudioView,
} from "../../../contract/generated/contract";
import { coreKey, offline, useHost } from "../../app/Host";
import { decodePhoto, type PreviewPhoto } from "./previewPhoto";

export const liveTiming = {
  photo: 1000,
  onTrack: 3000,
  probe: 2000,
  failures: 3,
} as const;

export type LiveEnd = "closed" | "failed";

function useDocumentVisible() {
  const [visible, setVisible] = useState(() => !document.hidden);
  useEffect(() => {
    const read = () => setVisible(!document.hidden);
    document.addEventListener("visibilitychange", read);
    read();
    return () => document.removeEventListener("visibilitychange", read);
  }, []);
  return visible;
}

export function useLivePhoto(item: OverlayInstance, view: StudioView) {
  const { client, issue } = useHost();
  const { data: core = offline } = useQuery({
    queryKey: coreKey,
    queryFn: async () => offline,
    enabled: false,
  });
  const visible = useDocumentVisible();
  const account = core.accountGeneration;
  // En pista sí se puede: solo cambia el ritmo.
  const allowed =
    !!client &&
    !issue &&
    !!account &&
    core.rights === "connected" &&
    core.access.verified &&
    !core.access.blocked &&
    !item.locked &&
    view.state === "ready";
  const [available, setAvailable] = useState(false);
  const [chosen, setChosen] = useState(false);
  const [ended, setEnded] = useState<LiveEnd>();
  const [photo, setPhoto] = useState<PreviewPhoto & { owner: string }>();
  const on = chosen && allowed;
  const owner = `${account}:${item.id}`;
  const revision = useRef(view.revision);
  revision.current = view.revision;
  const onTrack = useRef(core.live);
  onTrack.current = core.live;
  const inFlight = useRef<Promise<void>>(undefined);

  // ¿Hay simulador? Solo se pregunta mientras Studio se ve.
  useEffect(() => {
    if (!client || !allowed) {
      setAvailable(false);
      setChosen(false);
      return;
    }
    if (!visible) return;
    let stopped = false;
    let timer: number | undefined;
    const probe = async () => {
      let next = false;
      try {
        const reply = await client.request({ method: "preview.live" });
        next = reply.method === "preview.live" && reply.value.available;
      } catch {}
      if (stopped) return;
      setAvailable(next);
      timer = window.setTimeout(probe, liveTiming.probe);
    };
    void probe();
    return () => {
      stopped = true;
      window.clearTimeout(timer);
    };
  }, [client, allowed, visible]);

  useEffect(() => {
    if (!chosen || available) return;
    setChosen(false);
    setEnded("closed");
  }, [chosen, available]);

  // Una foto cada vez; la siguiente, solo cuando ha llegado la anterior.
  useEffect(() => {
    if (!client || !on || !visible) return;
    let stopped = false;
    let timer: number | undefined;
    let failures = 0;
    const next = async () => {
      await inFlight.current;
      if (stopped) return;
      const started = Date.now();
      const take = async () => {
        try {
          const reply = await client.request({
            method: "preview.render",
            target: {
              kind: "instance",
              id: item.id,
              baseRevision: revision.current,
            },
            scene: "live",
            scale: "1",
          });
          const decoded = await decodePhoto(reply);
          if (!decoded) throw Error("foto ilegible");
          failures = 0;
          if (!stopped) setPhoto({ ...decoded, owner });
        } catch {
          failures++;
        }
      };
      inFlight.current = take();
      await inFlight.current;
      if (stopped) return;
      if (failures >= liveTiming.failures) {
        setChosen(false);
        setEnded("failed");
        return;
      }
      const pace = onTrack.current ? liveTiming.onTrack : liveTiming.photo;
      timer = window.setTimeout(next, pace - (Date.now() - started));
    };
    void next();
    return () => {
      stopped = true;
      window.clearTimeout(timer);
    };
  }, [client, on, visible, item.id, owner]);

  useEffect(() => {
    if (!on) setPhoto(undefined);
  }, [on]);

  return {
    on,
    available: allowed && available,
    photo: on && photo?.owner === owner ? photo : undefined,
    ended,
    start: () => {
      setEnded(undefined);
      setChosen(true);
    },
    stop: () => {
      setEnded(undefined);
      setChosen(false);
    },
  };
}
