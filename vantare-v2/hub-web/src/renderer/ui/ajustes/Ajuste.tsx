import { type ReactNode, useEffect, useRef } from "react";
import { comun } from "../../i18n/ajustes.es";
import { Fila } from "../kit/Apartado";
import { shake } from "../kit/motion";

/** Lo que acaba de pasar, junto a los botones. */
export function Aviso({ children }: { children: ReactNode }) {
  return (
    <span className="v-ajustes-live" role="status">
      {children}
    </span>
  );
}

/** Una fila de ajuste. Si no se pudo guardar, lo dice ella y se sacude. */
export function Ajuste({
  id,
  title,
  detail,
  failed = false,
  bad = false,
  hideTitle = false,
  children,
}: {
  id: string;
  title: ReactNode;
  detail?: ReactNode;
  failed?: boolean;
  bad?: boolean;
  hideTitle?: boolean;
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
        title={hideTitle ? <span className="v-sr-only">{title}</span> : title}
        detail={failed ? <span role="alert">{comun.notSaved}</span> : detail}
      >
        {children}
      </Fila>
    </div>
  );
}
