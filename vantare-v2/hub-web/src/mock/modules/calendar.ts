import alertsReference from "../../../fixtures/calendar-alerts-reference.json";
import fixture from "../../../fixtures/calendar-demo.json";
import { isCalendarAlerts } from "../../contract/calendar-config-validation";
import {
  type CalendarAlerts,
  type CalendarBand,
  type CalendarConfigView,
  type CalendarHistoryView,
  type CalendarSchedule,
  type CalendarView,
  calendarDefaultAlerts,
  calendarEmptyRevision,
  calendarIcsConfirmationMaxAgeMs,
  calendarNoticeTestIntervalMs,
  calendarNoticeTtlMs,
  calendarRevisionLength,
  calendarSeriesLimit,
  calendarStartsLimit,
} from "../../contract/generated/calendar";
import type { HostToUi, UiToHost } from "../../contract/generated/contract";
import corpus from "../../contract/generated/corpus/calendar.json";
import { starts } from "../../renderer/screens/calendar/schedule";
import { mockCalendarIcs } from "../calendar-ics";
import { calendarLaunchMock } from "../calendar-launch";
import {
  calendarHistoryReference,
  calendarReference,
  calendarReferenceNow,
} from "../calendar-reference";
import type { MockContext, MockHandler } from "../context";
import { homeWithCalendar } from "../home-scenes";

// Band identity survives edits to its range, days and mode, matching the host.
export function bandRequiresSchedule(
  previous: CalendarBand[],
  next: CalendarBand,
): boolean {
  return !previous.some((band) => band.seriesId === next.seriesId);
}

