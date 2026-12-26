import { lazy, Suspense } from "react";
import { engineer as text } from "../../i18n/engineer.es";
import { Loading } from "../../ui/kit/State";

// Se carga al abrir la sección, nunca al arrancar. Quién la ve lo decide
// `visible` en app/navigation: el armazón no llega aquí sin ese derecho.
const Engineer = lazy(() => import("../../ui/engineer/Engineer"));

export default function Screen() {
  return (
    <Suspense fallback={<Loading label={text.loading} />}>
      <Engineer />
    </Suspense>
  );
}
