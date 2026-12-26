import { useEffect, useState } from "react";
import { useUi } from "../../app/UiState";
import type { Client } from "../../bridge/client";
import type { OverlayCheck } from "../../ui/strategy/BeforeStart";

// Lee los diseños de Studio una vez: para cambiarlos hay que salir de aquí.
export function useOverlayCheck(
  client: Pick<Client, "request">,
): OverlayCheck | undefined {
  const navigate = useUi((state) => state.navigate);
  const remember = useUi((state) => state.rememberStudio);
  const [found, setFound] = useState<{
    state: OverlayCheck["state"];
    id?: string;
  }>();
  useEffect(() => {
    let active = true;
    client
      .request({ method: "studio.get" })
      .then((reply) => {
        if (!active || reply.method !== "studio.get") return;
        // sin ningún diseño todavía, no está colocado; si no se puede leer, no
        // se sabe y no se dice nada
        if (reply.value.state === "missing") return setFound({ state: "none" });
        if (reply.value.state !== "ready") return;
        const mine = reply.value.instances.filter(
          (item) => item.kind === "fuel-strategy",
        );
        const shown = mine.find((item) => item.visible && item.showIn.race);
        setFound({
          state: shown ? "placed" : mine.length ? "hidden" : "none",
          id: mine[0]?.id,
        });
      })
      .catch(() => {});
    return () => {
      active = false;
    };
  }, [client]);
  return (
    found && {
      state: found.state,
      openStudio: () => {
        if (found.id) remember(found.id);
        navigate("studio");
      },
    }
  );
}
