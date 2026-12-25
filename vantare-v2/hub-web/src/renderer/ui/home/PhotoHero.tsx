import { type ReactNode, useState } from "react";
import type { PhotoKey } from "../../../contract/photos-bridge";
import { homeText as t } from "../../i18n/home";
import { MenuButton, type MenuEntry } from "../kit";
import { Foto } from "../kit/Foto";
import { FotoPicker } from "../kit/FotoPicker";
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
  const [picking, setPicking] = useState(false);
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
      <div className="h-home-hero-menu">
        <MenuButton
          label={menuLabel}
          size="sm"
          align="end"
          chevron={false}
          mark="…"
          items={[
            ...(menu ?? []),
            {
              id: "photo",
              label: t.hero.photo,
              icon: "eye",
              onSelect: () => setPicking(true),
            },
          ]}
        />
      </div>
      <FotoPicker
        para={para}
        open={picking}
        onClose={() => setPicking(false)}
      />
    </section>
  );
}
