import { type ReactNode, useEffect, useRef } from "react";
import { comun } from "../../i18n/ajustes.es";
import { Fila } from "../kit/Apartado";
import { shake } from "../kit/motion";

/** Una fila de ajuste. Si no se pudo guardar, lo dice ella y se sacude. */
export function Ajuste({
  id,
  title,
  detail,
  failed = false,
  bad = false,
  children,
}: {
  id: string;
  title: ReactNode;
  detail?: ReactNode;
  failed?: boolean;
  bad?: boolean;
  children?: ReactNode;
}) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const row = ref.current?.firstElementChild;
    if (failed && row instanceof HTMLElement) shake(row);
  }, [failed]);
  return (
    <div ref={ref} data-fallo={failed || undefined}>
      <Fila
        id={id}
        bad={failed || bad}
        title={title}
        detail={failed ? <span role="alert">{comun.notSaved}</span> : detail}
      >
        {children}
      </Fila>
    </div>
  );
}
