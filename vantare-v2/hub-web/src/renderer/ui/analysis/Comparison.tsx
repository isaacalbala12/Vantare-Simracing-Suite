import {
  type CSSProperties,
  type ReactNode,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import type { AnalysisPoint } from "../../../contract/generated/analysis";
import type {
  AnalysisController,
  AnalysisSnapshot,
  Compared,
} from "../../app/AnalysisController";
import {
  biggestChanges,
  commonRanges,
  comparisonAxis,
  pointAt,
  timedLaps,
  windowPoints,
  worstLoss,
} from "../../app/analysis-comparison";
import { recordingZone } from "../../app/analysis-dates";
import { lapTime, orderedSessions } from "../../app/analysis-laps";
import { useKept } from "../../app/kept";
import {
  analysisText as at,
  decimal,
  sessionType,
} from "../../i18n/analysis.es";
import {
  changeSeconds,
  distanceInterval,
  metres,
  seconds,
  comparisonText as t,
} from "../../i18n/comparison.es";
import { Button, IconButton } from "../Button";
import { Spinner } from "../Data";
import { Segmented } from "../Forms";
import { PageHead } from "../kit";
import {
  AnalysisError,
  AnalysisNotice,
  analysisErrorText,
  RecordingHealth,
} from "./Analysis";
import {
  ComparisonPlot,
  plotLeft,
  plotRight,
  type Signal,
} from "./ComparisonPlot";
import {
  ComparisonGapNotes,
  ComparisonTable,
  cursorDescription,
} from "./ComparisonValues";
import { LapList } from "./LapList";
import { SectorComparison } from "./SectorComparison";
import "./comparison.css";

const shares: [Signal, number][] = [
  ["speed", 0.36],
  ["throttle", 0.19],
  ["brake", 0.19],
  ["delta", 0.26],
];
const km = (m: number) =>
  (m / 1000).toLocaleString("es-ES", {
    minimumFractionDigits: 2,
    maximumFractionDigits: 2,
  });

/** El hueco de las trazas, en píxeles reales. */
function useSize() {
  const ref = useRef<HTMLDivElement>(null);
  const [size, setSize] = useState({ width: 800, height: 520 });
  useLayoutEffect(() => {
    const node = ref.current;
    if (!node || typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(([entry]) => {
      const { width, height } = entry.contentRect;
      if (width > 0 && height > 0)
        setSize({ width: Math.round(width), height: Math.round(height) });
    });
    observer.observe(node);
    return () => observer.disconnect();
  });
  return { ref, size };
}

/** Lo que hay bajo el cursor en cada gráfica, sin recorrer las trazas de nuevo. */
function PanelValues({
  data,
  signal,
  coordinate,
  time,
  window,
}: {
  data: Compared;
  signal: Signal;
  coordinate: number;
  time: boolean;
  window: [number, number];
}) {
  const read = (points: readonly AnalysisPoint[]) =>
    pointAt(windowPoints(points, window), coordinate, time)?.value;
  if (signal === "delta") return <span>{seconds(read(data.delta ?? []))}</span>;
  return (
    <>
      {(["a", "b"] as const).map((side) => {
        const value = read(data[signal][side]);
        return (
          <span key={side} className={`v-an-series-${side}`}>
            {t[side]}{" "}
            {value === undefined ? at.dash : decimal(Math.round(value))}
          </span>
        );
      })}
    </>
  );
}

function Traces({
  state,
  controller,
  data,
}: {
  state: AnalysisSnapshot;
  controller?: AnalysisController;
  data: Compared;
}) {
  const [time, setTime] = useKept("analysis.time", false);
  const help = useId();
  const [fraction, setFraction] = useState<number | null>(null);
  const [dismissed, setDismissed] = useState(false);
  const { ref, size } = useSize();
  const laps = state.opened?.laps ?? [];
  const common = useMemo(() => commonRanges(data), [data]);
  const axis = useMemo(
    () => comparisonAxis(data, state.zoom ?? data.distanceRange, time),
    [data, state.zoom, time],
  );
  const span = axis.range[1] - axis.range[0];
  const coordinate = axis.range[0] + (fraction ?? 0) * span;
  const plotWidth = Math.max(1, size.width - plotLeft - plotRight);
  const heights = shares.map(([, share]) =>
    Math.max(share === 0.36 ? 120 : 76, Math.floor(size.height * share)),
  );
  const move = (event: React.PointerEvent<HTMLInputElement>) => {
    setDismissed(false);
    const box = event.currentTarget.getBoundingClientRect();
    const x = ((event.clientX - box.left) / (box.width || 1)) * size.width;
    setFraction(Math.max(0, Math.min(1, (x - plotLeft) / plotWidth)));
  };
  const gapped = data.gaps.a.length > 0 || data.gaps.b.length > 0;
  return (
    <section
      className="h-panel h-an-chart"
      aria-busy={state.comparing || undefined}
    >
      <div className="h-panel-title h-an-toolbar">
        <div className="h-an-legend">
          {(["a", "b"] as const).map((side) => (
            <span key={side} className={`v-an-series-${side}`}>
              <i aria-hidden="true" />
              {t.lapLine(laps.find((lap) => lap.index === data[side])?.lap)}
            </span>
          ))}
          {fraction !== null && !dismissed && (
            <span className="h-an-cursor-at">
              {time
                ? `${decimal(Math.round(coordinate * 10) / 10)} s`
                : metres(coordinate)}
            </span>
          )}
        </div>
        <span className="h-end">
          {state.comparing && (
            <>
              <Spinner label={t.updating} />
              <Button size="sm" onClick={() => controller?.cancelComparison()}>
                {at.cancel}
              </Button>
            </>
          )}
          {state.zoom && (
            <Button size="sm" onClick={() => controller?.zoom()}>
              {t.whole}
            </Button>
          )}
          <IconButton
            variant="ghost"
            size="sm"
            label={t.swap}
            onClick={() => {
              if (state.pair?.b !== undefined)
                controller?.select("a", state.pair.b);
            }}
          >
            {t.swapSymbol}
          </IconButton>
          <Segmented
            label={t.axis}
            value={time ? "time" : "distance"}
            onChange={(value) => setTime(value === "time")}
            options={[
              { value: "distance", label: t.distance },
              { value: "time", label: t.time },
            ]}
          />
        </span>
      </div>
      <p id={help} className="v-sr-only">
        {t.cursorHelp}
      </p>
      <div
        ref={ref}
        className="h-an-traces"
        data-updating={state.comparing || undefined}
        data-cursor-dismissed={dismissed || undefined}
      >
        {shares.map(([signal], i) => (
          <div className="h-an-trace" key={signal}>
            <ComparisonPlot
              data={data}
              signal={signal}
              axis={axis}
              width={size.width}
              height={heights[i]}
            />
            {fraction !== null && !dismissed && (
              <p className="h-an-values" aria-hidden="true">
                <PanelValues
                  data={data}
                  signal={signal}
                  coordinate={coordinate}
                  time={time}
                  window={axis.distance}
                />
              </p>
            )}
          </div>
        ))}
        {fraction !== null && !dismissed && (
          <i
            className="h-an-cursor"
            aria-hidden="true"
            style={
              {
                left: `${plotLeft + fraction * plotWidth}px`,
              } as CSSProperties
            }
          />
        )}
        <input
          className="v-an-trace-input"
          type="range"
          aria-label={t.cursor}
          aria-describedby={help}
          min={axis.range[0]}
          max={axis.range[1]}
          step="any"
          value={coordinate}
          aria-valuetext={cursorDescription(
            data,
            coordinate,
            time,
            axis.distance,
          )}
          onChange={(event) =>
            setFraction((Number(event.target.value) - axis.range[0]) / span)
          }
          onFocus={() => {
            setDismissed(false);
            setFraction((value) => value ?? 0);
          }}
          onBlur={() => setFraction(null)}
          onPointerLeave={(event) => {
            if (document.activeElement !== event.currentTarget)
              setFraction(null);
          }}
          onKeyDown={(event) => {
            if (event.key === "Escape") {
              setDismissed(true);
              return;
            }
            if (event.key !== "ArrowLeft" && event.key !== "ArrowRight") return;
            event.preventDefault();
            setDismissed(false);
            setFraction((value) =>
              Math.max(
                0,
                Math.min(
                  1,
                  (value ?? 0) +
                    ((event.key === "ArrowLeft" ? -1 : 1) * (time ? 0.1 : 1)) /
                      span,
                ),
              ),
            );
          }}
          onPointerMove={move}
          onPointerDown={(event) => {
            event.preventDefault();
            event.currentTarget.focus();
            move(event);
          }}
        />
      </div>
      {gapped && (
        <p className="h-an-note">{`${t.common}: ${
          common
            .map(([from, to]) => `${metres(from)} – ${metres(to)}`)
            .join(", ") || at.dash
        }`}</p>
      )}
      <ComparisonGapNotes data={data} />
      <ComparisonTable data={data} />
    </section>
  );
}

function Changes({
  state,
  controller,
}: {
  state: AnalysisSnapshot;
  controller?: AnalysisController;
}) {
  const data = state.compareError ? undefined : state.comparison;
  const pair = data ?? state.pair;
  const laps = state.opened?.laps ?? [];
  const a = laps.find((lap) => lap.index === pair?.a),
    b = laps.find((lap) => lap.index === pair?.b);
  const changes = useMemo(
    () =>
      data ? biggestChanges(data, 12).sort((x, y) => y.delta - x.delta) : [],
    [data],
  );
  return (
    <section className="h-panel h-an-changes" aria-label={t.changes}>
      <div className="h-panel-title">
        <h2>{t.changes}</h2>
      </div>
      <div className="h-an-scroll">
        {changes.length > 0 ? (
          <ul>
            {changes.map((range) => {
              const on =
                state.zoom?.[0] === range.from && state.zoom?.[1] === range.to;
              return (
                <li key={range.from}>
                  <button
                    type="button"
                    aria-pressed={on}
                    onClick={() =>
                      controller?.zoom(on ? undefined : [range.from, range.to])
                    }
                  >
                    <span>{distanceInterval(range.from, range.to)}</span>
                    <b
                      className={
                        range.delta < 0 ? "v-an-compare-gain" : undefined
                      }
                    >
                      {changeSeconds(range.delta)}
                    </b>
                  </button>
                </li>
              );
            })}
          </ul>
        ) : (
          <p className="h-an-note">
            {state.comparing && !data ? t.loading : t.noDelta}
          </p>
        )}
      </div>
      <div className="h-an-sector-box">
        <SectorComparison laps={laps} a={a} b={b} />
      </div>
    </section>
  );
}

/** La frase de arriba: dónde pierdes y contra qué. */
function headline(state: AnalysisSnapshot) {
  const opened = state.opened;
  if (!opened) return { title: at.opening, detail: at.openingHelp };
  const laps = opened.laps;
  if (!laps.length) return { title: at.noLaps, detail: undefined };
  const data = state.compareError ? undefined : state.comparison;
  const pair = data ?? state.pair;
  const [a, b] = (["a", "b"] as const).map((side) =>
    laps.find((lap) => lap.index === pair?.[side]),
  );
  if (!a || !b)
    return timedLaps(laps).length < 2
      ? { title: at.needTwo, detail: at.twoLaps }
      : { title: at.needTwo, detail: at.needTwoHelp };
  const worst = data?.delta ? worstLoss(data) : undefined;
  const title = state.compareError
    ? t.noHeadline
    : !data
      ? t.loading
      : worst
        ? t.losesAt(
            changeSeconds(worst.delta).slice(1),
            t.between(km(worst.from), km(worst.to)),
          )
        : data.delta
          ? t.noLoss
          : t.noHeadline;
  const timeA = lapTime(a),
    timeB = lapTime(b);
  // Con tiempos oficiales en A y B, «diferencia» es A − B; si no, el final de la traza.
  const end =
    timeA.official && timeB.official && timeA.ms !== null && timeB.ms !== null
      ? (timeA.ms - timeB.ms) / 1000
      : data?.delta?.at(-1)?.value;
  const diff =
    end == null
      ? undefined
      : Math.abs(end) < 0.0005
        ? t.sameTime
        : (end > 0 ? t.slowerBy : t.fasterBy)(seconds(end).slice(1));
  const bestTime = timedLaps(laps)[0];
  const sessions = orderedSessions(opened.sessions);
  const [sa, sb] = [a, b].map((lap) =>
    sessions.find(({ position }) => position === lap.session),
  );
  const differentSessions = sa && sb && sa.position !== sb.position;
  const differentIdentity =
    differentSessions &&
    (sa.session.trackName !== sb.session.trackName ||
      sa.session.vehicle !== sb.session.vehicle ||
      sa.session.className !== sb.session.className);
  const aType = sessionType(sa?.session),
    bType = sessionType(sb?.session);
  const describe = (
    entry: NonNullable<typeof sa>,
    type: string | undefined,
  ) => {
    const label =
      type && aType !== bType ? type : at.sessionNumber(entry.number);
    return differentIdentity
      ? [
          entry.session.trackName || at.track,
          entry.session.vehicle || at.car,
          entry.session.className,
          label,
        ]
          .filter(Boolean)
          .join(" · ")
      : label;
  };
  const car = [sa?.session.vehicle || at.car, sa?.session.className]
    .filter(Boolean)
    .join(", ");
  const context = differentSessions
    ? [
        differentIdentity ? "" : `${sa.session.trackName || at.track}, ${car}`,
        t.crossSession(describe(sa, aType), describe(sb, bType)),
      ]
        .filter(Boolean)
        .join(". ")
    : car;
  const approximate = [timeA, timeB].some(
    ({ ms, official }) => ms !== null && !official,
  );
  const reason =
    data && data.delta === null
      ? data.deltaUnavailable
        ? t[data.deltaUnavailable]
        : t.noDelta
      : undefined;
  const totals = diff
    ? t.totals(a.lap, b.lap, b.index === bestTime?.index, diff)
    : "";
  return {
    title,
    detail: [totals, reason, `${context}.`, approximate ? at.approximate : ""]
      .filter(Boolean)
      .join(" "),
  };
}

/** Las vueltas ya comparadas: lista, trazas y dónde cambia más. */
export function Comparison({
  state,
  controller,
  picker,
  status,
  updates,
  back,
  clock = Date.now,
  timeZone = recordingZone(),
}: {
  state: AnalysisSnapshot;
  controller?: AnalysisController;
  /** El botón para cambiar de grabación. */
  picker?: ReactNode;
  status?: ReactNode;
  updates: () => void;
  back?: () => void;
  clock?: () => number;
  timeZone?: string;
}) {
  const data = state.comparison;
  const kind = state.compareError;
  const special =
    kind === "analysisIncomparable"
      ? "incomparable"
      : kind === "analysisCancelled"
        ? "cancelled"
        : kind === "analysisTimeout"
          ? "timeout"
          : undefined;
  const leave = back ?? (() => controller?.load());
  const failed = state.error;
  const head = failed
    ? {
        title: analysisErrorText(failed, !!state.selected?.recording)[0],
        detail: undefined,
      }
    : headline(state);
  return (
    <div className="h-an">
      <PageHead title={head.title} detail={head.detail} actions={picker} />
      {status}
      <RecordingHealth state={state} />
      {state.opening ? (
        <AnalysisNotice title={at.opening} help={at.openingHelp} loading>
          <Button onClick={leave}>{at.cancel}</Button>
        </AnalysisNotice>
      ) : failed ? (
        <AnalysisError
          headless
          kind={failed}
          recording={!!state.selected?.recording}
          back={leave}
          retry={() => {
            if (state.selected) controller?.open(state.selected);
          }}
          updates={updates}
        />
      ) : state.opened ? (
        <div className="h-an-grid">
          <LapList
            state={state}
            controller={controller}
            clock={clock}
            timeZone={timeZone}
          />
          {kind ? (
            special ? (
              <div role="alert" className="h-an-middle">
                <AnalysisNotice title={t[special]} help={t[`${special}Help`]}>
                  {special !== "incomparable" && (
                    <Button
                      variant="primary"
                      onClick={() => controller?.compare(true)}
                    >
                      {t.reopen}
                    </Button>
                  )}
                </AnalysisNotice>
              </div>
            ) : (
              <div className="h-an-middle">
                <AnalysisError
                  recording={false}
                  kind={kind}
                  back={leave}
                  retry={() => controller?.compare(true)}
                  updates={updates}
                />
              </div>
            )
          ) : data ? (
            <Traces state={state} controller={controller} data={data} />
          ) : (
            <div className="h-an-middle">
              {state.pair?.a != null && state.pair.b != null ? (
                <AnalysisNotice title={t.loading} loading>
                  <Button onClick={() => controller?.cancelComparison()}>
                    {at.cancel}
                  </Button>
                </AnalysisNotice>
              ) : (
                <AnalysisNotice title={at.needTwo} help={at.twoLaps} />
              )}
            </div>
          )}
          <Changes state={state} controller={controller} />
        </div>
      ) : null}
    </div>
  );
}
