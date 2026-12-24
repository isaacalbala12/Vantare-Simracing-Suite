import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
} from "react";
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
import { useHost } from "../../app/Host";
import { useShownRace } from "../../app/Race";
import { SectionChrome, SectionPanel } from "../../app/SectionChrome";
import { useSettings } from "../../app/SettingsState";
import { useUi } from "../../app/UiState";
import { calendarText as text } from "../../i18n/calendar";
import { calendarAlertsText } from "../../i18n/calendarAlerts";
import { calendarIcsText } from "../../i18n/calendarIcs";
import { calendarLaunchText } from "../../i18n/calendarLaunch";
import { useCalendarQARuns } from "../../qa/calendar-runs";
import { Button } from "../../ui/Button";
import { CalendarAlertsDialog } from "../../ui/CalendarAlertsDialog";
import { CalendarBandControls } from "../../ui/CalendarBandControls";
import { CalendarDayView } from "../../ui/CalendarDayView";
import { CalendarDetail } from "../../ui/CalendarDetail";
import { CalendarEventsView } from "../../ui/CalendarEventsView";
import { CalendarFrame } from "../../ui/CalendarFrame";
import { CalendarIcsDialog } from "../../ui/CalendarIcsDialog";
import { CalendarLaunchStatus } from "../../ui/CalendarLaunchStatus";
import {
  type CalendarLiveFilters,
  CalendarLiveView,
} from "../../ui/CalendarLiveView";
import { CalendarMineView } from "../../ui/CalendarMineView";
import { CalendarMonthView } from "../../ui/CalendarMonthView";
import { CalendarPreferencesFailure } from "../../ui/CalendarPreferencesFailure";
import { type CalendarHealth, CalendarRail } from "../../ui/CalendarRail";
import { CalendarSeriesView } from "../../ui/CalendarSeriesView";
import { CalendarUpcomingView } from "../../ui/CalendarUpcomingView";
import {
  type CalendarWeekState,
  CalendarWeekView,
} from "../../ui/CalendarWeekView";
import { weekLongTitle, weekTitle } from "../../ui/calendarDate";
import { useToastManager } from "../../ui/Layers";
import { useCalendarHistory } from "./CalendarHistory";
import { useCalendarIcs } from "./CalendarIcsState";
import { useCalendarLaunch } from "./CalendarLaunch";
import { useCalendarLauncher } from "./CalendarLauncher";
import { useCalendarNoticeTest } from "./CalendarNoticeTest";
import { useCalendarPreferences } from "./CalendarPreferences";
import { useCalendar } from "./CalendarState";
import { publication } from "./schedule";

function nextPublication(now: number) {
  const date = new Date(now);
  date.setUTCHours(8, 0, 0, 0);
  date.setUTCDate(date.getUTCDate() + ((8 - date.getUTCDay()) % 7));
  if (date.getTime() <= now) date.setUTCDate(date.getUTCDate() + 7);
  return date.getTime();
}

