import { memo, useId, useMemo } from "react";
import type { AnalysisPoint } from "../../../contract/generated/analysis";
import type { Compared } from "../../app/AnalysisController";
import { windowPoints } from "../../app/analysis-comparison";
import { analysisText, decimal } from "../../i18n/analysis.es";
import {
  axisLabel,
  metres,
  comparisonText as t,
} from "../../i18n/comparison.es";

/** Márgenes de las gráficas, en píxeles: se dibujan a su tamaño real. */
export const plotLeft = 46,
  plotRight = 10;
export type PlotAxis = {
  time: boolean;
  range: [number, number];
  distance: [number, number];
  gaps: { from: number; to: number }[];
};
export function plotCoordinate(point: AnalysisPoint, time: boolean) {
  return time ? point.elapsed : point.distance;
}
export function tracePath(
  points: AnalysisPoint[],
  axis: Omit<PlotAxis, "gaps">,
  y: (n: number) => number,
  width = 800,
) {
  const plotWidth = Math.max(1, width - plotLeft - plotRight);
  let segment: number | undefined;
  return points
    .map((p) => {
      const value = plotCoordinate(p, axis.time);
      if (value === null) {
        segment = undefined;
        return "";
      }
      const x =
        plotLeft +
        ((value - axis.range[0]) / (axis.range[1] - axis.range[0] || 1)) *
          plotWidth;
      const command = segment === p.segment ? "L" : "M";
      segment = p.segment;
      return `${command}${x.toFixed(2)},${y(p.value).toFixed(2)}`;
    })
    .join(" ");
}
export type Signal = "speed" | "throttle" | "brake" | "delta";
const titleRoom = 20;
function preparePlot(
  data: Compared,
  signal: Signal,
  axis: PlotAxis,
  width: number,
  height: number,
) {
  const delta = signal === "delta";
  const plotWidth = Math.max(1, width - plotLeft - plotRight);
  const points = delta
    ? (data.delta ?? [])
    : [...data[signal].a, ...data[signal].b];
  const min = delta ? Math.min(-0.2, ...points.map((p) => p.value)) : 0;
  const max = delta
    ? Math.max(0.2, ...points.map((p) => p.value))
    : signal === "speed"
      ? Math.max(300, ...points.map((p) => p.value))
      : 100;
  const bottom = delta ? 18 : 6;
  const y = (n: number) =>
    titleRoom + ((max - n) / (max - min)) * (height - titleRoom - bottom);
  const x = (n: number) =>
    plotLeft +
    ((n - axis.range[0]) / (axis.range[1] - axis.range[0] || 1)) * plotWidth;
  const visiblePoints = windowPoints(points, axis.distance);
  const series = delta
    ? [["delta", windowPoints(data.delta ?? [], axis.distance)] as const]
    : ([
        ["a", windowPoints(data[signal].a, axis.distance)],
        ["b", windowPoints(data[signal].b, axis.distance)],
      ] as const);
  const reason = data.deltaUnavailable ? t[data.deltaUnavailable] : t.noDelta;
  const span = axis.range[1] - axis.range[0];
  const step = Math.max(1000, Math.ceil(span / 6000) * 1000);
  const firstTick = Math.ceil(axis.range[0] / step) * step;
  const even = Array.from(
    { length: 6 },
    (_, i) => axis.range[0] + ((i + 0.5) * span) / 6,
  );
  const whole = Array.from(
    { length: Math.max(0, Math.floor((axis.range[1] - firstTick) / step) + 1) },
    (_, i) => firstTick + i * step,
  );
  const ticks = axis.time || whole.length < 2 ? even : whole;
  const paths = series.map(([side, values]) => ({
    side,
    d: tracePath(values, axis, y, width),
  }));
  const first = visiblePoints[0],
    last = visiblePoints.at(-1);
  const from = first ? plotCoordinate(first, axis.time) : null,
    to = last ? plotCoordinate(last, axis.time) : null;
  const area =
    delta &&
    first &&
    last &&
    from !== null &&
    to !== null &&
    visiblePoints.every((p) => p.segment === first.segment) &&
    (!axis.time || visiblePoints.every((p) => p.elapsed !== null))
      ? `${tracePath(visiblePoints, axis, y, width)} L${x(to)},${y(0)} L${x(from)},${y(0)} Z`
      : undefined;
  return {
    delta,
    plotWidth,
    y,
    x,
    reason,
    ticks,
    paths,
    area,
    marks: delta ? [0] : signal === "speed" ? [100, 200] : [0, 100],
    gaps: axis.gaps,
  };
}
export const ComparisonPlot = memo(function ComparisonPlot({
  data,
  signal,
  axis,
  width = 800,
  height = 140,
}: {
  data: Compared;
  signal: Signal;
  axis: PlotAxis;
  width?: number;
  height?: number;
}) {
  const id = useId();
  const { delta, plotWidth, y, x, reason, ticks, paths, area, marks, gaps } =
    useMemo(
      () => preparePlot(data, signal, axis, width, height),
      [data, signal, axis, width, height],
    );
  return (
    <svg
      className="h-an-plot"
      width={width}
      height={height}
      viewBox={`0 0 ${width} ${height}`}
      role="img"
      aria-label={t[signal]}
      aria-description={`${t.interval} ${axis.time ? t.timeAxis : t.direction} ${data.delta === null ? reason : ""}`}
    >
      <defs>
        <clipPath id={`${id}-clip`}>
          <rect x={plotLeft} y={0} width={plotWidth} height={height} />
        </clipPath>
      </defs>
      <text x={8} y={14} className="h-an-plot-title">
        {delta ? t.deltaShort : t[signal]}
        <tspan className="h-an-plot-unit">
          {" "}
          {delta ? t.positive : signal === "speed" ? analysisText.kmh : "%"}
        </tspan>
      </text>
      {marks.map((mark) => (
        <g key={mark}>
          <line
            x1={plotLeft}
            x2={plotLeft + plotWidth}
            y1={y(mark)}
            y2={y(mark)}
            className="h-an-plot-grid"
          />
          <text x={plotLeft - 6} y={y(mark) + 4} textAnchor="end">
            {decimal(mark)}
          </text>
        </g>
      ))}
      {delta && data.delta === null ? (
        <text x={plotLeft + plotWidth / 2} y={height / 2} textAnchor="middle">
          {t.noDelta}
        </text>
      ) : (
        <g clipPath={`url(#${id}-clip)`}>
          {gaps.map(({ from, to }) => (
            <g key={`${from}-${to}`}>
              <rect
                x={x(from)}
                y={titleRoom}
                width={Math.max(0, x(to) - x(from))}
                height={Math.max(0, height - titleRoom - 6)}
                className="h-an-plot-gap"
              />
              <text x={x((from + to) / 2)} y={height / 2} textAnchor="middle">
                {t.noData}
              </text>
            </g>
          ))}
          {area && <path className="v-an-delta-area" d={area} />}
          {paths.map(({ side, d }) => (
            <path
              key={side}
              d={d}
              className={`v-an-trace-line v-an-series-${side}`}
            />
          ))}
        </g>
      )}
      {delta &&
        ticks.map((tick) => (
          <text
            key={tick}
            x={x(tick)}
            y={height - 4}
            // La última marca, pegada al borde, no se sale.
            textAnchor={x(tick) > width - 26 ? "end" : "middle"}
          >
            {!axis.time && axis.distance[1] - axis.distance[0] < 1000
              ? metres(tick)
              : axisLabel(tick, axis.time)}
          </text>
        ))}
    </svg>
  );
});
