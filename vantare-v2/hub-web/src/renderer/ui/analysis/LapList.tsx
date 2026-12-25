import { useState } from "react";
import type {
  AnalysisLap,
  AnalysisSessionSummary,
} from "../../../contract/generated/analysis";
import type {
  AnalysisController,
  AnalysisSnapshot,
} from "../../app/AnalysisController";
import { comparable } from "../../app/analysis-comparison";
import {
  groupSessionLaps,
  lapDataKind,
  lapTime,
  orderedSessions,
  recordingBestTime,
  summarizeLaps,
} from "../../app/analysis-laps";
import { hasSectors, lapSectors } from "../../app/analysis-sectors";
import {
  comma,
  decimal,
  lapTime as formatLapTime,
  sessionType,
  analysisText as t,
} from "../../i18n/analysis.es";
import { Button } from "../Button";
import { WindowDialog } from "../WindowDialog";
import { LapChoices } from "./LapChoices";
import { AnalysisLaps } from "./RecordingDetail";

/** La suma de los tres mejores sectores, solo en un mismo circuito. */
function idealTime(
  laps: readonly AnalysisLap[],
  sessions: readonly AnalysisSessionSummary[],
) {
  const circuits = new Set(
    sessions.flatMap((s) => (s.trackName ? [s.trackName] : [])),
  );
  if (circuits.size > 1 || !hasSectors(laps)) return null;
  const best = [Infinity, Infinity, Infinity];
  for (const lap of laps) {
    const sectors = lapSectors(lap);
    sectors?.forEach((ms, i) => {
      best[i] = Math.min(best[i], ms);
    });
  }
  return best[0] + best[1] + best[2];
}

function LapItem({
  lap,
  best,
  state,
  controller,
}: {
  lap: AnalysisLap;
  best: number | null;
  state: AnalysisSnapshot;
  controller?: AnalysisController;
}) {
  const { ms, official } = lapTime(lap);
  const delta = ms === null || best === null ? null : ms - best;
  const usable = comparable(lap);
  return (
    <li className="h-an-lap" data-best={delta === 0 || undefined}>
      <span className="h-an-lap-n">{lap.lap}</span>
      {ms === null ? (
        <span className="h-an-lap-state">{t[lapDataKind(lap)]}</span>
      ) : (
        <>
          <b>
            {formatLapTime(ms, official)}
            {delta === 0 && (
              <span className="v-sr-only">{`, ${t.yourBest}`}</span>
            )}
          </b>
          <span className="h-an-lap-delta">
            {delta === null || delta === 0 ? "" : `+${comma(delta / 1000, 2)}`}
          </span>
        </>
      )}
      {usable && <LapChoices lap={lap} state={state} controller={controller} />}
    </li>
  );
}

/** La columna de vueltas: tu mejor en verde y los botones A y B de cada una. */
export function LapList({
  state,
  controller,
  clock,
  timeZone,
}: {
  state: AnalysisSnapshot;
  controller?: AnalysisController;
  clock: () => number;
  timeZone: string;
}) {
  const [data, setData] = useState(false);
  const opened = state.opened;
  const laps = opened?.laps ?? [];
  const sessions = orderedSessions(opened?.sessions);
  const summary = summarizeLaps(laps);
  const best = recordingBestTime(opened?.sessions ?? [], summary.bestTime);
  const bestMs = summary.bestTime;
  const ideal = idealTime(laps, opened?.sessions ?? []);
  const grouped = (opened?.sessions.length ?? 0) > 1;
  return (
    <section className="h-panel h-an-laps" aria-label={t.lapsTitle}>
      <div className="h-panel-title">
        <h2>{t.lapsTitle}</h2>
        {best.ms !== null && (
          <small>{t.bestShort(formatLapTime(best.ms, best.official))}</small>
        )}
        <span className="h-end">
          <Button size="sm" variant="ghost" onClick={() => setData(true)}>
            {t.data}
          </Button>
        </span>
      </div>
      <div className="h-an-scroll">
        {groupSessionLaps(laps, sessions).map(
          ({ session, position, number, laps: group }) => (
            <div key={position ?? "unassigned"}>
              {grouped && session && number !== undefined && (
                <h3 className="h-an-session">
                  {sessionType(session) ?? t.sessionNumber(number)}
                </h3>
              )}
              <ul>
                {group.map((lap) => (
                  <LapItem
                    key={lap.index}
                    lap={lap}
                    best={bestMs}
                    state={state}
                    controller={controller}
                  />
                ))}
              </ul>
            </div>
          ),
        )}
      </div>
      <dl className="h-an-totals">
        {(
          [
            [t.mean, formatLapTime(summary.mean, summary.meanOfficial)],
            ...(ideal === null ? [] : [[t.ideal, formatLapTime(ideal, true)]]),
            [
              t.maxSpeed,
              summary.maxSpeed === null
                ? t.dash
                : `${decimal(Math.round(summary.maxSpeed))} ${t.kmh}`,
            ],
          ] as [string, string][]
        ).map(([label, value]) => (
          <div key={label}>
            <dt>{label}</dt>
            <dd>{value}</dd>
          </div>
        ))}
      </dl>
      <WindowDialog.Root open={data} onOpenChange={setData}>
        <WindowDialog.Portal>
          <WindowDialog.Backdrop className="v-backdrop" />
          <WindowDialog.Popup className="v-dialog h h-an-dialog">
            <div className="h-an-dialog-head">
              <WindowDialog.Title>{t.dataTitle}</WindowDialog.Title>
              <WindowDialog.Close render={<Button size="sm" />}>
                {t.close}
              </WindowDialog.Close>
            </div>
            {data && (
              <AnalysisLaps state={state} clock={clock} timeZone={timeZone} />
            )}
          </WindowDialog.Popup>
        </WindowDialog.Portal>
      </WindowDialog.Root>
    </section>
  );
}
