import { useVirtualizer } from "@tanstack/react-virtual";
import { type ReactNode, useEffect, useRef, useState } from "react";
import type { AnalysisRow } from "../../../contract/generated/analysis";
import type { HostError } from "../../../contract/generated/contract";
import type {
  AnalysisController,
  AnalysisSnapshot,
} from "../../app/AnalysisController";
import { recordingZone } from "../../app/analysis-dates";
import {
  lostBlocks,
  orderedSessions,
  recordingBestTime,
  savedLaps,
  untoldCause,
} from "../../app/analysis-laps";
import {
  folderUnusable,
  saveFailure,
} from "../../app/analysis-recording-status";
import { useKept } from "../../app/kept";
import { Icon, type IconName } from "../../assets/icons/Icon";
import {
  date,
  lapTime,
  recordingDateLabel,
  sessionType,
  size,
  analysisText as t,
} from "../../i18n/analysis.es";
import { recordingStatusText } from "../../i18n/recording-status.es";
import { Button } from "../Button";
import { Spinner } from "../Data";
import { SearchInput } from "../Forms";
import { Failure, Loading, PageHead } from "../kit";
import "./analysis.css";
import { useRecordingClock } from "./useRecordingClock";

export function AnalysisNotice({
  title,
  help,
  children,
  icon = "pulse",
  loading = false,
  headless = false,
}: {
  title: string;
  /** El título ya es el de la pantalla. */
  headless?: boolean;
  loading?: boolean;
  icon?: IconName;
  help?: string;
  children?: ReactNode;
}) {
  return (
    <div className="h-panel v-an-notice">
      <div>
        {loading ? <Spinner label={title} /> : <Icon name={icon} />}
        {!headless && <h2>{title}</h2>}
        {help && <p>{help}</p>}
        <div className="v-an-actions">{children}</div>
      </div>
    </div>
  );
}

/** Solo cuando algo faltó: qué se guardó, qué se perdió y por qué. */
export function RecordingHealth({ state }: { state: AnalysisSnapshot }) {
  const row = state.selected;
  const opened = state.opened;
  if (!row || !opened) return null;
  // Issue 2871: lo que guardó una grabación sin cierre confirmado.
  const saved = !opened.finished ? savedLaps(opened.laps) : undefined;
  // Issue 2883: «Completa» solo si se confirmó el final y no se perdió nada.
  const lost = lostBlocks(opened);
  if (opened.finished && !lost) return null;
  // Issue 2884: el motivo va justo tras «Estado», que es lo que explica.
  const failure = saveFailure(state.recordingStatus, row.id);
  return (
    <dl className="h-an-health">
      {[
        [t.state, t.unconfirmed],
        ...(failure ? [[t.reason, t.saveFailure[failure]]] : []),
        ...(saved
          ? [[t.saved, t.savedUntil(saved.complete, saved.partial)]]
          : []),
        ...(lost
          ? [[t.lost, t.lostValue(lost.part, untoldCause(lost.cause, failure))]]
          : []),
      ].map(([label, value]) => (
        <div key={label}>
          <dt>{label}</dt>
          <dd>{value}</dd>
        </div>
      ))}
    </dl>
  );
}

