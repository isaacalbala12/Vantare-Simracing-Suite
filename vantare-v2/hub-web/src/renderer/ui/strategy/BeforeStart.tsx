import { strategy as t } from "../../i18n/strategy";
import { Button } from "../Button";
import { Apartado, Fila } from "../kit/Apartado";

// El overlay «Llego o no llego» en los diseños guardados; `hidden`, puesto pero
// sin verse en carrera. Sin dato no hay fila.
export type OverlayCheck = {
  state: "placed" | "hidden" | "none";
  openStudio: () => void;
};

const b = t.calc.before;
const decimals = new Intl.NumberFormat("es-ES", { maximumFractionDigits: 2 });

// Lo que mirar con el plan aceptado antes de salir a pista.
export function BeforeStart({
  overlay,
  reserveLaps,
  changeReserve,
  disabled,
}: {
  overlay?: OverlayCheck;
  reserveLaps?: number;
  // la reserva se cambia en Datos: aquí solo se enseña
  changeReserve: () => void;
  disabled: boolean;
}) {
  if (!overlay && reserveLaps === undefined) return null;
  return (
    <div className="strategy-before">
      <Apartado title={b.title}>
        {overlay && (
          <Fila title={b.overlay} detail={b.overlayState[overlay.state]}>
            {overlay.state !== "placed" && (
              <Button size="sm" onClick={overlay.openStudio}>
                {overlay.state === "none" ? b.place : b.openStudio}
              </Button>
            )}
          </Fila>
        )}
        {reserveLaps !== undefined && (
          <Fila
            title={b.reserve}
            detail={b.reserveValue(reserveLaps, decimals.format(reserveLaps))}
          >
            <Button size="sm" disabled={disabled} onClick={changeReserve}>
              {b.changeReserve}
            </Button>
          </Fila>
        )}
      </Apartado>
    </div>
  );
}