export default function CalendarEntry() {
  const toast = useToastManager();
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
  const [activeTab, setActiveTab] = useState("upcoming");
  const launchOrigin = useRef<HTMLButtonElement | null>(null);
  const [launchFocusRequest, requestLaunchFocus] = useState(0);
  const [calendarSpan, setCalendarSpan] = useState("week");
  const liveFilters = useRef<CalendarLiveFilters>({
    searchOpen: false,
    query: "",
    tier: "all",
    only: "all",
    vehicle: "all",
  });
  const weekState = useRef<CalendarWeekState>({ offset: 0, filter: "all" });
  const rememberLive = useCallback((filters: CalendarLiveFilters) => {
    liveFilters.current = filters;
  }, []);
  const rememberWeek = useCallback((value: CalendarWeekState) => {
    weekState.current = value;
  }, []);
  const [selectedSerie, setSelectedSerie] = useState<string>();
  const [detail, setDetail] = useState<{ id: string; at?: number }>();
  const detailOrigin = useRef<HTMLElement | null>(null);
  const openDetail = (id: string, at?: number) => {
    detailOrigin.current =
      document.activeElement instanceof HTMLElement
        ? document.activeElement
        : null;
    setDetail({ id, at });
  };
  const returnDetailFocus = () =>
    detailOrigin.current?.isConnected ? detailOrigin.current : false;
  const closeDetail = useCallback(() => {
    setDetail(undefined);
    const target = detailOrigin.current?.isConnected
      ? detailOrigin.current
      : document.querySelector<HTMLElement>(
          '[role="tab"][aria-selected="true"]',
        );
    target?.focus({ preventScroll: true });
  }, []);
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
  useLayoutEffect(() => {
    if (!launchFocusRequest) return;
    const target = launchOrigin.current?.isConnected
      ? launchOrigin.current
      : document.querySelector<HTMLElement>(
          '[role="tab"][aria-selected="true"]',
        );
    target?.focus({ preventScroll: true });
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
      setDetail(undefined);
      liveFilters.current = {
        searchOpen: false,
        query: "",
        tier: "all",
        only: "all",
        vehicle: "all",
      };
      weekState.current = { offset: 0, filter: "all" };
    }
  }, [state.allowed]);
  const { hello } = useHost();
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
  useEffect(() => {
    if (!schedule && detail) closeDetail();
  }, [schedule, detail, closeDetail]);
  const shown = useShownRace();
  // Inicio pide abrir la ficha de una salida concreta.
  const requested = useUi((ui) => ui.raceRequested);
  const consumeRequest = useUi((ui) => ui.consumeRace);
  useEffect(() => {
    if (!requested || !state.loaded) return;
    consumeRequest();
    if (schedule?.series.some((series) => series.id === requested.id))
      setDetail(requested);
  }, [requested, state.loaded, schedule, consumeRequest]);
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
  const subtitle = schedule
    ? text.scheduleSubtitle(
        weekLongTitle(Date.parse(schedule.validFrom)),
        schedule.series.length,
        Math.round(
          schedule.series.reduce(
            (sum, series) =>
              sum +
              (series.recurrence.kind === "interval"
                ? 60 / series.recurrence.intervalMinutes
                : 0),
            0,
          ),
        ),
      )
    : previous
      ? text.expiredSubtitle(weekTitle(Date.parse(previous.validFrom), true))
      : state.loaded
        ? text.defaultSubtitle
        : text.loadingHelp;
  return (
    <>
      <SectionChrome
        title={text.section}
        tabs={[
          { id: "upcoming", etiqueta: text.upcoming, visible: state.allowed },
          { id: "mine", etiqueta: text.mine, visible: state.allowed },
          { id: "calendar", etiqueta: text.calendar, visible: state.allowed },
          {
            id: "events",
            etiqueta: text.eventsTab(
              schedule?.series.filter((s) => s.recurrence.kind !== "interval")
                .length ?? 0,
            ),
            visible: state.allowed,
          },
        ]}
        activeTab={activeTab}
        onTabChange={(tab) => {
          setSelectedSerie(undefined);
          setActiveTab(tab);
        }}
        rail={
          selectedSerie && state.allowed && schedule && view ? (
            false
          ) : state.allowed && view ? (
            <CalendarRail
              view={view}
              schedule={schedule ?? previous}
              health={health}
              now={state.now}
              alerts={alerts}
              alertsState={alertsState}
              limit={calendarStartsLimit}
              nextPublication={nextPublication(state.now)}
              onAlerts={openAlerts}
              onUtc={(utc) => void preferences.utc(utc)}
              utcDisabled={!preferences.canUtc}
              onExport={openIcs}
            />
          ) : undefined
        }
      />
      <SectionPanel activeTab={activeTab}>
        {state.allowed && (
          <CalendarLaunchStatus
            value={launchState.view}
            busy={launchState.busy}
            utc={view?.utc ?? false}
            onCancel={(id) => void cancelLaunch(id)}
          />
        )}
        {launchState.failure && (
          <p role="alert">
            {launchState.failure === "launcherConflict" ||
            launchState.failure === "calendarConflict"
              ? calendarLaunchText.changed
              : calendarLaunchText.rejected}
          </p>
        )}
        {!state.allowed ? (
          <p role="status">{text.noAccess}</p>
        ) : selectedSerie && schedule && view ? (
          <CalendarSeriesView
            alertsBusy={preferences.busy}
            alertsState={alertsState}
            alertsValid={alertsValid}
            onDetail={openDetail}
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
            backLabel={
              activeTab === "events"
                ? text.eventsTab(0)
                : activeTab === "calendar"
                  ? text.calendar
                  : text.upcoming
            }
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
                {preferencesFailure}
                {launcher.failure && <p role="alert">{text.launchFailed}</p>}
              </>
            }
            alertControls={
              <CalendarBandControls
                seriesId={selectedSerie}
                band={alerts.bands.find(
                  (band) => band.seriesId === selectedSerie,
                )}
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
        ) : (
          <CalendarFrame
            onAlerts={openAlerts}
            subtitle={subtitle}
            count={alerts.bands.length + alerts.slots.length}
            busy={state.busy}
            onExport={openIcs}
            onRefresh={() => void state.refresh()}
          >
            {state.failure && (
              <div role="alert">
                <p>{text.failed}</p>
                <Button onClick={() => void state.refresh()}>
                  {text.retry}
                </Button>
              </div>
            )}
            {(view?.invalidCache ||
              (preferences.config &&
                Object.values(preferences.config.documents).some(
                  (status) => status !== "ready",
                ))) && (
              <div role="status">
                <p>{text.corrupted}</p>
                <Button
                  onClick={() => void preferences.reload()}
                  disabled={preferences.busy}
                >
                  {text.retry}
                </Button>
              </div>
            )}
            {preferencesFailure}
            {launcher.failure && <p role="alert">{text.launchFailed}</p>}
            {!state.loaded && !view ? (
              <p role="status">{text.loading}</p>
            ) : activeTab === "mine" && schedule && view ? (
              <CalendarMineView
                shown={shown}
                onDetail={openDetail}
                onExport={openIcs}
                schedule={schedule}
                alerts={alerts}
                following={view.following}
                utc={view.utc}
                now={state.now}
                limit={calendarStartsLimit}
                runs={runs}
                canLaunch={launcher.canLaunch}
                onUpcoming={() => setActiveTab("upcoming")}
                onSeries={() => setActiveTab("calendar")}
                onLaunch={() => void launcher.launch()}
              />
            ) : activeTab === "events" && schedule && view ? (
              <CalendarEventsView
                alertsBusy={preferences.busy}
                onExport={openIcs}
                onSerie={openSerie}
                onToggleSlot={toggleSlot}
                onDetail={openDetail}
                schedule={schedule}
                alerts={alerts}
                following={view.following}
                now={state.now}
                utc={view.utc}
                limit={calendarStartsLimit}
                profile={launcher.profile?.name}
                canLaunch={launcher.canLaunch}
                canFollow={preferences.canFollow}
                onFollow={(id, followed) =>
                  void preferences.follow(id, followed)
                }
                onLaunch={() => void launcher.launch()}
              />
            ) : activeTab === "calendar" &&
              schedule &&
              view &&
              calendarSpan === "day" ? (
              <CalendarDayView
                onDetail={openDetail}
                spans={["day", "week", "month"]}
                schedule={schedule}
                alerts={alerts}
                following={view.following}
                now={state.now}
                utc={view.utc}
                limit={calendarStartsLimit}
                onSpan={setCalendarSpan}
              />
            ) : activeTab === "calendar" && view && calendarSpan === "month" ? (
              <CalendarMonthView
                onDetail={openDetail}
                spans={["day", "week", "month"]}
                expired={health === "expired"}
                view={{ ...view, official: schedule ?? view.official }}
                alerts={alerts}
                now={state.now}
                limit={calendarStartsLimit}
                runs={runs}
                onSpan={setCalendarSpan}
              />
            ) : activeTab === "calendar" && view ? (
              <CalendarWeekView
                onDetail={openDetail}
                initialState={weekState.current}
                onViewStateChange={rememberWeek}
                onSpan={setCalendarSpan}
                spans={["day", "week", "month"]}
                onSerie={openSerie}
                view={{ ...view, official: schedule ?? view.official }}
                alerts={alerts}
                now={state.now}
                limit={calendarStartsLimit}
                canFollow={preferences.canFollow}
                onFollow={(id, followed) =>
                  void preferences.follow(id, followed)
                }
              />
            ) : schedule && view ? (
              <CalendarLiveView
                shown={shown}
                launchButtonRef={launchOrigin}
                onArm={(seriesId, startAt) =>
                  void launchState.arm({ kind: "once", seriesId, startAt })
                }
                armBusy={launchState.busy}
                armDisabledReason={launcher.disabledReason}
                onDetail={openDetail}
                initialFilters={liveFilters.current}
                onFiltersChange={rememberLive}
                onSerie={openSerie}
                schedule={schedule}
                alerts={alerts}
                following={view.following}
                utc={view.utc}
                now={state.now}
                limit={calendarStartsLimit}
                profile={launcher.profile?.name}
                canLaunch={launcher.canLaunch}
                canFollow={preferences.canFollow}
                onFollow={(id, followed) =>
                  void preferences.follow(id, followed)
                }
                onLaunch={() => void launcher.launch()}
              />
            ) : (
              <CalendarUpcomingView
                previous={previous}
                utc={view?.utc ?? false}
                following={view?.following.length ?? 0}
                limit={calendarStartsLimit}
                notifyWeek={alerts.notifyWeek}
                alertsState={alertsState}
                notifyDisabledReason={windowsDisabledReason}
                notifyDisabled={
                  !windowsEnabled ||
                  !state.allowed ||
                  alertsState !== "ready" ||
                  preferences.config?.alertsRevision == null
                }
                notifyBusy={preferences.busy}
                onNotifyWeek={(value) => {
                  if (windowsEnabled) void preferences.notifyWeek(value);
                }}
                onRefresh={() => void state.refresh()}
                busy={state.busy}
              />
            )}
          </CalendarFrame>
        )}
      </SectionPanel>
      {detail && state.allowed && schedule && view && (
        <CalendarDetail
          onExport={openIcs}
          schedule={schedule}
          seriesId={detail.id}
          initialAt={detail.at}
          now={state.now}
          utc={view.utc}
          limit={calendarStartsLimit}
          alerts={alerts}
          alertsState={alertsState}
          alertsValid={alertsValid}
          following={view.following}
          runs={runs}
          profile={launcher.profile?.name}
          canLaunch={launcher.canLaunch}
          canFollow={preferences.canFollow}
          busy={preferences.busy}
          onClose={() => {
            // The modal temporarily owns focus; keep its source drawer mounted.
            if (!icsOpen && !alertsOpen) closeDetail();
          }}
          returnFocus={returnDetailFocus}
          onSerie={(id) => {
            detailOrigin.current = null;
            setDetail(undefined);
            openSerie(id);
          }}
          onBand={
            preferences.canAlerts
              ? (id, value) => void preferences.band(id, value)
              : undefined
          }
          onLead={
            preferences.canAlerts
              ? (value) => void preferences.alert({ kind: "lead", value })
              : undefined
          }
          onSlot={
            preferences.canAlerts
              ? (id, at, enabled) =>
                  void preferences.alert({
                    kind: "slot",
                    id,
                    at: Math.trunc(at / 1000),
                    enabled,
                  })
              : undefined
          }
          onFollow={(id, enabled) => void preferences.follow(id, enabled)}
          onLaunch={() => void launcher.launch()}
          failure={
            launcher.failure ? (
              <p role="alert">{text.launchFailed}</p>
            ) : (
              preferencesFailure
            )
          }
        />
      )}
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
          onChange={(change) => void preferences.alert(change)}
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
