import type { ReactNode } from "react";
import { Glyph, type GlyphName } from "../../assets/icons/Glyph";
import { MenuButton, type MenuEntry } from "../kit";
import { type Art, Thumb } from "./Circuit";
import { useFlip } from "./motion";
import "./home.css";

/** Las dos columnas de debajo, siempre iguales. */
export function Lower({ children }: { children: ReactNode }) {
  const ref = useFlip<HTMLDivElement>();
  return (
    <div className="h-home-low" ref={ref}>
      {children}
    </div>
  );
}
export function Column({
  title,
  tag,
  empty,
  rows,
}: {
  title: string;
  tag?: string;
  /** Lo que se dice cuando no hay filas. */
  empty?: ReactNode;
  rows: ReactNode[];
}) {
  return (
    <section aria-label={title}>
      <header>
        <h2>{title}</h2>
        {tag && <small>{tag}</small>}
      </header>
      {rows.length ? (
        <ul>{rows}</ul>
      ) : (
        <div className="h-home-empty">{empty}</div>
      )}
    </section>
  );
}
/** «Elegir» de una fila con varias horas: se ve corto y se lee entero. */
export function HoursButton({
  text,
  label,
  items,
}: {
  text: string;
  label: string;
  items: MenuEntry[];
}) {
  return (
    <MenuButton
      label={label}
      variant="ghost"
      size="sm"
      align="end"
      chevron={false}
      items={items}
    >
      <span aria-hidden="true">{text}</span>
      <span className="v-sr-only">{label}</span>
    </MenuButton>
  );
}
export function StartRow({
  id,
  time,
  day,
  art,
  name,
  detail,
  times,
  onOpen,
  openLabel,
  action,
}: {
  id: string;
  time: string;
  day?: string;
  art: Art;
  name: string;
  detail: string;
  /** Las demás horas: nunca se cortan; antes se recorta lo de delante. */
  times?: string;
  onOpen: () => void;
  openLabel: string;
  action: ReactNode;
}) {
  return (
    <li data-f={id}>
      <time>
        {time}
        {day && <small>{day}</small>}
      </time>
      <Thumb art={art} />
      <div>
        <button
          type="button"
          onClick={onOpen}
          title={openLabel}
          data-long={name.length > 24 || undefined}
        >
          {name}
        </button>{" "}
        <small data-split={times ? "" : undefined}>
          {times ? (
            <>
              <span>{detail}</span> <span>{times}</span>
            </>
          ) : (
            detail
          )}
        </small>
      </div>
      {action}
    </li>
  );
}
export function InfoRow({
  id,
  icon,
  need = false,
  leaving = false,
  title,
  detail,
  action,
}: {
  id: string;
  icon: GlyphName;
  need?: boolean;
  /** Ya resuelta: se va. */
  leaving?: boolean;
  title: string;
  detail: string;
  action: ReactNode;
}) {
  return (
    <li
      data-f={id}
      data-need={need || undefined}
      data-leaving={leaving || undefined}
      inert={leaving}
    >
      <Glyph name={icon} size={17} />
      <div>
        <b>{title}</b> <small>{detail}</small>
      </div>
      {action}
    </li>
  );
}
