import { type ComponentProps, useEffect, useId, useRef, useState } from "react";
import type {
  StrategyEditView,
  StrategyServiceSteps,
  StrategyTimeline,
} from "../../../contract/generated/strategy";
import { Glyph } from "../../assets/icons/Glyph";
import { strategy } from "../../i18n/strategy";
import { amounts } from "../../i18n/strategyAmounts";
import { Button } from "../Button";
import { type AmountActions, StopAmounts } from "./StopAmounts";

const t = strategy.calc;
const a = t.adjust;

export type EditActions = {
  // Each resolves to `undefined` when the request was not taken (another action
  // was running), to whether the host accepted it otherwise.
  moveBoundary: (index: number, lap: number) => Promise<boolean | undefined>;
  moveStop: (index: number, delta: -1 | 1) => Promise<boolean | undefined>;
  recalculate: () => void;
  reset: () => void;
} & AmountActions;

export const clamp = (value: number, min: number, max: number) =>
  Math.min(max, Math.max(min, value));

// The lap a stop is going to: the person moves it (drag, key or typed lap) as
// fast as they like, and the host is asked for the latest one only once each
// answer is back, so a held key or a drag never queues requests.
export function useBoundaryTarget(
  index: number,
  lap: number | undefined,
  busy: boolean,
  move: EditActions["moveBoundary"],
  onRefused: () => void,
) {
  const [target, setTarget] = useState<number>();
  const [settled, setSettled] = useState(0);
  const inFlight = useRef(false);
  const latest = useRef(move);
  latest.current = move;
  const refused = useRef(onRefused);
  refused.current = onRefused;
  // biome-ignore lint/correctness/useExhaustiveDependencies: another stop starts clean
  useEffect(() => setTarget(undefined), [index]);
  // biome-ignore lint/correctness/useExhaustiveDependencies: `settled` wakes the effect after an answer
  useEffect(() => {
    if (target === undefined || busy || inFlight.current) return;
    if (target === lap) {
      setTarget(undefined);
      return;
    }
    inFlight.current = true;
    const sent = target;
    void latest.current(index, sent).then((taken) => {
      inFlight.current = false;
      // not taken: the end of the running action wakes the effect again
      if (taken === undefined) return;
      if (taken === false) refused.current();
      setTarget((now) => (now === sent ? undefined : now));
      setSettled((count) => count + 1);
    });
  }, [target, lap, index, busy, settled]);
  return [target, setTarget] as const;
}

// The panel of the stop picked in the table: its lap, what it loads, the tyres.
export function StopPanel({
  edit,
  timeline,
  proposal,
  index,
  busy,
  locked,
  stale,
  steps,
  finish,
  shown,
  moveTo,
  move,
  set,
  clear,
  onDraft,
}: {
  edit: StrategyEditView;
  // the plan the stops come from: their amounts, tyres and service
  timeline: StrategyTimeline;
  proposal: readonly number[];
  index: number;
  busy: boolean;
  locked: boolean;
  // the amounts are those of the plan before the edit
  stale: boolean;
  steps: StrategyServiceSteps;
  // how the plan finishes against the automatic one, when the host has both
  finish?: ComponentProps<typeof StopAmounts>["finish"];
  // the lap on view, which may be the one still going to the host
  shown: number;
  moveTo: (lap: number) => void;
  move: EditActions["moveStop"];
  set: EditActions["setStopService"];
  // back to automatic everywhere, offered when something is fixed
  clear?: () => void;
  // a lap typed that was not sent yet
  onDraft: (pending: boolean) => void;
}) {
  const id = useId();
  const [draft, setDraft] = useState<string>();
  const stop = edit.stops[index];
  const pit = timeline.pits[index];
  const typing = draft !== undefined;
  useEffect(() => onDraft(typing), [typing, onDraft]);
  useEffect(() => () => onDraft(false), [onDraft]);
  // biome-ignore lint/correctness/useExhaustiveDependencies: another stop starts clean
  useEffect(() => setDraft(undefined), [index]);
  if (!stop || !pit) return null;
  // both neighbours have one lap: the only lap this stop can have is its own
  const stuck = stop.minLap === stop.maxLap;
  const atFirst = stop.lap <= stop.minLap;
  const atLast = stop.lap >= stop.maxLap;
  const was = proposal[index];
  function commitText() {
    if (draft === undefined || !stop) return;
    const text = draft.trim();
    setDraft(undefined);
    if (/^\d+$/.test(text))
      moveTo(clamp(Number(text), stop.minLap, stop.maxLap));
  }
  // At the end of its range a button stays focusable and says why it does nothing.
  const step = (delta: -1 | 1, blocked: boolean) => (
    <Button
      size="sm"
      focusableWhenDisabled
      disabled={locked}
      aria-disabled={blocked || busy}
      aria-describedby={blocked ? `${id}-limit` : undefined}
      aria-label={delta === -1 ? a.stops.earlier : a.stops.later}
      onClick={() => void move(index, delta)}
    >
      <Glyph name={delta === -1 ? "minus" : "plus"} size={14} />
    </Button>
  );
  return (
    <div className="strategy-editor">
      <div className="strategy-mover">
        <span>
          <label htmlFor={`${id}-lap`}>{a.stops.lap}</label>
          <small>
            {was !== undefined && was !== stop.lap
              ? a.stops.was(was)
              : a.stops.range(stop.minLap, stop.maxLap)}
          </small>
        </span>
        <div className="strategy-mover-row">
          {step(-1, atFirst)}
          <input
            id={`${id}-lap`}
            className="v-input"
            type="text"
            inputMode="numeric"
            autoComplete="off"
            disabled={locked || stuck}
            value={draft ?? String(shown)}
            onChange={(event) => setDraft(event.target.value)}
            onBlur={commitText}
            onKeyDown={(event) => {
              if (event.key === "Enter") {
                event.preventDefault();
                commitText();
              } else if (event.key === "Escape") setDraft(undefined);
            }}
          />
          {step(1, atLast)}
        </div>
      </div>
      {(atFirst || atLast) && (
        <p id={`${id}-limit`} className="strategy-help" data-limit="">
          {atFirst && atLast
            ? a.stops.pinned
            : atFirst
              ? a.stops.atFirst
              : a.stops.atLast}
        </p>
      )}
      <StopAmounts
        key={index}
        edit={edit}
        index={index}
        steps={steps}
        stale={stale}
        locked={locked}
        finish={finish}
        set={set}
      />
      {clear && (
        <Button size="sm" variant="ghost" disabled={locked} onClick={clear}>
          {amounts.clear}
        </Button>
      )}
    </div>
  );
}
