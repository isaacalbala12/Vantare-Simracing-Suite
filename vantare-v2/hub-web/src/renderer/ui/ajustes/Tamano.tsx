import { zoomLevels } from "../../../contract/generated/contract";
import { appearance as text } from "../../i18n/ajustes.es";
import { Segmented } from "../Forms";
import { useWindowZoomLimit } from "../window-zoom";

/** El tamaño de todo. Lo que no cabe en esta ventana no se puede elegir. */
export function Tamano({
  value,
  disabled,
  pending = false,
  onChange,
}: {
  value: number;
  disabled: boolean;
  pending?: boolean;
  onChange: (value: (typeof zoomLevels)[number]) => void;
}) {
  const limit = useWindowZoomLimit();
  return (
    <Segmented
      label={text.zoom}
      options={zoomLevels.map((level) => ({
        value: String(level),
        label: `${level} %`,
        disabled: level > limit,
      }))}
      value={String(value)}
      disabled={disabled}
      pending={pending}
      onChange={(next) => {
        const level = zoomLevels.find((item) => String(item) === next);
        if (level) onChange(level);
      }}
    />
  );
}

/** Si lo guardado no cabe, a cuánto se está viendo. */
export function useTamanoVisto(value: number) {
  const limit = useWindowZoomLimit();
  return value > limit
    ? text.zoomSeen(Number(limit.toFixed(1)).toLocaleString("es-ES"))
    : undefined;
}
