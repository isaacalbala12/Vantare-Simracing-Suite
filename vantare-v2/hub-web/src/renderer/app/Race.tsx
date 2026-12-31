import { skipToken, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  createContext,
  type ReactNode,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import {
  calendarDefaultAlerts,
  calendarLaunchLeadMs,
  calendarSeriesLimit,
  calendarStartsLimit,
} from "../../contract/generated/calendar";
import type {
  LauncherProfile,
  ResidentAction,
} from "../../contract/generated/contract";
import { commandsText } from "../i18n/commands.es";
import { useCalendarLaunch } from "../screens/calendar/CalendarLaunch";
import {
  defaultCalendarProfile,
  useCalendarLauncher,
} from "../screens/calendar/CalendarLauncher";
import { useCalendarPreferences } from "../screens/calendar/CalendarPreferences";
import { useCalendar } from "../screens/calendar/CalendarState";
import { publication } from "../screens/calendar/schedule";
import { useResident } from "../screens/launcher/resident";
import { useResidentAnswer } from "../screens/launcher/resident-answer";
import { answerScope } from "../screens/launcher/resident-answer-model";
import { useResidentControl } from "../screens/launcher/resident-control";
import {
  launcherKey,
  launcherSelectionKey,
  useLauncherSnapshot,
} from "../screens/launcher/state";
import { civilDay } from "../ui/calendarDate";
import { useVisibleNow } from "../ui/useVisibleNow";
import { coreKey, offline } from "./Host";
import { useMemory } from "./kept";
import { launcherAccess, useLauncherLaunch } from "./LauncherLaunch";
import { useLauncherRequest } from "./LauncherRequest";
import {
  comingStarts,
  findNext,
  minute,
  readLaunch,
  upcomingStarts,
} from "./race-model";
import { useUi } from "./UiState";

export type * from "./race-model";
/** Por qué no se puede lanzar ahora y dónde se arregla. */
export interface LaunchBlock {
  reason: string;
  fix?: "launcher" | "account" | "new";
}
function useRaceState() {
  const cache = useQueryClient();
  const memory = useMemory();
  const { data: core = offline } = useQuery({
    queryKey: coreKey,
    queryFn: async () => offline,
    enabled: false,
  });
  const section = useUi((state) => state.section);
  const navigate = useUi((state) => state.navigate);
  // Al minuto: los segundos los cuenta cada reloj, sin repintar lo demás.
  const calendar = useCalendar(minute);
  const preferences = useCalendarPreferences(calendar.allowed);
  const { reload } = preferences;
  // El Calendario guarda con su propia copia: al salir de él se vuelve a leer.
  // biome-ignore lint/correctness/useExhaustiveDependencies: solo al cambiar de sección.
  useEffect(() => {
    void reload();
  }, [section]);
  const { view: launcher } = useLauncherSnapshot();
  const { isError: unread } = useQuery({
    queryKey: launcherKey,
    queryFn: skipToken,
  });
  const resident = useResident();
  const control = useResidentControl(resident);
  const answers = useResidentAnswer(resident);
  const request = useLauncherRequest();
  const launching = useLauncherLaunch(core, launcher);

  const [picked, setPicked] = useState<string>();
  const profiles = launcher?.profiles ?? [];
  const profile: LauncherProfile | undefined =
    profiles.find((item) => item.id === picked) ??
    defaultCalendarProfile(profiles);
  const scheduler = useCalendarLauncher(calendar.allowed);
  const programmed = useCalendarLaunch(
    calendar.allowed,
    () => {
      const scope = scheduler.capture();
      return scope && profile ? { ...scope, profile: profile.id } : undefined;
    },
    reload,
  );

  const [chosen, choose] = useState<{ id: string; at: number }>();
  const { view } = calendar;
  // Sin Calendario nadie mueve el reloj: basta con el minuto.
  const slow = useVisibleNow(minute, !calendar.allowed);
  const now = calendar.allowed ? calendar.now : slow;
  // Las salidas caen en minuto justo: basta con recalcular una vez por minuto.
  const tick = Math.floor(now / minute);
  const following = preferences.config?.following ?? view?.following;
  const utc = preferences.config?.utc ?? view?.utc ?? false;
  const held = useRef<{ id: string; at: number }>(undefined);
  const alerts = preferences.config?.alerts;
  const board = useMemo(() => {
    if (!view) return undefined;
    const at = tick * minute;
    const { schedule } = publication(view, at, calendarSeriesLimit);
    if (!schedule)
      return {
        following: following ?? [],
        coming: [],
        list: [],
        missing: true,
      };
    const mine = following ?? [];
    const notices = alerts ?? {
      ...calendarDefaultAlerts,
      bands: [],
      slots: [],
      channels: { ...calendarDefaultAlerts.channels },
    };
    const next = findNext(
      schedule,
      at,
      mine,
      notices,
      calendarStartsLimit,
      chosen,
      held.current,
    );
    held.current = next && { id: next.series.id, at: next.at };
    const other = (item: { at: number; series: { id: string } }) =>
      !next || item.at !== next.at || item.series.id !== next.series.id;
    return {
      following: mine,
      next,
      upcoming: upcomingStarts(
        schedule,
        at,
        civilDay(at, 2, utc),
        calendarStartsLimit,
      ).filter(other),
      coming: comingStarts(
        schedule,
        next ? Math.max(at, next.at - minute) : at,
        mine,
        calendarStartsLimit,
        6,
      )
        .filter(other)
        .slice(0, 5),
    };
  }, [view, tick, following, alerts, chosen, utc]);

  const [dismissed, dismiss] = useState<string>();
  const launch = readLaunch(resident, launcher, request.pending, dismissed);
  const missing = launcher?.apps.find(
    (app) => !app.available && profile?.apps.includes(app.id),
  );
  const access = launcherAccess(core);
  const block: LaunchBlock | undefined = access
    ? { reason: access, fix: "account" }
    : core.live
      ? { reason: commandsText.live }
      : launcher?.protected
        ? { reason: commandsText.protected, fix: "launcher" }
        : !launcher
          ? unread
            ? { reason: commandsText.unread, fix: "launcher" }
            : { reason: commandsText.loading }
          : !profile
            ? { reason: commandsText.noProfile, fix: "new" }
            : launcher.scanning
              ? { reason: commandsText.scanning }
              : !launcher.resident
                ? { reason: commandsText.noResident, fix: "launcher" }
                : !profile.apps.length
                  ? { reason: commandsText.noSteps, fix: "launcher" }
                  : !profile.launchable && launch.kind === "idle"
                    ? {
                        reason: missing
                          ? commandsText.missingApp(missing.name)
                          : commandsText.unavailable,
                        fix: "launcher",
                      }
                    : undefined;
  const next = board?.next;
  const armed =
    next &&
    programmed.view?.armed?.mode.kind === "once" &&
    programmed.view.armed.mode.seriesId === next.series.id &&
    programmed.view.armed.mode.startAt === next.at
      ? programmed.view.armed
      : undefined;
  const results = resident?.execution?.results;
  const question = answerScope(resident);
  return {
    now,
    core,
    offline: core.services === "unavailable",
    utc,
    calendar: {
      allowed: calendar.allowed,
      loading: calendar.allowed && !calendar.loaded && !calendar.failure,
      failed: calendar.allowed && !calendar.loaded && !!calendar.failure,
      /** Leído, pero sin horario vigente. */
      missing: !!board && "missing" in board,
      reload: () => void calendar.reload(),
    },
    next,
    /** Lo que sale después; sin serie elegida, lo que sale de todas. */
    coming: board?.coming ?? [],
    /** Cada salida que queda; Inicio las junta en filas. */
    upcoming: board?.upcoming ?? [],
    following: board?.following ?? [],
    channels: alerts?.channels,
    /** Con cuánto avisa el Hub antes de una salida. */
    leadMinutes: alerts?.leadMin ?? calendarDefaultAlerts.leadMin,
    choose: (id: string, at: number) => choose({ id, at }),

    launcher,
    /** Se están leyendo los perfiles; si falla la lectura ya no es «cargando». */
    reading: !launcher && !unread && !access,
    profile,
    pickProfile: setPicked,
    openProfile: (id: string) => {
      cache.setQueryData(launcherSelectionKey, id);
      memory.delete("launcher.tab");
      memory.delete("scroll:launcher");
      navigate("launcher");
    },
    launch,
    block,
    start: () => {
      if (profile && launcher)
        void launching.launchProfile(profile.id, launcher.revision);
    },
    cancel: control.cancelTarget
      ? {
          run: () => {
            if (control.cancelTarget) void control.cancel(control.cancelTarget);
          },
          disabled: !!control.reason({
            kind: "cancel",
            target: control.cancelTarget,
          }),
        }
      : undefined,
    retry: () => {
      if (results?.kind !== "known" || !control.scope) return;
      const { run, profile, revision } = results.value;
      void control.retry({
        ...control.scope,
        run,
        profile,
        revision,
        scope: results.value.retryFailed ? "failed" : "all",
      });
    },
    dismiss: () => {
      if (launch.kind === "failed") dismiss(launch.run);
    },
    canAnswer: (action: ResidentAction) => answers.available(action),
    answer: (action: ResidentAction) => {
      if (question) void answers.answer(action, question);
    },
    program:
      next && next.at - now > calendarLaunchLeadMs + minute / 2
        ? {
            at: next.at - calendarLaunchLeadMs,
            on: !!armed,
            busy: programmed.busy,
            disabled:
              !armed &&
              (!scheduler.canLaunch || !profile?.launchable || !!block),
            toggle: () => {
              if (armed) void programmed.cancel(armed.armId);
              else
                void programmed.arm({
                  kind: "once",
                  seriesId: next.series.id,
                  startAt: next.at,
                });
            },
          }
        : undefined,
    programFailed: !!programmed.failure,
  };
}
export type RaceState = ReturnType<typeof useRaceState>;
const Context = createContext<RaceState | undefined>(undefined);
/** Próxima carrera y lanzamiento: un solo dueño para Inicio, el menú y lo demás. */
export function RaceProvider({ children }: { children: ReactNode }) {
  return <Context.Provider value={useRaceState()}>{children}</Context.Provider>;
}
/** Para pantallas que también se montan sueltas, fuera del armazón. */
export const useShownRace = () => useContext(Context)?.next;
export function useRace() {
  const value = useContext(Context);
  if (!value) throw new Error("Race provider missing");
  return value;
}
