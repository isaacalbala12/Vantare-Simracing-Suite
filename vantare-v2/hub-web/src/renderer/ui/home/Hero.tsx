import type { ReactNode } from "react";
import { Glyph, type GlyphName } from "../../assets/icons/Glyph";
import { Fill, type FillColor } from "../kit/Fill";
import "./home.css";

/** Botón grande y su menú de perfiles, pegados. */
export function Joined({ children }: { children: ReactNode }) {
  return <div className="h-joined">{children}</div>;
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
