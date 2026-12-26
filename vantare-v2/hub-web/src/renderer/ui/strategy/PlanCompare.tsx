import { type ReactNode, useEffect, useId, useState } from "react";
import type {
  StrategyAlternative,
  StrategyComparison,
  StrategyPit,
  StrategyTimeline,
} from "../../../contract/generated/strategy";
import { strategy } from "../../i18n/strategy";
import {
  clock,
  liters,
  percent,
  reserveFigure,
} from "../../screens/strategy/planText";
import { pitTime } from "../../screens/strategy/stopAmounts";
import { Button } from "../Button";
import { SlidingMark } from "../SlidingMark";
import { PlanTimeline } from "./PlanTimeline";

const t = strategy.calc.versus;
const c = strategy.calc.table;

export type CompareActions = {
  // the answer of the host, apart from the plan; null when nothing is compared
  view: StrategyComparison | null;
  start: () => void;
  close: () => void;
  use: (stops: number) => void;
  announce: (text: string) => void;
};

// The plan on view, as this screen needs it next to the other one.
export type Mine = {
  timeline: StrategyTimeline;
  totalSeconds: number;
  spareLaps: number | null;
};

// «0:23», or «1:02:03» past the hour
function span(seconds: number) {
  const text = clock(Math.abs(seconds));
  return text.startsWith("0:") ? text.slice(2).replace(/^0(?=\d:)/, "") : text;
}

const pitSum = (pits: readonly StrategyPit[]) =>
  pits.reduce((sum, pit) => sum + pit.pitSeconds, 0);

// The answer first: who is faster and by how much, then what changes.
export function answer(mine: Mine, other: StrategyAlternative) {
  const result = other.result;
  if (!result?.metrics || !result.timeline) return null;
  const delta = result.metrics.totalSeconds - mine.totalSeconds;
  const title =
    Math.abs(delta) < 0.5
      ? t.same(other.stops)
      : delta > 0
        ? t.mineFaster(span(delta))
        : t.otherFaster(other.stops, span(delta));
  const pit = pitSum(result.timeline.pits) - pitSum(mine.timeline.pits);
  const details = [
    Math.abs(pit) < 0.5 ? t.pitSame : t.pit(other.stops, span(pit), pit < 0),
    t.spare(
      reserveFigure(result.metrics.fuelReserveRealLaps),
      reserveFigure(mine.spareLaps),
    ),
    ...(result.certificate === "proven" ? [] : [t.unproven]),
  ];
  return { title, details, faster: delta <= -0.5 };
}

function Cells({ timeline, row }: { timeline: StrategyTimeline; row: number }) {
  const pit = timeline.pits[row];
  if (!pit)
    return (
      <>
        <td>{row === timeline.stints.length - 1 ? c.finish : ""}</td>
        <td />
        <td />
        <td />
      </>
    );
  return (
    <>
      <td>{strategy.calc.lap(pit.lap)}</td>
      <td>
        {pit.fuelLiters > 0 && <span>{`+${liters(pit.fuelLiters)}`}</span>}
        {pit.vePercent > 0 && <span>{`+${percent(pit.vePercent)}`}</span>}
      </td>
      <td>{pit.changeTyres ? c.fresh : c.same}</td>
      <td>{pitTime(pit.pitSeconds)}</td>
    </>
  );
}