function alertValue(alerts: CalendarAlerts) {
  return JSON.stringify([
    alerts.leadMin,
    alerts.autoLaunch,
    alerts.notifyWeek,
    alerts.channels.windows,
    alerts.channels.inTrack,
    alerts.channels.sound,
    alerts.bands.map((band) => [
      band.seriesId,
      band.from,
      band.to,
      band.days,
      band.mode,
    ]),
    alerts.slots.map((slot) => [slot.seriesId, slot.at]),
  ]);
}
export function create(context: MockContext): MockHandler {
  const liveReference =
    homeWithCalendar(context.sceneName) ||
    context.sceneName === "calendar-live-reference" ||
    context.sceneName === "calendar-launch-reference" ||
    context.sceneName === "calendar-ics-replace-reference";
  let replacementId: string | undefined;
  let replacementAt = 0;
  let replacementSequence = 0;
  const value: CalendarView = {
    official: null,
    fallback: null,
    previous: null,
    following: [],
    utc: false,
    checked: 0,
    updated: 0,
    invalidCache: false,
  };
  const history: CalendarHistoryView = { weeks: [], invalidCache: false };
  if (context.sceneName === "calendar-data") {
    const historySample = (corpus.host as unknown as HostToUi[]).find(
      (m) =>
        m.kind === "response" && m.result.method === "calendar.historyLoad",
    );
    if (
      historySample?.kind === "response" &&
      historySample.result.method === "calendar.historyLoad"
    )
      Object.assign(history, structuredClone(historySample.result.value));
    const sample = (corpus.host as unknown as HostToUi[]).find(
      (m) => m.kind === "response" && m.result.method === "calendar.refresh",
    );
    if (
      sample?.kind === "response" &&
      sample.result.method === "calendar.refresh"
    )
      Object.assign(value, structuredClone(sample.result.value));
    context.core.access.verified = true;
    context.core.access.calendar = true;
    context.core.access.blocked = false;
  }
  if (context.sceneName === "calendar-reference" || liveReference) {
    context.core.access.verified = true;
    context.core.access.blocked = false;
    context.core.access.calendar = true;
    if (liveReference) {
      context.core.rights = "connected";
      Object.assign(value, calendarReference());
      Object.assign(history, calendarHistoryReference());
      if (["inicio-sin-serie", "inicio-primera"].includes(context.sceneName))
        value.following = [];
    } else value.official = structuredClone(fixture);
  }
  if (context.sceneName === "calendar-notice-reference") {
    context.core.access.verified = true;
    context.core.access.blocked = false;
    context.core.access.calendar = true;
    context.core.rights = "connected";
    context.core.services = "connected";
    Object.assign(value, calendarReference());
    Object.assign(history, calendarHistoryReference());
  }
  const config: CalendarConfigView = {
    utc: false,
    prefsRevision: calendarEmptyRevision,
    following: [],
    followingRevision: calendarEmptyRevision,
    alerts: {
      ...calendarDefaultAlerts,
      bands: [...calendarDefaultAlerts.bands],
      slots: [...calendarDefaultAlerts.slots],
      channels: { ...calendarDefaultAlerts.channels },
    },
    alertsRevision: calendarEmptyRevision,
    documents: { prefs: "ready", following: "ready", alerts: "ready" },
  };
  if (liveReference || context.sceneName === "calendar-notice-reference")
    config.alerts = structuredClone(alertsReference) as CalendarAlerts;
  // Inicio: cada estado mueve lo justo de la publicación de muestra.
  if (homeWithCalendar(context.sceneName)) {
    // La franja de aviso empieza a las 18:00 UTC en cualquier zona horaria.
    const evening = new Date("2026-10-08T18:00:00Z");
    for (const band of config.alerts.bands) {
      band.from = evening.getHours() * 60 + evening.getMinutes();
      band.to = Math.min(band.from + 180, 1440);
    }
  }
  if (context.sceneName === "inicio-preparar") {
    value.following = ["weekly-wec-weekly"];
    config.alerts.bands = [];
    config.alerts.slots = [];
  }
  if (context.sceneName === "inicio-dias") {
    value.following = ["weekly-10-hours-of-road-atlanta"];
    for (const series of value.official?.series ?? [])
      if (series.id === value.following[0])
        series.recurrence = {
          kind: "weekly-slots",
          intervalMinutes: 0,
          days: ["Sat"],
          timesUTC: ["16:30"],
        };
  }
  if (context.sceneName === "inicio-sin-horario") {
    value.official = value.fallback = value.previous = null;
  }
  config.utc = value.utc;
  config.following = [...value.following];
  let counter = 1;
  const next = () =>
    String((counter++).toString(16)).padStart(calendarRevisionLength, "0");
  // Main and renderer have separate clocks. Only this fixed visual QA scene
  // uses the bank date; ordinary mocks and production keep the actual clock.
  const clock = () =>
    context.visual &&
    !homeWithCalendar(context.sceneName) &&
    (liveReference || context.sceneName === "calendar-notice-reference")
      ? calendarReferenceNow
      : Date.now();
  let lastNoticeTest = -Infinity;
  let icsHash: string | undefined;
  const launch = calendarLaunchMock(context, () => config, clock);
  return (message: UiToHost): HostToUi | undefined => {
    const launchReply = launch(message);
    if (launchReply !== undefined) return launchReply;
    if (
      message.kind !== "request" ||
      !message.request.method.startsWith("calendar.")
    )
      return undefined;
    const { id, request } = message,
      access = context.core.access;
    if (!access.verified || access.blocked || !access.calendar)
      return { kind: "failure", id, error: { kind: "denied" } };
    const conflict = (): HostToUi => ({
      kind: "failure",
      id,
      error: { kind: "calendarConflict", current: structuredClone(config) },
    });
    switch (request.method) {
      case "calendar.noticeTest": {
        if (context.core.rights !== "connected")
          return { kind: "failure", id, error: { kind: "denied" } };
        if (!context.windowsNotificationsEnabled)
          return {
            kind: "response",
            id,
            result: { method: request.method, accepted: false },
          };
        if (config.documents.alerts !== "ready")
          return {
            kind: "failure",
            id,
            error: {
              kind:
                config.documents.alerts === "protected"
                  ? "protected"
                  : "coreUnavailable",
            },
          };
        const now = Date.now();
        if (now - lastNoticeTest < calendarNoticeTestIntervalMs)
          return { kind: "failure", id, error: { kind: "busy" } };
        lastNoticeTest = now;
        context.emit?.({
          kind: "event",
          event: {
            topic: "calendarNotice",
            value: {
              kind: "test",
              id: next(),
              requestId: id,
              issuedAt: now,
              expiresAt: now + calendarNoticeTtlMs,
              silent: !config.alerts.channels.sound || context.core.live,
            },
          },
        });
        return {
          kind: "response",
          id,
          result: { method: request.method, accepted: true },
        };
      }

      case "calendar.icsPrepare": {
        replacementId = undefined;
        icsHash = undefined;
        const prepared = mockCalendarIcs(
          value,
          config,
          request.scope,
          request.alarm,
          clock(),
        );
        if (typeof prepared !== "string") icsHash = prepared.preparedHash;
        return typeof prepared === "string"
          ? { kind: "failure", id, error: { kind: prepared } }
          : {
              kind: "response",
              id,
              result: { method: request.method, value: prepared },
            };
      }
      case "calendar.icsReplace": {
        if (
          !replacementId ||
          request.confirmationId !== replacementId ||
          clock() < replacementAt ||
          clock() - replacementAt >= calendarIcsConfirmationMaxAgeMs
        )
          return { kind: "failure", id, error: { kind: "rejected" } };
        replacementId = undefined;
        return {
          kind: "response",
          id,
          result: {
            method: request.method,
            status: request.replace ? "saved" : "cancelled",
          },
        };
      }
      case "calendar.icsExport":
        if (icsHash === undefined || request.preparedHash !== icsHash)
          return { kind: "failure", id, error: { kind: "rejected" } };
        icsHash = undefined;
        if (context.sceneName === "calendar-ics-replace-reference") {
          replacementId = (++replacementSequence)
            .toString(16)
            .padStart(calendarRevisionLength, "0");
          replacementAt = clock();
          return {
            kind: "response",
            id,
            result: {
              method: request.method,
              status: "replacementRequired",
              confirmationId: replacementId,
            },
          };
        }
        return {
          kind: "response",
          id,
          result: { method: request.method, status: "cancelled" },
        };
      case "calendar.historyLoad":
        return {
          kind: "response",
          id,
          result: { method: request.method, value: structuredClone(history) },
        };
      case "calendar.load":
      case "calendar.refresh":
        if (
          request.method === "calendar.refresh" &&
          context.core.services !== "connected"
        )
          return { kind: "failure", id, error: { kind: "coreUnavailable" } };
        if (request.method === "calendar.refresh")
          context.emit?.({
            kind: "event",
            event: {
              topic: "calendarRefreshed",
              value: structuredClone(value),
              error: null,
            },
          });
        return {
          kind: "response",
          id,
          result: { method: request.method, value: structuredClone(value) },
        };
      case "calendar.configLoad":
        return {
          kind: "response",
          id,
          result: { method: request.method, value: structuredClone(config) },
        };
      case "calendar.alertsSave": {
        if (!isCalendarAlerts(request.alerts))
          return { kind: "failure", id, error: { kind: "rejected" } };
        if (request.expectedRevision !== config.alertsRevision)
          return conflict();
        const proposed = request.alerts,
          old = config.alerts;
        if (alertValue(proposed) === alertValue(old)) break;
        if (proposed.autoLaunch && !old.autoLaunch)
          return { kind: "failure", id, error: { kind: "rejected" } };
        const now = clock();
        const active = [value.official, value.fallback].filter(
          (schedule): schedule is CalendarSchedule =>
            !!schedule &&
            Date.parse(schedule.validFrom) <= now &&
            now < Date.parse(schedule.validUntil),
        );
        const bands = proposed.bands.filter((band) =>
          bandRequiresSchedule(old.bands, band),
        );
        const slots = proposed.slots.filter(
          (slot) =>
            !old.slots.some(
              (previous) =>
                previous.seriesId === slot.seriesId && previous.at === slot.at,
            ),
        );
        if (slots.some((slot) => slot.at * 1000 < now))
          return { kind: "failure", id, error: { kind: "rejected" } };
        if ((bands.length || slots.length) && !active.length)
          return {
            kind: "failure",
            id,
            error: { kind: "calendarScheduleUnavailable" },
          };
        if (
          bands.some(
            (band) =>
              !active.some((schedule) =>
                schedule.series.some(
                  (series) =>
                    series.id === band.seriesId &&
                    series.recurrence.kind === "interval" &&
                    !["weekly", "special"].includes(series.eventKind),
                ),
              ),
          ) ||
          slots.some(
            (slot) =>
              !active.some((schedule) =>
                schedule.series.some(
                  (series) =>
                    series.id === slot.seriesId &&
                    (series.recurrence.kind !== "interval" ||
                      series.eventKind === "weekly" ||
                      series.eventKind === "special") &&
                    starts(
                      schedule,
                      series,
                      slot.at * 1000,
                      slot.at * 1000 + 1,
                      calendarStartsLimit,
                    ).length === 1,
                ),
              ),
          )
        )
          return { kind: "failure", id, error: { kind: "rejected" } };
        config.alerts = structuredClone(proposed);
        config.alertsRevision = next();
        break;
      }
      case "calendar.utcSet":
        if (request.expectedRevision !== config.prefsRevision)
          return conflict();
        if (config.utc === request.utc) break;
        config.utc = request.utc;
        value.utc = request.utc;
        config.prefsRevision = next();
        break;
      case "calendar.notifyWeekSet":
        if (request.expectedRevision !== config.alertsRevision)
          return conflict();
        if (config.alerts.notifyWeek === request.enabled) break;
        config.alerts.notifyWeek = request.enabled;
        config.alertsRevision = next();
        break;
      case "calendar.followSet": {
        if (request.expectedRevision !== config.followingRevision)
          return conflict();
        if (config.following.includes(request.seriesId) === request.followed)
          break;
        if (request.followed) {
          const now = clock(),
            active = [value.official, value.fallback].filter(
              (s) =>
                s &&
                Date.parse(s.validFrom) <= now &&
                now < Date.parse(s.validUntil),
            );
          if (!active.length)
            return {
              kind: "failure",
              id,
              error: { kind: "calendarScheduleUnavailable" },
            };
          if (
            !active.some((s) =>
              s?.series.some((s) => s.id === request.seriesId),
            )
          )
            return { kind: "failure", id, error: { kind: "rejected" } };
        }
        const ids = config.following.filter((s) => s !== request.seriesId);
        if (request.followed) ids.push(request.seriesId);
        if (ids.length > calendarSeriesLimit)
          return { kind: "failure", id, error: { kind: "rejected" } };
        config.following = ids;
        value.following = [...ids];
        config.followingRevision = next();
        break;
      }
      default:
        return undefined;
    }
    return {
      kind: "response",
      id,
      result: { method: request.method, value: structuredClone(config) },
    };
  };
}
