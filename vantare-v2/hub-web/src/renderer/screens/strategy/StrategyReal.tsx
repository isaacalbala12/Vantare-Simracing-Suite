import { useEffect, useState } from "react";
import { useRace } from "../../app/Race";
import type { Client } from "../../bridge/client";
import { StrategyScreen } from "../../ui/strategy/StrategyScreen";
import { circuitFor } from "./circuits";
import type { StrategyClient } from "./useStrategy";
import "./strategy.css";
import "./strategyAmounts.css";

// El circuito se sabe con LMU abierto; si no, es el de la próxima carrera. Si
// ninguno está en la lista, no se adivina: lo elige la persona.
export default function Strategy({
  client,
}: {
  client: StrategyClient & Pick<Client, "request">;
}) {
  const race = useRace();
  const [sim, setSim] = useState<string | null>(null);
  useEffect(() => {
    let active = true;
    client
      .request({ method: "home.get" })
      .then((reply) => {
        if (active && reply.method === "home.get")
          setSim(reply.value.sim.connected ? reply.value.sim.track : null);
      })
      // sin este dato se usa la próxima carrera
      .catch(() => {});
    return () => {
      active = false;
    };
  }, [client]);
  return (
    <StrategyScreen
      client={client}
      known={{
        track: circuitFor(sim) ?? circuitFor(race.next?.series.track),
      }}
    />
  );
}
