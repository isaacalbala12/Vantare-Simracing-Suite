import { type ReactNode, useEffect, useRef, useState } from "react";
import type { AnalysisGameRow } from "../../../contract/analysis-validation";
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
}: {
  row: AnalysisRow;
  state: AnalysisSnapshot;
  controller?: AnalysisController;
  now: number;
  timeZone: string;
  open: (row: AnalysisRow) => void;
}) {
  const ref = useRef<HTMLTableRowElement>(null);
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
  const recorded = (row as AnalysisGameRow).game;
  const game = recorded ? t.games[recorded] : t.unknownGame;
  const car = [latest?.vehicle, latest?.className].filter(Boolean).join(" · ");
  const name = [
    track || t.track,
    car || t.car,
    ...(more ? [t.moreSessions(more)] : []),
    game,
    date(row.startedAtMs, timeZone),
  ].join(", ");
  return (
    <tr ref={ref} onClick={() => open(row)}>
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
        <small>{game}</small>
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
  const [search, setSearch] = useState("");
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
          {!rows.length ? (
            <AnalysisNotice title={t.noResults} />
          ) : (
            <section className="h-panel h-an-tablepanel">
              <div className="h-an-scroll">
                <table className="h-an-table">
                  <caption className="v-sr-only">{t.recordings}</caption>
                  <thead>
                    <tr>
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
                      ].map(([label, name]) => (
                        <th scope="col" key={label} className={name}>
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
                    {rows.map((row) => (
                      <RecordingRow
                        key={row.id}
                        row={row}
                        state={state}
                        controller={controller}
                        now={now}
                        timeZone={timeZone}
                        open={open}
                      />
                    ))}
                  </tbody>
                </table>
              </div>
            </section>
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
