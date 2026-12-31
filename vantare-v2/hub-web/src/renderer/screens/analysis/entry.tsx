import { useEffect, useRef } from "react";
import type { AnalysisRow } from "../../../contract/generated/analysis";
import { useAnalysis } from "../../app/AnalysisState";
import type { Pair } from "../../app/analysis-comparison";
import { recordingZone } from "../../app/analysis-dates";
import { orderedSessions } from "../../app/analysis-laps";
import {
  deletedRecordings,
  folderUnusable,
} from "../../app/analysis-recording-status";
import { useKept, useMemory } from "../../app/kept";
import { useRefreshFailed } from "../../app/refresh-failed";
import { SectionChrome, SectionPanel } from "../../app/SectionChrome";
import { useSettings } from "../../app/SettingsState";
import { useUi } from "../../app/UiState";
import {
  lapTime,
  recordingDateLabel,
  size,
  analysisText as t,
} from "../../i18n/analysis.es";
import { AnalysisCatalog, AnalysisNotice } from "../../ui/analysis/Analysis";
import { Comparison } from "../../ui/analysis/Comparison";
import {
  RecordingPruneNotice,
  RecordingStatus,
} from "../../ui/analysis/RecordingStatus";
import { NoRecordings, RecordSwitch } from "../../ui/analysis/Screens";
import { Button } from "../../ui/Button";
import {
  Loading,
  MenuButton,
  type MenuEntry,
  Page,
  PageHead,
} from "../../ui/kit";

type Tab = "laps" | "recordings";

