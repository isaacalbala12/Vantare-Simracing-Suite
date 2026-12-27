import { Loaded, Loader } from "../../app/Loaded";
import { engineer as text } from "../../i18n/engineer.es";
import { Loading } from "../../ui/kit/State";

// Se carga al abrir la sección, nunca al arrancar. Quién la ve lo decide
// `visible` en app/navigation: el armazón no llega aquí sin ese derecho.
const engineer = new Loader(
  async () => (await import("../../ui/engineer/Engineer")).default,
);

export default function Screen() {
  return (
    <Loaded
      loader={engineer}
      props={{}}
      fallback={<Loading label={text.loading} />}
    />
  );
}