function RecordingRow({
  row,
  state,
  controller,
  now,
  timeZone,
  open,
  index,
  measure,
}: {
  index: number;
  /** Solo en listas largas: mide la fila para colocar las demás. */
  measure?: (node: HTMLTableRowElement | null) => void;
  row: AnalysisRow;
  state: AnalysisSnapshot;
  controller?: AnalysisController;
  now: number;
  timeZone: string;
  open: (row: AnalysisRow) => void;
}) {
  const ref = useRef<HTMLTableRowElement>(null);
  useEffect(() => {
    measure?.(ref.current);
  }, [measure]);
  useEffect(() => {
    if (!ref.current || row.recording || !controller) return;
    const observer = new IntersectionObserver(([entry]) =>
      controller.visibleRow(row.id, entry.isIntersecting),
    );
    observer.observe(ref.current);
    return () => {
      observer.disconnect();
      controller.visibleRow(row.id, false);
    };
  }, [controller, row.id, row.recording]);
  const inspection = state.inspections[row.id];
  const readable =
    inspection && ["complete", "unconfirmed"].includes(inspection.state);
  const latest = readable
    ? orderedSessions(inspection.sessions)[0]?.session
    : undefined;
  const best = recordingBestTime(
    readable ? inspection.sessions : [],
    readable ? inspection.bestLapApproxMs : null,
  );
  const more = readable ? Math.max(0, inspection.sessions.length - 1) : 0;
  const error = state.rowErrors[row.id];
  const status = row.recording
    ? t.recording
    : inspection
      ? t[inspection.state]
      : error === "analysisClosing"
        ? t.closing
        : error === "analysisLocked"
          ? t.locked
          : error === "analysisIncompatible"
            ? t.incompatible
            : error
              ? t.unreadable
              : t.dash;
  // Sin el motivo del indicador: cambiaría con la siguiente grabación (issue 2884).
  const why =
    status === t.unconfirmed
      ? t.incompleteShort
      : status === t.unreadable
        ? t.unreadableShort
        : status === t.incompatible
          ? t.incompatibleShort
          : undefined;
  const track = latest?.trackName;
  const car = [latest?.vehicle, latest?.className].filter(Boolean).join(" · ");
  const name = [
    track || t.track,
    car || t.car,
    ...(more ? [t.moreSessions(more)] : []),
    date(row.startedAtMs, timeZone),
  ].join(", ");
  return (
    <tr ref={ref} data-index={index} onClick={() => open(row)}>
      <td>
        <time
          dateTime={new Date(row.startedAtMs).toISOString()}
          title={date(row.startedAtMs, timeZone)}
        >
          {recordingDateLabel(row.startedAtMs, now, timeZone)}
        </time>
      </td>
      <td className="h-an-track">
        {track ? <strong>{track}</strong> : <em>{t.track}</em>}
        {more > 0 && (
          <small title={t.moreSessionsHelp(more)}>{t.moreSessions(more)}</small>
        )}
      </td>
      <td className="h-an-car">{car ? car : <em>{t.car}</em>}</td>
      <td className="h-an-session-col">{sessionType(latest) ?? t.dash}</td>
      <td className="h-an-number">{readable ? inspection.laps : t.dash}</td>
      <td
        className="h-an-number h-an-best"
        aria-description={best.ms !== null ? t.recordingBest : undefined}
      >
        {lapTime(best.ms, best.official)}
      </td>
      <td className="h-an-number h-an-size">{size(row.sizeBytes)}</td>
      <td className="h-an-status" data-status={status}>
        <span>{status}</span>
        {why && <small>{why}</small>}
      </td>
      <td className="h-an-open">
        <Button
          size="sm"
          aria-label={t.seeRecording(name)}
          onClick={(event) => {
            event.stopPropagation();
            open(row);
          }}
        >
          {t.see}
        </Button>
      </td>
    </tr>
  );
}

/** Con más filas que estas, solo se dibujan las que se ven. */
const allRows = 100;
const rowHeight = 45;

