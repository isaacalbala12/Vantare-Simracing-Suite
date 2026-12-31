import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { isCalendarAlerts } from "../../../contract/calendar-config-validation";
import {
  calendarAlertLeads,
  calendarBandModes,
  calendarDayMinutes,
  calendarDays,
  calendarDefaultAlerts,
  calendarSeriesLimit,
  calendarStartsLimit,
} from "../../../contract/generated/calendar";
import { useDrafts } from "../../app/drafts";
import { useHost } from "../../app/Host";
import { useKept } from "../../app/kept";
import { useRace } from "../../app/Race";
import { SectionChrome, SectionPanel } from "../../app/SectionChrome";
import { useSettings } from "../../app/SettingsState";
import { useUi } from "../../app/UiState";
import { Glyph } from "../../assets/icons/Glyph";
import { calendarText as text } from "../../i18n/calendar";
import { calendarAlertsText } from "../../i18n/calendarAlerts";
import { calendarHubText as hubText } from "../../i18n/calendarHub";
import { calendarIcsText } from "../../i18n/calendarIcs";
import { calendarLaunchText } from "../../i18n/calendarLaunch";
import { undoText } from "../../i18n/undo.es";
import { useCalendarQARuns } from "../../qa/calendar-runs";
import { Button } from "../../ui/Button";
import { CalendarAlertsDialog } from "../../ui/CalendarAlertsDialog";
import { CalendarBandControls } from "../../ui/CalendarBandControls";
import { CalendarIcsDialog } from "../../ui/CalendarIcsDialog";
import { CalendarLaunchStatus } from "../../ui/CalendarLaunchStatus";
import { CalendarPreferencesFailure } from "../../ui/CalendarPreferencesFailure";
import { CalendarSeriesView } from "../../ui/CalendarSeriesView";
import { Agenda, type AgendaState } from "../../ui/calendar/Agenda";
import { Events } from "../../ui/calendar/Events";
import { Expired } from "../../ui/calendar/Expired";
import { cityName } from "../../ui/calendar/format";
import {
  type CalendarHealth,
  HeadActions,
} from "../../ui/calendar/HeadActions";
import { Split, Warning } from "../../ui/calendar/Layout";
import { Mine } from "../../ui/calendar/Mine";
import { SeriesPanel } from "../../ui/calendar/SeriesPanel";
import {
  noFilters,
  Upcoming,
  type UpcomingFilters,
} from "../../ui/calendar/Upcoming";
import { clock } from "../../ui/calendarDate";
import { Empty, Failure, Loading, Page, PageHead } from "../../ui/kit";
import { useToastManager } from "../../ui/Layers";
import { useUndo } from "../../ui/undo";
import { type CalendarAlertChange, undoAlertChange } from "./AlertChange";
import { useCalendarHistory } from "./CalendarHistory";
import { useCalendarIcs } from "./CalendarIcsState";
import { useCalendarLaunch } from "./CalendarLaunch";
import { useCalendarLauncher } from "./CalendarLauncher";
import { useCalendarNoticeTest } from "./CalendarNoticeTest";
import { restoreAlert, useCalendarPreferences } from "./CalendarPreferences";
import { useCalendar } from "./CalendarState";
import { publication, starts } from "./schedule";

