import { type ReactNode, useState } from "react";
import {
  type PhotoKey,
  photoUrl,
  photoWidth,
} from "../../../contract/photos-bridge";
import { trazado } from "./circuito";
import { usePhoto } from "./fotos-store";
import "./foto.css";

/**
 * La foto de una serie o un perfil, con velo para escribir encima en blanco. Sin
 * foto (o si falla) queda el dibujo del circuito sobre el color de la serie y,
 * sin circuito, solo el color. Llena el hueco que le dé quien la coloca.
 */
export function Foto({
  para,
  ancho,
  alto,
  alt,
  circuito,
  nivel,
  children,
}: {
  para: PhotoKey;
  /** Ancho y alto a los que se pinta, en píxeles CSS. */
  ancho: number;
  alto: number;
  /** Vacío si lo de alrededor ya dice qué es: entonces es solo adorno. */
  alt: string;
  /** Nombre del circuito tal como lo da el calendario o el juego. */
  circuito?: string;
  /** Nivel de la serie: da el color de fondo. */
  nivel?: string;
  /** Lo que se lee encima. */
  children?: ReactNode;
}) {
  const shown = usePhoto(para);
  const [failed, setFailed] = useState<string>();
  // La foto recorta a lo ancho o a lo alto: se pide para el lado que manda.
  const painted = Math.max(ancho, (alto * 16) / 9);
  const source = shown?.id
    ? photoUrl(shown.id, photoWidth(painted * window.devicePixelRatio))
    : undefined;
  const photo = source && source !== failed ? source : undefined;
  const track = photo ? undefined : trazado(circuito);
  return (
    <div
      className="h-foto"
      data-nivel={nivel}
      {...(!photo && alt ? { role: "img", "aria-label": alt } : {})}
    >
      {photo ? (
        <img
          src={photo}
          alt={alt}
          width={ancho}
          height={alto}
          loading="lazy"
          decoding="async"
          onError={() => setFailed(photo)}
        />
      ) : (
        track && (
          <svg viewBox={track.viewBox} aria-hidden="true">
            <path d={track.path} />
          </svg>
        )
      )}
      <div className="h-foto-velo">{children}</div>
    </div>
  );
}
