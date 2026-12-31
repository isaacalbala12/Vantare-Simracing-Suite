import { Ayuda } from "../../ui/ajustes/Ayuda";
import { Cambios } from "../../ui/ajustes/Cambios";
import { Creditos } from "../../ui/ajustes/Creditos";
import { Hoja } from "../../ui/ajustes/Hoja";
import { Version } from "../../ui/ajustes/Version";

export function Help() {
  return (
    <Hoja>
      <Version />
      <Cambios />
      <Ayuda />
      <Creditos />
    </Hoja>
  );
}
