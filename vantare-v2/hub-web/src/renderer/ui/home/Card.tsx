import type { ReactNode } from "react";
import { Glyph, type GlyphName } from "../../assets/icons/Glyph";
import { homeText as t } from "../../i18n/home";
import { useFlip } from "./motion";
import "./home.css";

/**
 * La tarjeta de arriba: de izquierda a derecha, cuánto falta, qué está listo y
 * el circuito.
 */
export function RaceCard({
  head,
  main,
  actions,
  list,
  timeline,
  side,
  short = false,
  label = t.race,
}: {
  head?: ReactNode;
  main: ReactNode;
  actions?: ReactNode;
  list?: ReactNode;
  timeline?: ReactNode;
  side?: ReactNode;
  /** Sin horario no hay por qué llenar la pantalla. */
  short?: boolean;
  /** Cuando la tarjeta no va de una carrera. */
  label?: string;
}) {
  return (
    <section
      className="h-home-race"
      aria-label={label}
      data-side={side ? "" : undefined}
      data-short={short || undefined}
    >
      <div className="h-home-in" data-head={head ? "" : undefined}>
        {head && <div className="h-home-title">{head}</div>}
        <div className="h-home-go">
          {main}
          {actions}
        </div>
        {list}
        {timeline}
      </div>
      {side}
    </section>
  );
}
/** La frase grande cuando no hay cuenta atrás. */
export function Phrase({ title, detail }: { title: string; detail?: string }) {
  return (
    <div className="h-home-clock">
      <h1
        className="h-home-big"
        data-words
        data-long={title.length > 24 || undefined}
        tabIndex={-1}
      >
        {title}
      </h1>
      {detail && <span className="h-home-cap">{detail}</span>}
    </div>
  );
}
export type CheckTone = "ok" | "todo" | "bad" | "now";
export interface Check {
  id: string;
  tone: CheckTone;
  icon: GlyphName;
  title: string;
  detail: string;
  action?: ReactNode;
}
export function Checklist({ title, items }: { title: string; items: Check[] }) {
  return (
    <section className="h-home-check" aria-label={title}>
      <h2>{title}</h2>
      <ul>
        {items.map((item) => (
          <li key={item.id} data-tone={item.tone}>
            <Glyph name={item.icon} size={17} />
            <div>
              <b>{item.title}</b> <small>{item.detail}</small>
            </div>
            {item.action}
          </li>
        ))}
      </ul>
    </section>
  );
}
export interface Point {
  id: string;
  time: string;
  label: string;
  past?: boolean;
}
export interface Span {
  id: string;
  /** Cuánto dura y qué es; vacío, solo une. */
  length?: string;
  label?: string;
  now?: boolean;
}
/** La salida en orden: horas y lo que dura cada parte, sin fingir una escala. */
export function Timeline({
  parts,
}: {
  parts: ({ point: Point } | { span: Span })[];
}) {
  const ref = useFlip<HTMLOListElement>();
  return (
    <ol className="h-home-timeline" ref={ref}>
      {parts.map((part) =>
        "point" in part ? (
          <li
            key={part.point.id}
            data-f={part.point.id}
            data-past={part.point.past || undefined}
          >
            <b>{part.point.time}</b> <small>{part.point.label}</small>
          </li>
        ) : (
          <li
            key={part.span.id}
            data-f={part.span.id}
            data-span={part.span.length ? "long" : "short"}
            data-now={part.span.now || undefined}
          >
            <small>{part.span.length}</small>
            <i aria-hidden="true" />
            <small>{part.span.label}</small>
          </li>
        ),
      )}
    </ol>
  );
}
