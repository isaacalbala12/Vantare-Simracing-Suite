import { QueryClientContext } from "@tanstack/react-query";
import { useContext } from "react";
import { useAcc } from "../app/AccState";

function Note({ text }: { text: string }) {
  const { view } = useAcc();
  return view ? <p className="v-acc-note">{text}</p> : null;
}

/** Una frase sobre ACC, solo para quien lo tiene instalado. */
export function AccNote({ text }: { text: string }) {
  // Una pantalla montada suelta, sin caché de consultas, no lleva la nota.
  return useContext(QueryClientContext) ? <Note text={text} /> : null;
}