function RecordingTable({
  rows,
  ...shared
}: {
  rows: AnalysisRow[];
  state: AnalysisSnapshot;
  controller?: AnalysisController;
  now: number;
  timeZone: string;
  open: (row: AnalysisRow) => void;
}) {
  const scroll = useRef<HTMLDivElement>(null);
  const head = useRef<HTMLTableRowElement>(null);
  const long = rows.length > allRows;
  const virtual = useVirtualizer({
    count: long ? rows.length : 0,
    getScrollElement: () => scroll.current,
    estimateSize: () => rowHeight,
    getItemKey: (index) => rows[index]?.id ?? index,
    initialRect: { width: 1024, height: 640 },
    overscan: 8,
  });
  // Las columnas no pueden bailar según las filas que haya dibujadas.
  const [widths, setWidths] = useState<number[]>();
  useEffect(() => {
    if (!long || widths) return;
    const measured = Array.from(
      head.current?.cells ?? [],
      (cell) => cell.offsetWidth,
    );
    if (measured.some(Boolean)) setWidths(measured);
  }, [long, widths]);
  const items = long ? virtual.getVirtualItems() : [];
  const before = items[0]?.start ?? 0;
  const after = long ? virtual.getTotalSize() - (items.at(-1)?.end ?? 0) : 0;
  const spacer = (height: number) =>
    height > 0 && (
      <tr>
        <td colSpan={9} style={{ height, padding: 0, border: 0 }} />
      </tr>
    );
  const line = (row: AnalysisRow, index: number) => (
    <RecordingRow
      key={row.id}
      index={index}
      measure={long ? virtual.measureElement : undefined}
      row={row}
      {...shared}
    />
  );
  return (
    <section className="h-panel h-an-tablepanel">
      <div className="h-an-scroll" ref={scroll}>
        <table
          className="h-an-table"
          aria-rowcount={long ? rows.length + 1 : undefined}
        >
          <caption className="v-sr-only">{t.recordings}</caption>
          <thead>
            <tr ref={head}>
              {[
                [t.when2],
                [t.circuit],
                [t.vehicle, "h-an-car"],
                [t.session, "h-an-session-col"],
                [t.sessionColumn, "h-an-number"],
                [t.best, "h-an-number"],
                [t.size, "h-an-number h-an-size"],
                [t.state],
                [t.open, "h-an-open"],
              ].map(([label, name], column) => (
                <th
                  scope="col"
                  key={label}
                  className={name}
                  style={widths && { width: widths[column] }}
                >
                  {name === "h-an-open" ? (
                    <span className="v-sr-only">{label}</span>
                  ) : (
                    label
                  )}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {long ? (
              <>
                {spacer(before)}
                {items.map((item) => line(rows[item.index], item.index))}
                {spacer(after)}
              </>
            ) : (
              rows.map(line)
            )}
          </tbody>
        </table>
      </div>
    </section>
  );
}

export function AnalysisCatalog({
  state,
  controller,
  actions,
  enabled = true,
  status,
  notice,
  open = (row) => controller?.open(row),
  clock = Date.now,
  timeZone = recordingZone(),
}: {
  state: AnalysisSnapshot;
  controller?: AnalysisController;
  actions?: ReactNode;
  enabled?: boolean;
  status?: ReactNode;
  notice?: ReactNode;
  open?: (row: AnalysisRow) => void;
  clock?: () => number;
  timeZone?: string;
}) {
  const now = useRecordingClock(clock, timeZone);
  const [search, setSearch] = useKept("analysis.search", "");
  const [showLoading, setShowLoading] = useState(false);
  useEffect(() => {
    if (!state.loading) {
      setShowLoading(false);
      return;
    }
    const timer = setTimeout(() => setShowLoading(true), 300);
    return () => clearTimeout(timer);
  }, [state.loading]);
  const needle = search.trim().toLocaleLowerCase("es");
  const rows = state.rows.filter((row) => {
    const latest = orderedSessions(state.inspections[row.id]?.sessions)[0]
      ?.session;
    return [
      latest?.trackName || t.track,
      latest?.vehicle || t.car,
      latest?.className,
      sessionType(latest),
      date(row.startedAtMs, timeZone),
    ]
      .join(" ")
      .toLocaleLowerCase("es")
      .includes(needle);
  });
  // Las que aún no se han leído: la búsqueda no las puede encontrar todavía.
  const unread = needle
    ? state.rows.filter(
        (row) =>
          !row.recording &&
          !state.inspections[row.id] &&
          (!state.rowErrors[row.id] ||
            state.rowErrors[row.id] === "analysisClosing"),
      ).length
    : 0;
  const searching = !!needle && !state.loading;
  // biome-ignore lint/correctness/useExhaustiveDependencies: otras filas, otra pasada.
  useEffect(() => {
    if (!searching) return;
    controller?.search?.(true);
    return () => controller?.search?.(false);
  }, [controller, searching, state.rows]);
  const total = state.rows.reduce((sum, row) => sum + row.sizeBytes, 0);
  const limits = state.recordingStatus?.limits;
  const known = !state.loading && !state.error && state.rows.length > 0;
  return (
    <div className="h-an">
      <PageHead
        title={known ? t.recordingsCount(state.rows.length) : t.recordings}
        detail={[
          known ? t.used(size(total)) : "",
          known && limits && limits.maxRecordings > 0
            ? recordingStatusText.quota(limits.maxRecordings, limits.maxBytes)
            : "",
        ]
          .filter(Boolean)
          .join(" ")}
        actions={actions}
      />
      {status}
      {notice}
      {state.loading ? (
        showLoading ? (
          <Loading label={t.loading} rows={6} />
        ) : null
      ) : state.error && folderUnusable(state.recordingStatus) ? (
        // Not a passing failure: trying again would not turn a link into a folder.
        <AnalysisNotice
          icon="stop"
          title={recordingStatusText.folderUnusable}
          help={recordingStatusText.folderUnusableHelp}
        />
      ) : state.error ? (
        <Failure
          title={t.catalogTitle}
          detail={t.catalogHelp}
          retry={controller?.load}
          retryLabel={t.retry}
        />
      ) : (
        <>
          <div className="h-an-search">
            <SearchInput
              label={t.search}
              clearLabel={t.clear}
              value={search}
              onChange={setSearch}
            />
          </div>
          {unread > 0 && <p role="status">{t.stillReading(unread)}</p>}
          {rows.length ? (
            <RecordingTable
              rows={rows}
              state={state}
              controller={controller}
              now={now}
              timeZone={timeZone}
              open={open}
            />
          ) : (
            !unread && <AnalysisNotice title={t.noResults} />
          )}
        </>
      )}
    </div>
  );
}

/** Qué ha pasado y qué se puede hacer, según el fallo. */
export function analysisErrorText(
  kind: HostError["kind"],
  recording: boolean,
): readonly [string, string] {
  return recording
    ? [t.recordingTitle, t.recordingHelp]
    : kind === "analysisClosing"
      ? [t.closingTitle, t.closingHelp]
      : kind === "analysisLocked"
        ? [t.lockedTitle, t.lockedHelp]
        : kind === "analysisIncompatible"
          ? [t.incompatibleTitle, t.incompatibleHelp]
          : kind === "analysisNotFound"
            ? [t.missingTitle, t.missingHelp]
            : kind === "analysisChanged"
              ? [t.changedTitle, t.changedHelp]
              : kind === "analysisTooLarge"
                ? [t.largeTitle, t.largeHelp]
                : kind === "analysisTimeout"
                  ? [t.timeoutTitle, t.timeoutHelp]
                  : [t.unreadableTitle, t.unreadableHelp];
}

export function AnalysisError({
  kind,
  recording,
  back,
  retry,
  updates,
  headless = false,
}: {
  headless?: boolean;
  kind: HostError["kind"];
  recording: boolean;
  back: () => void;
  retry: () => void;
  updates: () => void;
}) {
  const [title, help] = analysisErrorText(kind, recording);
  const closing = kind === "analysisClosing";
  const onlyBack =
    recording ||
    closing ||
    ["analysisNotFound", "analysisChanged", "analysisTooLarge"].includes(kind);
  return (
    <AnalysisNotice
      icon={recording || closing || kind === "analysisLocked" ? "lock" : "x"}
      title={title}
      headless={headless}
      help={help}
    >
      {!onlyBack && (
        <Button onClick={kind === "analysisIncompatible" ? updates : retry}>
          {kind === "analysisIncompatible" ? t.updates : t.retry}
        </Button>
      )}
      <Button onClick={back}>{t.back}</Button>
    </AnalysisNotice>
  );
}
