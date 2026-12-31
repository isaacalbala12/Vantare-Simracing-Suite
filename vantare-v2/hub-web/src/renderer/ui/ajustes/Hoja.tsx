import type { ReactNode } from "react";
import { comun } from "../../i18n/ajustes.es";
import { Button } from "../Button";
import { Apartado, Fila } from "../kit/Apartado";
import type { Ajustes } from "./useAjustes";
import "./ajustes.css";

/** La columna de una página de Ajustes. */
export function Hoja({ children }: { children: ReactNode }) {
  return <div className="h-ajustes v-ajustes">{children}</div>;
}

/** Lo que afecta a toda la página: archivo ilegible o un cambio sin guardar. */
export function EstadoAjustes({
  state,
}: {
  state: Pick<
    Ajustes,
    "view" | "error" | "pending" | "retry" | "discard"
  > & { failed?: Ajustes["failed"] };
}) {
  if (state.view?.protected)
    return (
      <Apartado>
        <Fila bad title={comun.protected} detail={comun.protectedHelp}>
          <Button variant="primary" onClick={state.discard}>
            {comun.reload}
          </Button>
        </Fila>
      </Apartado>
    );
  // Un fallo que no salió de esta página (el zoom, por ejemplo).
  if (state.error && !state.failed)
    return (
      <Apartado>
        <Fila bad title={comun.unsaved}>
          <Button onClick={state.retry} busy={state.pending}>
            {comun.retry}
          </Button>
          <Button onClick={state.discard} disabled={state.pending}>
            {comun.discard}
          </Button>
        </Fila>
      </Apartado>
    );
  if (state.view?.warning)
    return (
      <Apartado>
        <Fila bad title={comun.warning} detail={comun.warningHelp} />
      </Apartado>
    );
  return null;
}
