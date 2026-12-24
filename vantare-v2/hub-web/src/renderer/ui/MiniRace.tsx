import { Glyph } from "../assets/icons/Glyph";
import { Fill, type FillColor } from "./kit/Fill";

export function MiniLaunch({
  collapsed,
  color,
  progress,
  title,
  aside,
  detail,
  launchLabel,
  disabledReason,
  onLaunch,
  onOpen,
}: {
  collapsed: boolean;
  color: FillColor;
  progress: number;
  title: string;
  /** Cuánto falta, al lado de la hora. */
  aside?: string;
  detail: string;
  launchLabel: string;
  disabledReason?: string;
  onLaunch: () => void;
  onOpen: () => void;
}) {
  return (
    <div className="v-mini">
      <Fill color={color} progress={progress}>
        <button
          type="button"
          className="v-mini-go"
          aria-label={launchLabel}
          title={disabledReason ?? launchLabel}
          disabled={!!disabledReason}
          onClick={onLaunch}
        >
          <Glyph name="play" size={15} />
        </button>
        {!collapsed && (
          <button type="button" className="v-mini-text" onClick={onOpen}>
            <b>
              {title} {aside && <span>{aside}</span>}
            </b>{" "}
            <small>{detail}</small>
          </button>
        )}
      </Fill>
    </div>
  );
}
export function MiniProgress({
  collapsed,
  title,
  detail,
  ready,
  total,
  openLabel,
  onOpen,
}: {
  collapsed: boolean;
  title: string;
  detail: string;
  ready: number;
  total: number;
  openLabel: string;
  onOpen: () => void;
}) {
  const count = total ? `${ready}/${total}` : "";
  return (
    <div className="v-mini">
      <Fill color="blue" progress={total ? ready / total : 0}>
        <button
          type="button"
          className="v-mini-text"
          aria-label={
            collapsed ? `${count || "…"} · ${title} · ${openLabel}` : undefined
          }
          onClick={onOpen}
        >
          <b>{collapsed ? count || "…" : title}</b>{" "}
          {!collapsed && <small>{detail}</small>}
        </button>
        {!collapsed && count && <span className="v-mini-count">{count}</span>}
      </Fill>
    </div>
  );
}
