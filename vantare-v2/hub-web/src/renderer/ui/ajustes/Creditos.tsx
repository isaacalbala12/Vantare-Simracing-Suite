import { credits as text } from "../../i18n/ajustes.es";
import { Apartado, Fila } from "../kit/Apartado";

/** Lo que exige la licencia del modelo con el que se grabó la voz. */
export function Creditos() {
  return (
    <Apartado title={text.title}>
      <Fila
        id="creditos"
        title={<span lang="en">{text.built}</span>}
        detail={<span lang="en">{text.notice}</span>}
      />
    </Apartado>
  );
}
