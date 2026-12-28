import { useAcc } from "../app/AccState";

/** Una frase sobre ACC, solo para quien lo tiene instalado. */
export function AccNote({ text }: { text: string }) {
  const { view } = useAcc();
  return view ? <p className="v-acc-note">{text}</p> : null;
}
