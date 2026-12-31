import { useCallback, useEffect, useRef, useState } from "react";
import { isCalendarAlerts } from "../../../contract/calendar-config-validation";
import type {
  CalendarBand,
  CalendarConfigView,
} from "../../../contract/generated/calendar";
import {
  calendarBandsLimit,
  calendarSlotsLimit,
} from "../../../contract/generated/calendar";
import type { HostError, Request } from "../../../contract/generated/contract";
import { useHost } from "../../app/Host";
import { useKept } from "../../app/kept";
import { HostFailure } from "../../bridge/client";
import {
  applyAlertChange,
  bandChange,
  type CalendarAlertChange,
} from "./AlertChange";

export type CalendarPreferenceFailure =
  | HostError["kind"]
  | "bandsLimit"
  | "slotsLimit"
  | "duplicates";
type Intent =
  | { kind: "utc"; value: boolean }
  | { kind: "notifyWeek"; value: boolean }
  | { kind: "alerts"; change: CalendarAlertChange }
  | { kind: "follow"; id: string; value: boolean };
/**
 * El armazón y el Calendario guardan cada uno su copia. Quien guarda avisa a las
 * demás para que la vuelvan a leer: menú, Inicio y ficha dicen lo mismo.
 */
const copies = new WeakMap<object, Set<() => void>>();
function copiesOf(client: object) {
  const set = copies.get(client) ?? new Set<() => void>();
  copies.set(client, set);
  return set;
}
/**
 * «Deshacer» de un aviso quitado: sobre lo que haya guardado ahora, aunque ya
 * se haya salido de Calendario.
 */
