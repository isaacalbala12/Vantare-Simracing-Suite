import type { CSSProperties, ReactNode } from "react";
import { Glyph, type GlyphName } from "../../assets/icons/Glyph";
import { homeText as t } from "../../i18n/home";
import { Fill, type FillColor, FillMark } from "../kit/Fill";
import { Circuit, knownCircuit } from "./Circuit";
import "./home.css";
import type { Timeline } from "./timeline";

/** Una carrera, un lanzamiento o estar en pista: siempre el mismo bloque. */
export function Hero({
  color,
  progress,
  track,
  icon,
  eyebrow,
  title,
  detail,
  links,
  figure,
  figureDetail,
  figureLabel,
  children,
  footer,
}: {
  color: FillColor;
  progress: number;
  track?: string;
  icon: GlyphName;
  eyebrow: string;
  title: string;
  detail?: string;
  links?: ReactNode;
  figure?: string;
  figureDetail?: string;
  /** Lo que oye un lector de pantalla en vez de una cifra que cambia sola. */
  figureLabel?: string;
  children?: ReactNode;
  footer?: ReactNode;
}) {
  return (
    <Fill size="hero" color={color} progress={progress} footer={footer}>
      <FillMark>
        {track && knownCircuit(track) ? (
          <Circuit track={track} height={104} />
        ) : (
          <Glyph name={icon} size={96} weight={1.2} />
        )}
      </FillMark>
      <div className="v-hero-main">
        <small>{eyebrow}</small>
        <h2>{title}</h2>
        {detail && <small>{detail}</small>}
        {links && <div className="v-hero-links">{links}</div>}
      </div>
      {figure && (
        <div className="v-hero-figure">
          <strong role="timer" aria-label={figureLabel}>
            {figure}
          </strong>
          {figureDetail && <small>{figureDetail}</small>}
        </div>
      )}
      {children && <div className="v-hero-actions">{children}</div>}
    </Fill>
  );
}
/** Botón grande y su menú de perfiles, pegados. */
export function Joined({ children }: { children: ReactNode }) {
  return <div className="h-joined">{children}</div>;
}
/** Dos botones a lo ancho debajo del principal. */
export function Pair({ children }: { children: ReactNode }) {
  return <div className="v-hero-pair">{children}</div>;
}
export function HeroNote({ children }: { children: ReactNode }) {
  return <small className="v-hero-note">{children}</small>;
}
export function Hours({
  value,
  format,
  programmed,
}: {
  value: Timeline;
  format: (at: number) => string;
  programmed: boolean;
}) {
  return (
    <ol className="v-hours" aria-label={t.timeline.label}>
      <li
        className="v-hours-line"
        aria-hidden="true"
        style={
          {
            "--cut-start": `${value.cutStart}%`,
            "--cut-end": `${value.cutEnd}%`,
          } as CSSProperties
        }
      />
      {value.moments.map((moment) => {
        const time = format(moment.at);
        const name =
          moment.key === "open" && programmed
            ? t.timeline.openAuto
            : t.timeline[moment.key];
        const text =
          moment.key === "qualifying" || moment.key === "end"
            ? t.timeline.about(time)
            : time;
        return (
          <li
            key={moment.key}
            data-now={moment.key === "now" || undefined}
            data-label={moment.label}
            title={`${text} · ${name}`}
            style={{ "--x": moment.x / 100 } as CSSProperties}
          >
            <i aria-hidden="true" />
            <span>
              <b>{text}</b>
              <span>{name}</span>
            </span>
          </li>
        );
      })}
    </ol>
  );
}
export function FirstStep({
  color,
  icon,
  title,
  detail,
  done = false,
  action,
}: {
  color: FillColor;
  icon: GlyphName;
  title: string;
  detail: string;
  done?: boolean;
  action: ReactNode;
}) {
  return (
    <Fill color={color} progress={done ? 1 : 0}>
      <div className="v-first-step">
        <Glyph name={done ? "check" : icon} size={26} weight={1.5} />
        <div>
          <h2>{title}</h2>
          <small>{detail}</small>
        </div>
        {action}
      </div>
    </Fill>
  );
}
