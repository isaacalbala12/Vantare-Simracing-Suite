import { useEffect, useState } from "react";
import type { HomeView } from "../../../contract/generated/contract";
import { useRace } from "../../app/Race";
import type { Client } from "../../bridge/client";
import { StrategyScreen } from "../../ui/strategy/StrategyScreen";
import { circuitFor } from "./circuits";
import "./strategy.css";
import "./strategyAmounts.css";
import { useOverlayCheck } from "./useOverlayCheck";

type Hub = Pick<Client, "request" | "listen" | "subscribe">;

// El circuito se sabe con LMU abierto; si no, es el de la próxima carrera. Si el
// nombre no está en la lista no se adivina: lo elige la persona.
export default function Strategy({ client }: { client: Hub }) {
  const race = useRace();
  const playing = usePlayingTrack(client);
  const overlay = useOverlayCheck(client);
  return (
    <StrategyScreen
      client={client}
      overlay={overlay}
      known={{ track: circuitFor(playing ?? race.next?.series.track) }}
    />
  );
}

// El circuito del juego abierto, al día; `null` si no se sabe.
function usePlayingTrack(client: Hub) {
  const [track, setTrack] = useState<string | null>(null);
  useEffect(() => {
    let active = true;
    let received = false;
    const read = (sim: HomeView["sim"]) =>
      setTrack(sim.connected ? sim.track : null);
    const off = client.listen((message) => {
      if (message.kind !== "event" || message.event.topic !== "home") return;
      received = true;
      read(message.event.value.sim);
    });
    const unsubscribe = client.subscribe("home");
    client
      .request({ method: "home.get" })
      .then((reply) => {
        if (active && !received && reply.method === "home.get")
          read(reply.value.sim);
      })
      // sin este dato se usa la próxima carrera
      .catch(() => {});
    return () => {
      active = false;
      unsubscribe();
      off();
    };
  }, [client]);
  return track;
}
