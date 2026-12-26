import type { PhotoKey } from "../../../contract/photos-bridge";
import { homeText as t } from "../../i18n/home";
import { circuit } from "../../i18n/race";
import { trazado } from "../kit/circuito";
import { Foto } from "../kit/Foto";
import { usePhoto } from "../kit/fotos-store";
import "./home.css";

const decorative = "";

export interface Art {
  para: PhotoKey;
  nivel?: string;
  track?: string;
}
/**
 * El trazado ajustado a su hueco: los dibujos comparten un lienzo apaisado y
 * dentro de él quedan pequeños.
 */
function Trace({ path }: { path: string }) {
  const numbers = path.match(/-?\d+(?:\.\d+)?/gu)?.map(Number) ?? [];
  const xs = numbers.filter((_, index) => index % 2 === 0);
  const ys = numbers.filter((_, index) => index % 2 === 1);
  const x = Math.min(...xs) - 4;
  const y = Math.min(...ys) - 4;
  return (
    <svg
      viewBox={`${x} ${y} ${Math.max(...xs) - x + 4} ${Math.max(...ys) - y + 4}`}
      aria-hidden="true"
    >
      <path d={path} />
    </svg>
  );
}
/** Tu captura si la hay; si no, el trazado; si no, nada. */
export function useArt({ para, track }: Art) {
  const photo = usePhoto(para);
  return photo?.id ? "photo" : trazado(track) ? "trace" : undefined;
}
/** El circuito, de borde a borde. `facts` queda para tus marcas en él. */
export function CircuitPanel({
  art,
  kind,
  named,
  facts,
}: {
  art: Art;
  kind: "photo" | "trace";
  /** Sin nombre cuando ya va en grande. */
  named: boolean;
  facts?: { label: string; value: string }[];
}) {
  const name = named && art.track ? circuit(art.track).name : "";
  const drawing = kind === "trace" ? trazado(art.track) : undefined;
  return (
    <aside className="h-home-circuit" aria-label={t.circuit} data-kind={kind}>
      <div className="h-home-pic" data-kind={kind}>
        {drawing ? (
          <Trace path={drawing.path} />
        ) : (
          <Foto para={art.para} ancho={360} alto={480} alt={t.captured} />
        )}
      </div>
      {(name || facts) && (
        <div className="h-home-facts">
          {name && <p>{name}</p>}
          {facts && (
            <dl>
              {facts.map((fact) => (
                <div key={fact.label}>
                  <dt>{fact.label}</dt>
                  <dd>{fact.value}</dd>
                </div>
              ))}
            </dl>
          )}
        </div>
      )}
    </aside>
  );
}
/** El dibujo pequeño de una fila. */
export function Thumb({ art }: { art: Art }) {
  const photo = usePhoto(art.para);
  const drawing = trazado(art.track);
  return (
    <span className="h-home-thumb">
      {photo?.id ? (
        <Foto para={art.para} ancho={48} alto={40} alt={decorative} />
      ) : (
        drawing && <Trace path={drawing.path} />
      )}
    </span>
  );
}