export default function Analysis({
  clock = Date.now,
  timeZone = recordingZone(),
}: {
  clock?: () => number;
  timeZone?: string;
}) {
  const state = useAnalysis();
  const settings = useSettings();
  const navigate = useUi((s) => s.navigate);
  const goSettings = useUi((s) => s.openSettings);
  const dismissed = useUi((s) => s.acknowledgedAnalysisPrune);
  const acknowledge = useUi((s) => s.acknowledgeAnalysisPrune);
  const [tab, setTab] = useKept<Tab>("analysis.tab", "laps");
  // Lo que se estaba mirando, para volver a ello desde Grabaciones.
  const store = useMemory();
  const memory = useRef(
    store.get<{ id?: string; pair?: Pair; restore?: boolean }>(
      "analysis.looking",
    ) ?? {},
  );
  // Cada grabación se abre sola una vez: si el host la cancela, no se insiste.
  const tried = useRef(new Set<string>());
  // Circuitos ya leídos: el catálogo no los da y no se adivinan.
  const tracks = useRef(
    store.get<Map<string, string>>("analysis.tracks") ??
      new Map<string, string>(),
  );
  const controller = state.controller;
  const denied =
    !state.access.analysis || !state.access.verified || state.access.blocked;
  const candidate =
    state.rows.find((row) => row.id === memory.current.id && !row.recording) ??
    state.rows.find((row) => !row.recording);

  for (const [id, inspection] of Object.entries(state.inspections)) {
    const track = orderedSessions(inspection.sessions)[0]?.session.trackName;
    if (track) tracks.current.set(id, track);
  }
  const openTrack = orderedSessions(state.opened?.sessions)[0]?.session
    .trackName;
  if (state.selected && openTrack)
    tracks.current.set(state.selected.id, openTrack);

  useEffect(() => {
    if (
      tab !== "laps" ||
      !controller ||
      state.loading ||
      state.error ||
      state.selected ||
      !candidate ||
      tried.current.has(candidate.id)
    )
      return;
    tried.current.add(candidate.id);
    memory.current.restore = candidate.id === memory.current.id;
    controller.open(candidate);
  });

  useRefreshFailed(!!state.stale);
  // Lo mirado y los circuitos leídos, para la vuelta.
  useEffect(() => {
    const epoch = store.epoch();
    return () => {
      if (epoch !== store.epoch()) return;
      store.set("analysis.looking", memory.current);
      store.set("analysis.tracks", tracks.current);
    };
  }, [store]);

  // Se abre ya comparado: tu mejor vuelta y la segunda.
  const { opened, pair, compareView, compareError } = state;
  const openedId = state.selected?.id;
  useEffect(() => {
    if (!controller || !opened || compareView || compareError) return;
    const kept = memory.current;
    if (
      kept.restore &&
      kept.id === openedId &&
      kept.pair?.a != null &&
      kept.pair.b != null
    ) {
      kept.restore = false;
      controller.select("a", kept.pair.a);
      controller.select("b", kept.pair.b);
      return;
    }
    if (pair?.a != null && pair.b != null) controller.compare();
  }, [controller, opened, pair, compareView, compareError, openedId]);

  const toList = () => {
    setTab("recordings");
    if (state.selected) {
      memory.current = { id: state.selected.id, pair: state.pair };
      tried.current.clear();
      controller?.load();
    }
  };
  const openRow = (row: AnalysisRow) => {
    setTab("laps");
    tried.current.add(row.id);
    // Elegida una, no se abre otra sola.
    if (candidate) tried.current.add(candidate.id);
    memory.current = {};
    controller?.open(row);
  };
  // Sin nada que abrir ya (cancelado por el host), se enseña la lista.
  const fallback =
    tab === "laps" &&
    !state.loading &&
    !state.selected &&
    !!candidate &&
    tried.current.has(candidate.id);
  const current: Tab = fallback ? "recordings" : tab;

  const enabled = settings.view?.general.grabacion ?? true;
  const initial = settings.recordingAtStart;
  const record = (
    <RecordSwitch
      checked={enabled}
      disabled={!settings.view || settings.view.protected || !!settings.error}
      pending={settings.pending}
      onChange={(value) => settings.update({ field: "grabacion", value })}
    />
  );
  const statusProps = {
    state,
    enabled,
    enabledAtStart: initial,
    undo:
      initial !== undefined && enabled !== initial
        ? () => settings.update({ field: "grabacion", value: initial })
        : undefined,
    undoDisabled:
      settings.pending || settings.view?.protected || !!settings.error,
    clock,
    timeZone,
  };
  const batch = deletedRecordings(state.recordingStatus);
  const rowName = (row: AnalysisRow) =>
    tracks.current.get(row.id) ??
    recordingDateLabel(row.startedAtMs, clock(), timeZone);
  const menu: MenuEntry[] = [
    ...state.rows.slice(0, 12).map((row) => {
      const track = tracks.current.get(row.id);
      const best = state.inspections[row.id]?.bestLapApproxMs;
      return {
        id: row.id,
        label: rowName(row),
        detail: track
          ? recordingDateLabel(row.startedAtMs, clock(), timeZone)
          : size(row.sizeBytes),
        trailing: row.recording
          ? t.recording
          : best != null
            ? lapTime(best)
            : undefined,
        checked: state.selected?.id === row.id,
        disabled: row.recording,
        onSelect: () => openRow(row),
      };
    }),
    { id: "line", separator: true },
    { id: "all", label: t.all, icon: "folder", onSelect: toList },
  ];
  const picker = state.selected && (
    <MenuButton label={t.pick} items={menu} align="end">
      {tracks.current.has(state.selected.id)
        ? `${rowName(state.selected)}, ${recordingDateLabel(state.selected.startedAtMs, clock(), timeZone)}`
        : rowName(state.selected)}
    </MenuButton>
  );

  const catalog = (
    <AnalysisCatalog
      state={state}
      controller={controller}
      actions={record}
      enabled={enabled}
      status={
        <RecordingStatus
          {...statusProps}
          hidden={!!state.error && folderUnusable(state.recordingStatus)}
        />
      }
      notice={
        batch &&
        batch.key !== dismissed && (
          <RecordingPruneNotice
            batch={batch}
            clock={clock}
            timeZone={timeZone}
            acknowledge={() => acknowledge(batch.key)}
          />
        )
      }
      open={openRow}
      clock={clock}
      timeZone={timeZone}
    />
  );
  const empty =
    !denied && !state.loading && !state.error && state.rows.length === 0;

  return (
    <>
      <SectionChrome
        title={t.title}
        rail={false}
        tabs={[
          { id: "laps", etiqueta: t.laps, visible: true },
          { id: "recordings", etiqueta: t.recordings, visible: true },
        ]}
        activeTab={current}
        onTabChange={(id) => {
          if (id === "recordings") toList();
          else {
            tried.current.clear();
            setTab("laps");
          }
        }}
      />
      <SectionPanel activeTab={current}>
        <Page>
          {denied ? (
            <>
              <PageHead title={t.title} />
              <AnalysisNotice
                icon="lock"
                title={
                  state.access.verified && !state.access.blocked
                    ? t.denied
                    : t.signIn
                }
                help={
                  state.access.verified && !state.access.blocked
                    ? t.deniedHelp
                    : t.signInHelp
                }
              >
                <Button variant="primary" onClick={() => goSettings("account")}>
                  {t.account}
                </Button>
              </AnalysisNotice>
            </>
          ) : empty ? (
            <NoRecordings
              enabled={enabled}
              record={record}
              status={<RecordingStatus {...statusProps} problemsOnly />}
              goHome={() => navigate("home")}
            />
          ) : current === "recordings" || (!state.selected && state.error) ? (
            catalog
          ) : state.selected ? (
            <Comparison
              state={state}
              controller={controller}
              picker={picker}
              status={<RecordingStatus {...statusProps} problemsOnly />}
              updates={() => goSettings("updates")}
              back={toList}
              clock={clock}
              timeZone={timeZone}
            />
          ) : state.loading ? (
            <Loading label={t.loading} rows={6} />
          ) : (
            <AnalysisNotice title={t.noReadable} help={t.noReadableHelp} />
          )}
        </Page>
      </SectionPanel>
    </>
  );
}