export function PlanCompare({
  comparison,
  mine,
  head,
  actions,
  pending,
}: {
  comparison: StrategyComparison;
  mine: Mine;
  head: (title: string, sub: ReactNode, buttons: ReactNode) => ReactNode;
  actions: CompareActions;
  pending: boolean;
}) {
  const name = useId();
  const [picked, setPicked] = useState<number>();
  const sides = [comparison.fewer, comparison.more].filter(
    (side) => side !== null,
  );
  const usable = sides.filter((side) => !!answer(mine, side));
  const total = (side: StrategyAlternative) =>
    side.result?.metrics?.totalSeconds ?? Number.POSITIVE_INFINITY;
  // without a choice, the faster of the two
  const other =
    usable.find((side) => side.stops === picked) ??
    [...usable].sort((a, b) => total(a) - total(b))[0];
  const said = other ? answer(mine, other) : null;
  const ready = comparison.state === "ready";
  const title =
    comparison.state === "calculating"
      ? t.calculating
      : comparison.state === "failed"
        ? t.failed
        : (said?.title ?? t.none);
  const announce = actions.announce;
  useEffect(() => {
    announce(title);
  }, [announce, title]);
  const back = (
    <Button variant="ghost" disabled={pending} onClick={actions.close}>
      {comparison.state === "calculating" ? strategy.calc.cancel : t.back}
    </Button>
  );
  const sub =
    comparison.state === "failed" ? (
      t.unchanged
    ) : said ? (
      <span className="strategy-versus-details">
        {said.details.map((detail) => (
          <span key={detail}>{detail}</span>
        ))}
      </span>
    ) : null;
  const buttons = (
    <>
      {back}
      {ready && other && (
        <Button
          variant={said?.faster ? "primary" : "neutral"}
          disabled={pending}
          onClick={() => actions.use(other.stops)}
        >
          {t.use(other.stops)}
        </Button>
      )}
    </>
  );
  const theirs = other?.result?.timeline;
  const rows = Math.max(
    mine.timeline.stints.length,
    theirs?.stints.length ?? 0,
  );
  const columns = [c.stopAt, c.load, c.tyres, c.pit];
  return (
    <>
      {head(title, sub, buttons)}
      {comparison.state === "calculating" && (
        <div className="strategy-card strategy-calculating">
          <span className="strategy-spinner" aria-hidden="true" />
          <strong>{t.searching}</strong>
        </div>
      )}
      {ready && (
        <>
          <section className="strategy-card strategy-versus-lines">
            <strong>{t.mine}</strong>
            <PlanTimeline timeline={mine.timeline} />
            <div>
              <fieldset className="strategy-amount-mode v-track">
                <legend className="v-sr-only">{t.choose}</legend>
                {sides.map((side) => (
                  <label
                    key={side.stops}
                    data-chosen={side.stops === other?.stops || undefined}
                  >
                    <input
                      type="radio"
                      name={name}
                      checked={side.stops === other?.stops}
                      disabled={!usable.includes(side)}
                      aria-describedby={
                        side.unavailable ? `${name}-${side.stops}` : undefined
                      }
                      onChange={() => setPicked(side.stops)}
                    />
                    {strategy.calc.time.stops(side.stops)}
                  </label>
                ))}
                <SlidingMark />
              </fieldset>
              {sides.map(
                (side) =>
                  side.unavailable && (
                    <small key={side.stops} id={`${name}-${side.stops}`}>
                      {t.unavailable(side.stops, side.unavailable)}
                    </small>
                  ),
              )}
            </div>
            {theirs ? <PlanTimeline timeline={theirs} /> : <span />}
          </section>
          {other && theirs && (
            <section className="strategy-card strategy-table-card">
              <table
                className="strategy-table strategy-versus"
                aria-label={t.table}
              >
                <colgroup>
                  <col className="strategy-versus-stint" />
                </colgroup>
                <thead>
                  <tr>
                    <th rowSpan={2} scope="col">
                      {c.stint}
                    </th>
                    <th colSpan={4} scope="colgroup">
                      {`${t.mine} `}
                      <b>{clock(mine.totalSeconds)}</b>
                    </th>
                    <th colSpan={4} scope="colgroup">
                      {`${strategy.calc.time.stops(other.stops)} `}
                      <b>{clock(total(other))}</b>
                    </th>
                  </tr>
                  <tr>
                    {["mine", "other"].map((side) =>
                      columns.map((column) => (
                        <th key={`${side}-${column}`} scope="col">
                          {column}
                        </th>
                      )),
                    )}
                  </tr>
                </thead>
                <tbody>
                  {Array.from({ length: rows }, (_, row) => (
                    // biome-ignore lint/suspicious/noArrayIndexKey: the row is the stint number
                    <tr key={row}>
                      <th scope="row">{row + 1}</th>
                      <Cells timeline={mine.timeline} row={row} />
                      <Cells timeline={theirs} row={row} />
                    </tr>
                  ))}
                </tbody>
              </table>
            </section>
          )}
        </>
      )}
    </>
  );
}