export default function CalendarEntry() {
  const toast = useToastManager();
  const navigate = useUi((ui) => ui.navigate);
  const settings = useSettings();
  const windowsEnabled =
    settings.view?.general.toasts === true && !settings.view.protected;
  const windowsDisabledReason = windowsEnabled
    ? undefined
    : settings.view?.protected
      ? calendarAlertsText.windowsUnavailable
      : settings.view
        ? calendarAlertsText.windowsDisabled
        : settings.loading
          ? calendarAlertsText.windowsLoading
          : calendarAlertsText.windowsUnavailable;
  const [alertsOpen, setAlertsOpen] = useState(false);
  const alertsOrigin = useRef<HTMLElement | null>(null);
  const openAlerts = () => {
    alertsOrigin.current =
      document.activeElement instanceof HTMLElement
        ? document.activeElement
        : null;
    setAlertsOpen(true);
  };
  const returnAlertsFocus = () =>
    alertsOrigin.current?.isConnected ? alertsOrigin.current : false;
  const [activeTab, setActiveTab] = useKept("calendar.tab", "upcoming");
  const [filters, setFilters] = useKept<UpcomingFilters>(
    "calendar.filters",
    noFilters,
  );
  const [agenda, setAgenda] = useKept<AgendaState>("calendar.agenda", {
    span: "week",
    offset: 0,
  });
  // La salida que enseña la ficha; sin elegir, la próxima carrera.
  const [selection, setSelection] = useKept<
    { id: string; at?: number } | undefined
  >("calendar.selection", undefined);
  const openSheet = (id: string, at?: number) => {
    setSelection({ id, at });
    setSelectedSerie(undefined);
    setActiveTab("upcoming");
  };
  const [selectedSerie, setSelectedSerie] = useKept<string | undefined>(
    "calendar.series",
    undefined,
  );
  const origin = useRef<
    { id: string; element: HTMLElement | null } | undefined
  >(undefined);
  const openSerie = (id: string) => {
    if (!selectedSerie)
      origin.current = {
        id,
        element:
          document.activeElement instanceof HTMLElement &&
          document.activeElement.dataset.calendarSeries === id
            ? document.activeElement
            : null,
      };
    setSelectedSerie(id);
  };
  useLayoutEffect(() => {
    if (selectedSerie || !origin.current) return;
    const previous = origin.current;
    origin.current = undefined;
    const target = previous.element?.isConnected
      ? previous.element
      : [
          ...document.querySelectorAll<HTMLElement>("[data-calendar-series]"),
        ].find((node) => node.dataset.calendarSeries === previous.id);
    (
      target ??
      document.querySelector<HTMLElement>('[role="tab"][aria-selected="true"]')
    )?.focus({ preventScroll: true });
  }, [selectedSerie]);

  const [icsOpen, setIcsOpen] = useState(false);
  const icsOrigin = useRef<HTMLElement | null>(null);
  const openIcs = () => {
    icsOrigin.current =
      document.activeElement instanceof HTMLElement
        ? document.activeElement
        : null;
    setIcsOpen(true);
  };
  const returnIcsFocus = () =>
    icsOrigin.current?.isConnected ? icsOrigin.current : false;
  const state = useCalendar(),
    preferences = useCalendarPreferences(state.allowed),
    launcher = useCalendarLauncher(state.allowed);
  const launchState = useCalendarLaunch(state.allowed, launcher.capture, () =>
    preferences.reload(),
  );
  const [launchFocusRequest, requestLaunchFocus] = useState(0);
  // El aviso cancelado desaparece: el foco vuelve a «A las …» de la ficha.
  useLayoutEffect(() => {
    if (!launchFocusRequest) return;
    (
      document.querySelector<HTMLElement>(
        "[data-calendar-program] button:not(:disabled)",
      ) ??
      document.querySelector<HTMLElement>('[role="tab"][aria-selected="true"]')
    )?.focus({ preventScroll: true });
  }, [launchFocusRequest]);
  const cancelLaunch = async (id: string) => {
    if (await launchState.cancel(id)) {
      setActiveTab("upcoming");
      setSelectedSerie(undefined);
      requestLaunchFocus((value) => value + 1);
    }
  };
  const ics = useCalendarIcs(icsOpen, state.allowed);
  useEffect(() => {
    if (!state.allowed) {
      setAlertsOpen(false);
      setIcsOpen(false);
      setSelectedSerie(undefined);
      setSelection(undefined);
      setFilters(noFilters);
      setAgenda({ span: "week", offset: 0 });
    }
  }, [state.allowed, setSelectedSerie, setSelection, setFilters, setAgenda]);
  const { hello, client } = useHost();
  const runs = useCalendarQARuns(state.allowed && hello?.demo === true);
  const raw = state.view;
  const view = raw && {
    ...raw,
    utc: preferences.config?.utc ?? raw.utc,
    following: preferences.config?.following ?? raw.following,
  };
  const { schedule, previous } = view
    ? publication(view, state.now, calendarSeriesLimit)
    : { schedule: null, previous: null };
  const utc = view?.utc ?? false;
  const following = view?.following ?? [];
  const { next } = useRace();
  // Inicio pide abrir la ficha de una salida concreta.
  const requested = useUi((ui) => ui.raceRequested);
  const consumeRequest = useUi((ui) => ui.consumeRace);
  useEffect(() => {
    if (!requested || !state.loaded) return;
    consumeRequest();
    setSelection(requested);
    setSelectedSerie(undefined);
    setActiveTab("upcoming");
  }, [
    requested,
    state.loaded,
    consumeRequest,
    setSelection,
    setSelectedSerie,
    setActiveTab,
  ]);
  const alerts = preferences.config?.alerts ?? {
    ...calendarDefaultAlerts,
    bands: [],
    slots: [],
    channels: { ...calendarDefaultAlerts.channels },
  };
  const alertsState =
    preferences.config?.documents.alerts ??
    (preferences.failure ? "unavailable" : "loading");
  const noticeTest = useCalendarNoticeTest(
    alertsOpen && state.allowed && alertsState === "ready" && windowsEnabled,
  );
  const alertsValid = isCalendarAlerts(alerts);
  // Quitar un aviso se hace al momento y ofrece «Deshacer».
  const offerUndo = useUndo();
  const drafts = useDrafts();
  const changeAlert = async (change: CalendarAlertChange) => {
    const inverse = undoAlertChange(alerts, change);
    const epoch = drafts.epoch();
    const alive = () => drafts.epoch() === epoch;
    if (!(await preferences.alertSaved(change)) || !inverse || !client) return;
    if (!alive()) return;
    offerUndo({
      title: inverse.kind === "band" ? undoText.band : undoText.alert,
      undo: () =>
        void restoreAlert(client, inverse, alive).catch(() =>
          toast.add({ title: undoText.restoreFailed, type: "err" }),
        ),
    });
  };
  const preferencesFailure = preferences.failure ? (
    <CalendarPreferencesFailure
      failure={preferences.failure}
      canRetry={preferences.canRetry}
      onRetry={() => void preferences.retry()}
      onDiscard={preferences.discard}
    />
  ) : undefined;
  const toggleSlot = preferences.canAlerts
    ? (id: string, at: number) =>
        void preferences.alert({
          kind: "slot",
          id,
          at: Math.trunc(at / 1000),
          enabled: !alerts.slots.some(
            (slot) => slot.seriesId === id && slot.at * 1000 === at,
          ),
        })
    : undefined;
  const history = useCalendarHistory(
    state.allowed && !!selectedSerie,
    schedule?.validFrom ?? "",
  );
  const health: CalendarHealth = !state.loaded
    ? "loading"
    : schedule
      ? !state.connected
        ? "offline"
        : !view?.official || Date.parse(view.official.validUntil) <= state.now
          ? "fallback"
          : "ok"
      : previous
        ? "expired"
        : "missing";
  const follow = (id: string, followed: boolean) =>
    void preferences.follow(id, followed);
  const actions = (
    <HeadActions
      view={view}
      health={health}
      now={state.now}
      busy={state.busy}
      check={state.check}
      canUtc={preferences.canUtc}
      onAlerts={openAlerts}
      onExport={openIcs}
      onRefresh={() => void state.refresh()}
      onUtc={(value) => void preferences.utc(value)}
    />
  );
  const corrupted =
    view?.invalidCache ||
    (preferences.config &&
      Object.values(preferences.config.documents).some(
        (status) => status !== "ready",
      ));
  const notice = (
    <>
      <CalendarLaunchStatus
        value={launchState.view}
        busy={launchState.busy}
        utc={utc}
        onCancel={(id) => void cancelLaunch(id)}
      />
      {launchState.failure && (
        <p role="alert">
          {launchState.failure === "launcherConflict" ||
          launchState.failure === "calendarConflict"
            ? calendarLaunchText.changed
            : calendarLaunchText.rejected}
        </p>
      )}
      {state.failure && (
        <Failure
          title={text.failed}
          retry={() => void state.refresh()}
          retryLabel={text.retry}
        />
      )}
      {corrupted && (
        <Warning
          text={text.corrupted}
          retry={() => void preferences.reload()}
          retryLabel={text.retry}
          disabled={preferences.busy}
        />
      )}
      {preferencesFailure}
      {launcher.failure && <p role="alert">{text.launchFailed}</p>}
    </>
  );
  const shown =
    schedule?.series.find((series) => series.id === selection?.id) ??
    schedule?.series.find((series) => series.id === next?.series.id) ??
    (schedule
      ? [
          schedule.series.filter((s) => following.includes(s.id)),
          schedule.series,
        ]
          .flat()
          .at(0)
      : undefined);
  const headline = () => {
    if (!schedule) return { title: text.section, detail: "" };
    const until = state.now + 90 * 60_000;
    const departures = schedule.series.flatMap((series) =>
      starts(schedule, series, state.now, until, calendarStartsLimit).map(
        (at) => ({ series, at }),
      ),
    );
    const mine = departures
      .filter((item) => following.includes(item.series.id))
      .sort((a, b) => a.at - b.at);
    const together = mine.filter((item) => item.at === mine[0]?.at);
    const title = !following.length
      ? hubText.head.noFavorites
      : !mine.length
        ? hubText.head.none
        : together.length > 1
          ? hubText.head.together(together.length, clock(mine[0].at, utc))
          : hubText.head.one(mine[0].series.name, clock(mine[0].at, utc));
    const city = cityName();
    const zone = utc
      ? hubText.head.utc
      : city
        ? hubText.head.of(city)
        : hubText.head.local;
    const saved = view?.updated ? clock(view.updated * 1000, utc) : "—";
    return {
      title,
      detail: [
        hubText.head.count(departures.length),
        health === "offline" ? hubText.head.offline(saved) : "",
        health === "fallback" ? hubText.head.backup : "",
        hubText.head.zone(zone),
      ]
        .filter(Boolean)
        .join(" "),
    };
  };
  const content = () => {
    if (!state.allowed) return <Empty icon="lock" title={text.noAccess} />;
    if (!state.loaded && !view)
      return <Loading label={text.loading} rows={8} />;
    if (selectedSerie && schedule && view) return seriesPage();
    if (activeTab === "calendar" && view)
      return (
        <Agenda
          view={{ ...view, official: schedule ?? view.official }}
          alerts={alerts}
          now={state.now}
          limit={calendarStartsLimit}
          runs={runs}
          expired={health === "expired"}
          state={agenda}
          onState={setAgenda}
          only={filters.only}
          onOnly={(only) => setFilters({ ...filters, only })}
          canFollow={preferences.canFollow}
          onFollow={follow}
          onSeries={openSerie}
          onOpen={openSheet}
          notice={notice}
        />
      );
    if (!schedule || !view)
      return (
        <Expired
          previous={previous}
          utc={utc}
          now={state.now}
          following={following}
          limit={calendarStartsLimit}
          notifyWeek={alerts.notifyWeek}
          alertsState={alertsState}
          notifyDisabledReason={windowsDisabledReason}
          notifyDisabled={
            !windowsEnabled ||
            alertsState !== "ready" ||
            preferences.config?.alertsRevision == null
          }
          notifyBusy={preferences.busy}
          onNotifyWeek={(value) => {
            if (windowsEnabled) void preferences.notifyWeek(value);
          }}
          onRefresh={() => void state.refresh()}
          busy={state.busy}
          actions={actions}
          notice={notice}
        />
      );
    if (activeTab === "mine") {
      const count = alerts.bands.length + alerts.slots.length;
      const ran = runs.filter(
        (run) => run.at >= Date.parse(schedule.validFrom),
      );
      return (
        <>
          <PageHead
            title={
              ran.length
                ? hubText.mine.titleRuns(
                    ran.length,
                    Math.min(...ran.map((run) => run.position)),
                  )
                : hubText.mine.titleAlerts(count)
            }
            actions={
              <Button onClick={openIcs}>
                <Glyph name="calendar" size={15} />
                {hubText.actions.export}
              </Button>
            }
          />
          {notice}
          <Mine
            schedule={schedule}
            alerts={alerts}
            following={following}
            now={state.now}
            utc={utc}
            limit={calendarStartsLimit}
            runs={runs}
            canEdit={preferences.canAlerts && !preferences.busy}
            onSheet={openSheet}
            onSettings={openAlerts}
            onChange={(change) => void changeAlert(change)}
          />
        </>
      );
    }
    if (activeTab === "events")
      return (
        <Events
          schedule={schedule}
          alerts={alerts}
          following={following}
          now={state.now}
          utc={utc}
          limit={calendarStartsLimit}
          busy={preferences.busy}
          canFollow={preferences.canFollow}
          onFollow={follow}
          onToggle={toggleSlot}
          onSeries={openSerie}
          onSheet={openSheet}
          onStrategy={() => navigate("strategy")}
          actions={actions}
          notice={notice}
        />
      );
    const head = headline();
    return (
      <>
        <PageHead title={head.title} detail={head.detail} actions={actions} />
        {notice}
        <Split>
          <Upcoming
            schedule={schedule}
            alerts={alerts}
            following={following}
            now={state.now}
            utc={utc}
            limit={calendarStartsLimit}
            filters={filters}
            onFilters={setFilters}
            selected={shown?.id}
            canFollow={preferences.canFollow}
            onFollow={follow}
            onSelect={(id, at) => setSelection({ id, at })}
          />
          {shown && (
            <SeriesPanel
              key={shown.id}
              schedule={schedule}
              series={shown}
              at={selection?.id === shown.id ? selection.at : undefined}
              onPick={(at) => setSelection({ id: shown.id, at })}
              now={state.now}
              utc={utc}
              limit={calendarStartsLimit}
              alerts={alerts}
              alertsState={alertsState}
              alertsValid={alertsValid}
              busy={preferences.busy}
              runs={runs}
              onBand={
                preferences.canAlerts
                  ? (value) => void preferences.band(shown.id, value)
                  : undefined
              }
              onSlot={
                preferences.canAlerts
                  ? (at, enabled) =>
                      void preferences.alert({
                        kind: "slot",
                        id: shown.id,
                        at: Math.trunc(at / 1000),
                        enabled,
                      })
                  : undefined
              }
              onLead={
                preferences.canAlerts
                  ? (value) => void preferences.alert({ kind: "lead", value })
                  : undefined
              }
              onSeriesPage={() => openSerie(shown.id)}
            />
          )}
        </Split>
      </>
    );
  };
  const seriesPage = () =>
    selectedSerie &&
    schedule &&
    view && (
      <CalendarSeriesView
        alertsBusy={preferences.busy}
        alertsState={alertsState}
        alertsValid={alertsValid}
        onDetail={openSheet}
        schedule={schedule}
        seriesId={selectedSerie}
        alerts={alerts}
        utc={view.utc}
        now={state.now}
        limit={calendarStartsLimit}
        favorite={view.following.includes(selectedSerie)}
        profile={launcher.profile?.name}
        updated={Math.max(view.updated, view.checked)}
        runs={runs}
        rotation={(history.view?.weeks ?? []).flatMap((week) =>
          week.tracks
            .filter((track) => track.seriesId === selectedSerie)
            .map((track) => ({
              from: week.from * 1000,
              track: track.track,
            })),
        )}
        backLabel={hubText.tabs[activeTab as keyof typeof hubText.tabs]}
        onBack={() => setSelectedSerie(undefined)}
        onMissing={() => {
          setActiveTab("upcoming");
          setSelectedSerie(undefined);
        }}
        onSeries={openSerie}
        onSlot={toggleSlot}
        canFollow={preferences.canFollow}
        canLaunch={launcher.canLaunch}
        onFollow={(followed) =>
          void preferences.follow(selectedSerie, followed)
        }
        onLaunch={() => void launcher.launch()}
        notice={
          <>
            {(history.failure || history.view?.invalidCache) && (
              <div role="alert">
                <p>{history.failure ? text.failed : text.corrupted}</p>
                <Button onClick={history.reload}>{text.retry}</Button>
              </div>
            )}
            {notice}
          </>
        }
        alertControls={
          <CalendarBandControls
            seriesId={selectedSerie}
            band={alerts.bands.find((band) => band.seriesId === selectedSerie)}
            defaultBand={{
              seriesId: selectedSerie,
              from: 1200,
              to: 1380,
              days: "all",
              mode: "each",
            }}
            every={
              schedule.series.find((series) => series.id === selectedSerie)
                ?.recurrence.intervalMinutes ?? 15
            }
            lead={alerts.leadMin}
            leads={calendarAlertLeads.slice(0, 3)}
            days={calendarDays}
            modes={calendarBandModes}
            stepMinutes={30}
            dayMinutes={calendarDayMinutes}
            onBand={
              preferences.canAlerts
                ? (value) => void preferences.band(selectedSerie, value)
                : undefined
            }
            onLead={
              preferences.canAlerts
                ? (value) => void preferences.alert({ kind: "lead", value })
                : undefined
            }
            busy={preferences.busy}
            valid={alertsValid}
          />
        }
      />
    );
  return (
    <>
      <SectionChrome
        title={text.section}
        tabs={(["upcoming", "calendar", "mine", "events"] as const).map(
          (id) => ({
            id,
            etiqueta: hubText.tabs[id],
            visible: state.allowed,
          }),
        )}
        activeTab={activeTab}
        onTabChange={(tab) => {
          setSelectedSerie(undefined);
          setActiveTab(tab);
        }}
        rail={false}
      />
      <SectionPanel activeTab={activeTab}>
        <Page scroll={!!selectedSerie}>{content()}</Page>
      </SectionPanel>
      {alertsOpen && state.allowed && (
        <CalendarAlertsDialog
          launchControl={{
            armed: !!launchState.view?.automatic,
            decisionRequired: launchState.view?.automatic?.decisionRequired,
            busy: launchState.busy || preferences.busy,
            reason: launcher.disabledReason,
            onChange: (enabled) => {
              if (enabled) {
                const expectedRevision = preferences.config?.alertsRevision;
                if (expectedRevision)
                  void launchState.arm({ kind: "alerts", expectedRevision });
                else launchState.alertsUnavailable();
              } else {
                void (async () => {
                  const id = launchState.view?.automatic?.armId;
                  if (id) await launchState.cancel(id);
                  const fresh = await preferences.reload();
                  if (!fresh?.alertsRevision) {
                    launchState.alertsUnavailable();
                    return;
                  }
                  await preferences.alert({ kind: "autoLaunchOff" });
                })();
              }
            },
          }}
          schedule={schedule}
          alerts={alerts}
          alertsState={alertsState}
          returnFocus={returnAlertsFocus}
          following={view?.following ?? []}
          now={state.now}
          utc={view?.utc ?? false}
          limit={calendarStartsLimit}
          profile={
            launchState.view?.automatic?.profileName ?? launcher.profile?.name
          }
          canEdit={preferences.canAlerts}
          busy={preferences.busy}
          onChange={(change) => void changeAlert(change)}
          onClose={() => setAlertsOpen(false)}
          onTest={
            alertsState === "ready" ? () => void noticeTest.test() : undefined
          }
          windowsDisabledReason={windowsDisabledReason}
          testBusy={noticeTest.busy}
          testCooling={noticeTest.cooldown}
          testFeedback={
            noticeTest.busy ? (
              <p role="status">{calendarAlertsText.testSending}</p>
            ) : noticeTest.failure ? (
              <p role="alert">{calendarAlertsText.testFailure}</p>
            ) : noticeTest.status ? (
              <p role="status">
                {noticeTest.status === "accepted"
                  ? calendarAlertsText.testAccepted
                  : calendarAlertsText.testUnavailable}
              </p>
            ) : noticeTest.cooldown ? (
              <p role="status">{calendarAlertsText.testBusy}</p>
            ) : undefined
          }
          failure={
            launchState.failure ? (
              <p role="alert">
                {launchState.failure === "protected"
                  ? calendarLaunchText.alertsUnavailable
                  : calendarLaunchText.rejected}
              </p>
            ) : preferences.failureIntent === "alerts" ? (
              preferencesFailure
            ) : undefined
          }
        />
      )}
      {icsOpen && state.allowed && (
        <CalendarIcsDialog
          returnFocus={returnIcsFocus}
          scope={ics.scope}
          alarm={ics.alarm}
          lead={alerts.leadMin}
          utc={view?.utc ?? false}
          view={ics.view}
          busy={ics.busy}
          exporting={ics.exporting}
          failure={ics.failure}
          confirmationFailed={ics.confirmationFailed}
          status={ics.status}
          confirmationId={ics.confirmationId}
          onReplace={(replace) => {
            void ics.replace(replace).then((saved) => {
              if (saved) {
                setIcsOpen(false);
                toast.add({ title: calendarIcsText.saved, type: "ok" });
              }
            });
          }}
          onScope={ics.setScope}
          onAlarm={ics.setAlarm}
          onRetry={ics.retry}
          onClose={() => {
            if (ics.canClose()) setIcsOpen(false);
          }}
          onDownload={() => {
            void ics.download().then((saved) => {
              if (saved) {
                setIcsOpen(false);
                toast.add({ title: calendarIcsText.saved, type: "ok" });
              }
            });
          }}
        />
      )}
    </>
  );
}
