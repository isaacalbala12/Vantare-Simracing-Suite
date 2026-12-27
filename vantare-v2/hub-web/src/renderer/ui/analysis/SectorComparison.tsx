import type { AnalysisLap } from "../../../contract/generated/analysis";
import { hasSectors, sectorRows, sectorsWhy } from "../../app/analysis-sectors";
import {
  sectorDelta,
  sectorTime,
  analysisText as t,
} from "../../i18n/analysis.es";
import { comparisonText as c } from "../../i18n/comparison.es";

const time = (ms: number | null) => (ms === null ? t.dash : sectorTime(ms));

/** A, B y A−B por sector, solo con lo que manda el host. */
export function SectorComparison({
  laps,
  a,
  b,
}: {
  laps: readonly AnalysisLap[];
  a?: AnalysisLap;
  b?: AnalysisLap;
}) {
  if (!hasSectors(laps))
    return <p className="h-an-sectors-note">{c.recordingWithoutSectors}</p>;
  const reasons = (
    [
      ["A", a],
      ["B", b],
    ] as const
  ).flatMap(([side, lap]) => {
    const why = sectorsWhy(lap);
    return lap && why ? [c.sectorsWhy(side, lap.lap, why)] : [];
  });
  return (
    <>
      <table className="h-an-sectors" title={c.sectorsHelp}>
        <caption className="v-sr-only">{c.sectorTable}</caption>
        <thead>
          <tr>
            <th scope="col">
              <span className="v-sr-only">{c.bySector}</span>
            </th>
            <th scope="col" className="v-an-series-a">
              {c.a}
            </th>
            <th scope="col" className="v-an-series-b">
              {c.b}
            </th>
            <th scope="col" aria-label={c.sectorDifference}>
              {c.minus}
            </th>
          </tr>
        </thead>
        <tbody>
          {sectorRows(a, b).map((row) => (
            <tr key={row.n}>
              <th scope="row" aria-label={t.sectorName(row.n)}>
                {t.sector(row.n)}
              </th>
              <td>{time(row.a)}</td>
              <td>{time(row.b)}</td>
              <td>
                {row.diff === null ? (
                  t.dash
                ) : (
                  <>
                    <span
                      className={
                        row.diff > 0
                          ? "v-an-compare-loss"
                          : row.diff < 0
                            ? "v-an-compare-gain"
                            : undefined
                      }
                    >
                      {sectorDelta(row.diff)}
                    </span>
                    <small className="v-sr-only">
                      {row.diff > 0
                        ? c.sectorLoses
                        : row.diff < 0
                          ? c.sectorWins
                          : c.sectorTies}
                    </small>
                  </>
                )}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
      {reasons.length > 0 && (
        <p className="h-an-sectors-note">
          {[reasons.length === 2 ? c.noneHaveSectors : "", ...reasons]
            .filter(Boolean)
            .join(" ")}
        </p>
      )}
    </>
  );
}
