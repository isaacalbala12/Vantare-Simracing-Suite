import type { ReactNode } from "react";
import type { PhotoKey } from "../../../contract/photos-bridge";
import { Foto } from "../kit/Foto";
import "./home.css";

const decorative = "";

/** La franja corta: lo que falta antes de salir o lo que se está abriendo. */
export function Strip({
  title,
  rows,
}: {
  title: string;
  rows: { id: string; row: ReactNode }[];
}) {
  return (
    <section className="h-home-strip" aria-label={title}>
      <h2>{title}</h2>
      <ul>
        {rows.map(({ id, row }) => (
          <li key={id}>{row}</li>
        ))}
      </ul>
    </section>
  );
}

export interface RaceCard {
  id: string;
  para: PhotoKey;
  nivel: string;
  circuito: string;
  title: string;
  detail: string;
  onOpen: () => void;
  action: ReactNode;
}
/** «Después»: tarjetas con foto, o lo que haya que decir si no hay. */
export function After({
  title,
  zone,
  cards,
  children,
}: {
  title: string;
  zone?: string;
  cards: RaceCard[];
  children?: ReactNode;
}) {
  return (
    <section className="h-home-after" aria-label={title}>
      <header>
        <h2>{title}</h2>
        {zone && <small>{zone}</small>}
      </header>
      {cards.length ? (
        <ul>
          {cards.map((card) => (
            <li key={card.id}>
              <button type="button" onClick={card.onOpen}>
                <span className="h-home-card-photo">
                  <Foto
                    para={card.para}
                    ancho={380}
                    alto={150}
                    alt={decorative}
                    nivel={card.nivel}
                    circuito={card.circuito}
                  />
                </span>
                <b>{card.title}</b> <small>{card.detail}</small>
              </button>
              {card.action}
            </li>
          ))}
        </ul>
      ) : (
        children
      )}
    </section>
  );
}
