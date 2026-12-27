import { useEffect, useRef, useState } from "react";
import type { AnalysisSnapshot } from "../../app/AnalysisController";
import { recordingZone } from "../../app/analysis-dates";
import {
  type deletedRecordings,
  recordingIndicator,
  recordingUsage,
} from "../../app/analysis-recording-status";
import {
  analysisText as a,
  recordingDateLabel,
  size,
} from "../../i18n/analysis.es";
import { recordingStatusText as t } from "../../i18n/recording-status.es";
import { Button } from "../Button";
import { Badge, Callout } from "../Data";
import "./recording-status.css";
import { useRecordingClock } from "./useRecordingClock";

/** Qué está haciendo la grabación. Sin nada raro, solo lo oye el lector de pantalla. */
export function RecordingStatus({
  state,
  enabled,
  enabledAtStart,
  undo,
  undoDisabled,
  problemsOnly = false,
  hidden = false,
  clock = Date.now,
  timeZone = recordingZone(),
}: {
  state: AnalysisSnapshot;
  enabled: boolean;
  enabledAtStart?: boolean;
  undo?: () => void;
  undoDisabled?: boolean;
  /** En Vueltas solo se dice si algo va mal. */
  problemsOnly?: boolean;
  /** La pantalla ya lo dice: aquí solo se anuncia. */
  hidden?: boolean;
  clock?: () => number;
  timeZone?: string;
}) {
  const now = useRecordingClock(clock, timeZone);
  if (state.recordingStatusPending) return null;
  const status = state.recordingStatus;
  const usage =
    status && !state.error && status.limits.maxRecordings > 0
      ? recordingUsage(state.rows, status.limits)
      : undefined;
  const kind = recordingIndicator(
    status,
    enabled,
    enabledAtStart,
    !!usage?.atLimit,
    state.rows.some((row) => row.recording),
  );
  const tone =
    kind === "recording" || kind === "limit"
      ? "live"
      : kind === "stopped" || kind === "folderUnusable"
        ? "err"
        : kind === "degraded" ||
            kind === "quotaUnmet" ||
            kind.startsWith("pending")
          ? "warn"
          : "neutral";
  const quiet =
    hidden ||
    kind === "idle" ||
    (problemsOnly &&
      !(
        kind === "stopped" ||
        kind === "folderUnusable" ||
        kind === "degraded" ||
        kind === "quotaUnmet"
      ));
  const pruneIncomplete =
    kind === "degraded" && status?.cause === "pruneIncomplete";
  const help =
    kind === "recording" &&
    status &&
    Number.isFinite(new Date(status.startedAtMs).getTime())
      ? `${t.started(status.startedAtMs, now, timeZone)} ${t.recordingHelp}`
      : pruneIncomplete
        ? t.pruneIncompleteHelp
        : t[`${kind}Help`];
  return (
    <div className={quiet ? "v-sr-only" : "h-an-status"} data-kind={kind}>
      <Badge tone={tone} dot>
        <span role="status">{pruneIncomplete ? t.recording : t[kind]}</span>
      </Badge>
      {!quiet && <p>{help}</p>}
      {!quiet && kind.startsWith("pending") && undo && (
        <Button size="sm" onClick={undo} disabled={undoDisabled}>
          {a.undo}
        </Button>
      )}
    </div>
  );
}

export function RecordingPruneNotice({
  batch,
  clock = Date.now,
  timeZone = recordingZone(),
  acknowledge,
}: {
  batch: NonNullable<ReturnType<typeof deletedRecordings>>;
  clock?: () => number;
  timeZone?: string;
  acknowledge: () => void;
}) {
  const now = useRecordingClock(clock, timeZone);
  const [list, setList] = useState(false);
  const heading = useRef<HTMLParagraphElement>(null);
  useEffect(() => {
    if (list) heading.current?.focus();
  }, [list]);
  return (
    <div className="h-an-prune">
      <Callout
        title={t.pruneTitle(batch.items.length)}
        actions={
          <div className="v-an-prune-actions">
            <Button
              size="sm"
              aria-expanded={list}
              onClick={() => setList(!list)}
            >
              {t.seePrune}
            </Button>
            <Button
              size="sm"
              onClick={(event) => {
                event.currentTarget
                  .closest('[role="tabpanel"]')
                  ?.querySelector("h1")
                  ?.focus();
                acknowledge();
              }}
            >
              {t.acknowledge}
            </Button>
          </div>
        }
      >
        {t.pruneSummary(
          recordingDateLabel(batch.atMs, now, timeZone),
          batch.bytes,
        )}
        {list && (
          <>
            <p ref={heading} tabIndex={-1}>
              {t.pruneList(
                recordingDateLabel(batch.atMs, now, timeZone),
                batch.items.length,
              )}
            </p>
            <ul className="v-an-prune-list">
              {batch.items.map((item) => (
                <li key={item.name}>
                  <span>
                    {recordingDateLabel(item.modifiedAtMs, now, timeZone)}
                  </span>
                  <span>{size(item.sizeBytes)}</span>
                </li>
              ))}
            </ul>
          </>
        )}
      </Callout>
    </div>
  );
}
