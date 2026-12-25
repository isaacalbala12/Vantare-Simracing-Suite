import type { ReactNode } from "react";
import type { PhotoKey } from "../../../contract/photos-bridge";
import { homeText as t } from "../../i18n/home";
import type { MenuEntry } from "../kit";
import { Foto } from "../kit/Foto";
import { FotoMenu } from "../kit/FotoMenu";
import "./home.css";

const decorative = "";

/** La foto grande: título y línea abajo a la izquierda, botones a la derecha. */
export function PhotoHero({
  para,
  nivel,
  track,
  title,
  line,
  menu,
  menuLabel = t.hero.more,
  children,
}: {
  para: PhotoKey;
  nivel?: string;
  track?: string;
  title: string;
  line?: string;
  menu?: MenuEntry[];
  menuLabel?: string;
  children?: ReactNode;
}) {
  return (
    <section className="h-home-hero" aria-label={t.hero.label}>
      <Foto
        para={para}
        ancho={1200}
        alto={420}
        alt={decorative}
        nivel={nivel}
        circuito={track}
      >
        <div className="h-home-hero-row">
          <div className="h-home-hero-text">
            <h2>{title}</h2>
            {line && <p>{line}</p>}
          </div>
          <div className="h-home-hero-actions">{children}</div>
        </div>
      </Foto>
      <FotoMenu para={para} label={menuLabel} items={menu} />
    </section>
  );
}