export async function restoreAlert(
  client: NonNullable<ReturnType<typeof useHost>["client"]>,
  change: CalendarAlertChange,
  alive: () => boolean,
) {
  const loaded = await client.request({ method: "calendar.configLoad" });
  if (
    loaded.method !== "calendar.configLoad" ||
    loaded.value.alertsRevision === null
  )
    throw new HostFailure({ kind: "rejected" });
  if (!alive()) return;
  const alerts = applyAlertChange(loaded.value.alerts, change);
  if (!isCalendarAlerts(alerts)) throw new HostFailure({ kind: "rejected" });
  await client.request({
    method: "calendar.alertsSave",
    alerts,
    expectedRevision: loaded.value.alertsRevision,
  });
  for (const reread of copiesOf(client)) reread();
}
export function useCalendarPreferences(allowed: boolean) {
  const { client } = useHost();
  const [config, setConfig] = useKept<CalendarConfigView | undefined>(
    "calendar.config",
    undefined,
  );
  const [busy, setBusy] = useState(false),
    [failure, setFailure] = useState<CalendarPreferenceFailure>();
  const [failureIntent, setFailureIntent] = useState<Intent["kind"]>();
  const current = useRef<CalendarConfigView | undefined>(config),
    intent = useRef<Intent | undefined>(undefined),
    generation = useRef(0),
    pending = useRef(false),
    stale = useRef(false),
    own = useRef<() => void>(undefined),
    access = useRef(allowed);
  access.current = allowed;
  const apply = useCallback(
    async (action?: Intent) => {
      if (!client || !access.current || pending.current) return;
      const epoch = generation.current,
        snapshot = current.current;
      if (action && !snapshot) return;
      setFailureIntent(action?.kind);
      let request: Request = { method: "calendar.configLoad" };
      if (action && snapshot) {
        const document =
          action.kind === "utc"
            ? "prefs"
            : action.kind === "notifyWeek" || action.kind === "alerts"
              ? "alerts"
              : "following";
        const revision =
          action.kind === "utc"
            ? snapshot.prefsRevision
            : action.kind === "notifyWeek" || action.kind === "alerts"
              ? snapshot.alertsRevision
              : snapshot.followingRevision;
        if (snapshot.documents[document] !== "ready" || revision === null) {
          intent.current = action;
          setFailure(
            snapshot.documents[document] === "unavailable"
              ? "coreUnavailable"
              : "rejected",
          );
          return;
        }
        if (action.kind === "utc")
          request = {
            method: "calendar.utcSet",
            utc: action.value,
            expectedRevision: revision,
          };
        else if (action.kind === "notifyWeek")
          request = {
            method: "calendar.notifyWeekSet",
            enabled: action.value,
            expectedRevision: revision,
          };
        else if (action.kind === "alerts") {
          const removal =
            action.change.kind === "clear" ||
            ((action.change.kind === "band" || action.change.kind === "slot") &&
              !action.change.enabled);
          if (!isCalendarAlerts(snapshot.alerts) && !removal) {
            setFailure("duplicates");
            return;
          }
          const alerts = applyAlertChange(snapshot.alerts, action.change);
          if (alerts.bands.length > calendarBandsLimit) {
            setFailure("bandsLimit");
            return;
          }
          if (alerts.slots.length > calendarSlotsLimit) {
            setFailure("slotsLimit");
            return;
          }
          if (!isCalendarAlerts(alerts)) {
            setFailure("duplicates");
            return;
          }
          request = {
            method: "calendar.alertsSave",
            alerts,
            expectedRevision: revision,
          };
        } else
          request = {
            method: "calendar.followSet",
            seriesId: action.id,
            followed: action.value,
            expectedRevision: revision,
          };
      }
      intent.current = action;
      pending.current = true;
      setBusy(true);
      setFailure(undefined);
      try {
        const reply = await client.request(request);
        // Antes de comprobar si esta pantalla sigue: lo guardado, guardado está.
        if (action)
          for (const reread of copiesOf(client))
            if (reread !== own.current) reread();
        if (epoch !== generation.current || !access.current) return;
        if (
          reply.method !== request.method ||
          (reply.method !== "calendar.configLoad" &&
            reply.method !== "calendar.utcSet" &&
            reply.method !== "calendar.notifyWeekSet" &&
            reply.method !== "calendar.alertsSave" &&
            reply.method !== "calendar.followSet")
        )
          throw new HostFailure({ kind: "rejected" });
        current.current = reply.value;
        setConfig(reply.value);
        setFailure(undefined);
        setFailureIntent(undefined);
        intent.current = undefined;
        return reply.value;
      } catch (error) {
        if (epoch !== generation.current || !access.current) return;
        if (error instanceof HostFailure) {
          if (error.detail.kind === "calendarConflict") {
            current.current = error.detail.current;
            setConfig(error.detail.current);
          }
          setFailure(error.detail.kind);
        } else setFailure("coreUnavailable");
      } finally {
        if (epoch === generation.current) {
          pending.current = false;
          setBusy(false);
          // Otra copia guardó mientras esta leía.
          if (stale.current) {
            stale.current = false;
            own.current?.();
          }
        }
      }
    },
    [client, setConfig],
  );
  useEffect(() => {
    if (!client) return;
    const set = copiesOf(client);
    const reread = () => {
      if (pending.current) stale.current = true;
      else void apply();
    };
    own.current = reread;
    set.add(reread);
    return () => {
      set.delete(reread);
    };
  }, [client, apply]);
  useEffect(() => {
    generation.current++;
    pending.current = false;
    intent.current = undefined;
    if (!allowed) {
      current.current = undefined;
      setConfig(undefined);
    }
    setBusy(false);
    setFailure(undefined);
    setFailureIntent(undefined);
    if (allowed) void apply();
    return () => {
      generation.current++;
    };
  }, [allowed, apply, setConfig]);
  return {
    config,
    busy,
    failure,
    failureIntent,
    canRetry:
      failure !== "calendarConflict" &&
      failure !== "bandsLimit" &&
      failure !== "slotsLimit" &&
      failure !== "duplicates",
    canUtc:
      allowed &&
      !busy &&
      config?.documents.prefs === "ready" &&
      config.prefsRevision !== null,
    canAlerts:
      allowed &&
      config?.documents.alerts === "ready" &&
      config.alertsRevision !== null,
    canNotifyWeek:
      allowed &&
      !busy &&
      config?.documents.alerts === "ready" &&
      config.alertsRevision !== null,
    canFollow:
      allowed &&
      !busy &&
      config?.documents.following === "ready" &&
      config.followingRevision !== null,
    reload: () => apply(),
    utc: async (value: boolean) => {
      await apply({ kind: "utc", value });
    },
    notifyWeek: async (value: boolean) => {
      await apply({ kind: "notifyWeek", value });
    },
    follow: async (id: string, value: boolean) => {
      await apply({ kind: "follow", id, value });
    },
    alert: async (change: CalendarAlertChange) => {
      await apply({ kind: "alerts", change });
    },
    /** Como `alert`, y dice si quedó guardado. */
    alertSaved: async (change: CalendarAlertChange) =>
      !!(await apply({ kind: "alerts", change })),
    band: async (id: string, value: CalendarBand | undefined) => {
      if (current.current)
        await apply({
          kind: "alerts",
          change: bandChange(current.current.alerts, id, value),
        });
    },
    retry: () =>
      failure === "calendarConflict"
        ? Promise.resolve()
        : apply(intent.current),
    discard: () => {
      intent.current = undefined;
      setFailure(undefined);
      setFailureIntent(undefined);
    },
  };
}
