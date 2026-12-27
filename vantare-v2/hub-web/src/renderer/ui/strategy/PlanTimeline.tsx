import type { StrategyTimeline } from "../../../contract/generated/strategy";
import { strategy } from "../../i18n/strategy";
import { PinMark } from "./StopAmounts";

const t = strategy.calc;
// 4 decimals of a percentage: finer than a pixel on any screen
const share = (laps: number, total: number) =>
  `${Number(((laps / total) * 100).toFixed(4))}%`;

// The stop that can be dragged along the line: a native range laid over it, so it
// also works with the keyboard.
export type StopDrag = {
  min: number;
  max: number;
  value: number;
  disabled: boolean;
  valueText: string;
  change: (lap: number) => void;
};

// The race to scale: the laps of each stint and a dot where each stop is.
// `proposal` holds the laps the stops had in the calculated plan, and the ones
// that moved leave a ghost.
export function PlanTimeline({
  timeline,
  selected,
  proposal,
  pinned,
  drag,
  onSelect,
}: {
  timeline: StrategyTimeline;
  selected?: number;
  proposal?: readonly number[];
  // the stops with an amount fixed by hand
  pinned?: readonly boolean[];
  drag?: StopDrag;
  onSelect?: (stop: number) => void;
}) {
  const { stints, pits } = timeline;
  const total = stints[stints.length - 1]?.toLap ?? 0;
  if (!total) return null;
  // With many stints the words do not fit: only the number.
  const short = stints.length > 7;
  const laps = (index: number) =>
    stints[index].toLap - stints[index].fromLap + 1;
  const lapOf = (index: number) =>
    index === selected && drag ? drag.value : pits[index].lap;
  return (
    <div className="strategy-timeline-wrap">
      <div
        className="strategy-timeline"
        role="img"
        aria-label={t.timeline(stints.length, pits.length, total)}
      >
        <i className="strategy-timeline-track" />
        {drag && (
          <i
            className="strategy-timeline-band"
            style={{
              left: share(drag.min, total),
              width: share(drag.max - drag.min, total),
            }}
          />
        )}
        {stints.map((stint, index) => (
          <span
            key={stint.fromLap}
            className="strategy-stint"
            data-stint=""
            style={{
              left: share(stint.fromLap - 1, total),
              width: share(laps(index), total),
            }}
          >
            {short ? laps(index) : t.lapCount(laps(index))}
          </span>
        ))}
        {pits.map((pit, index) => (
          // biome-ignore lint/a11y/useKeyWithClickEvents: the keyboard picks the stop with the radios of the table
          // biome-ignore lint/a11y/noStaticElementInteractions: same
          <span
            key={pit.lap}
            className="strategy-stop"
            data-stop=""
            data-selected={selected === index ? "" : undefined}
            style={{ left: share(lapOf(index), total) }}
            onClick={onSelect && (() => onSelect(index))}
          >
            <b>{lapOf(index)}</b>
            {pinned?.[index] && <PinMark />}
            <i />
          </span>
        ))}
        {pits.map((_, index) => {
          const was = proposal?.[index];
          return was === undefined || was === lapOf(index) ? null : (
            <span
              key={`was-${was}`}
              className="strategy-stop"
              data-ghost=""
              style={{ left: share(was, total) }}
            >
              <i />
            </span>
          );
        })}
      </div>
      {drag && (
        <input
          type="range"
          className="strategy-drag"
          min={drag.min}
          max={drag.max}
          step={1}
          value={drag.value}
          disabled={drag.disabled}
          aria-label={t.adjust.stops.drag}
          aria-valuetext={drag.valueText}
          style={{
            left: share(drag.min, total),
            width: share(drag.max - drag.min, total),
          }}
          onChange={(event) => drag.change(Number(event.target.value))}
        />
      )}
    </div>
  );
}
