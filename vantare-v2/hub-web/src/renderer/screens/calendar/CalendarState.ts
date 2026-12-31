import { useQuery } from "@tanstack/react-query";
import { useCallback, useEffect, useRef, useState } from "react";
import type { CalendarView } from "../../../contract/generated/calendar";
import type { HostError } from "../../../contract/generated/contract";
import { coreKey, offline, useHost } from "../../app/Host";
import { useKept } from "../../app/kept";
import { HostFailure } from "../../bridge/client";
import { useVisibleNow } from "../../ui/useVisibleNow";
/** `period`: cada cuánto se mueve su reloj. */
export function useCalendar(period = 1000) {
  const { client } = useHost();
  const { data: core = offline } = useQuery({
    queryKey: coreKey,
    queryFn: async () => offline,
    enabled: false,
  });
  const allowed =
    core.access.verified && !core.access.blocked && core.access.calendar;
  const connected = core.services === "connected";
  const [view, setView] = useKept<CalendarView | undefined>(
    "calendar.view",
    undefined,
  );
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<HostError["kind"]>();
  const now = useVisibleNow(period, allowed);
  // Lo que pasa con «Buscar horario nuevo», que se pide a mano.
  const [check, setCheck] = useState<"working" | "done" | "failed">();
  useEffect(() => {
    if (check !== "done" && check !== "failed") return;
    const timer = setTimeout(() => setCheck(undefined), 4000);
    return () => clearTimeout(timer);
  }, [check]);
  const generation = useRef(0),
    pending = useRef(false),
    access = useRef(allowed),
    updates = useRef(0);
  access.current = allowed;
  const read = useCallback(
    async (method: "calendar.load" | "calendar.refresh") => {
      if (!client || !access.current || pending.current) return;
      const sequence = generation.current,
        update = updates.current;
      pending.current = true;
      setBusy(true);
      setFailure(undefined);
      try {
        const reply = await client.request({ method });
        if (
          sequence !== generation.current ||
          update !== updates.current ||
          !access.current
        )
          return true;
        if (
          reply.method !== method ||
          (reply.method !== "calendar.load" &&
            reply.method !== "calendar.refresh")
        )
          throw new HostFailure({ kind: "rejected" });
        setView(reply.value);
        return true;
      } catch (error) {
        if (
          sequence === generation.current &&
          update === updates.current &&
          access.current
        )
          setFailure(
            error instanceof HostFailure
              ? error.detail.kind
              : "coreUnavailable",
          );
        return false;
      } finally {
        if (sequence === generation.current) {
          pending.current = false;
          setBusy(false);
        }
      }
    },
    [client, setView],
  );
  useEffect(() => {
    generation.current++;
    pending.current = false;
    updates.current++;
    // Sin permiso se olvida; con él, lo anterior se queda hasta que llega.
    if (!allowed) setView(undefined);
    setFailure(undefined);
    setBusy(false);
    setCheck(undefined);
    if (allowed) void read("calendar.load");
    return () => {
      generation.current++;
    };
  }, [allowed, read, setView]);
  useEffect(() => {
    if (!client || !allowed) return;
    const unlisten = client.listen((message) => {
      if (
        message.kind !== "event" ||
        message.event.topic !== "calendarRefreshed" ||
        !access.current
      )
        return;
      updates.current++;
      setView(message.event.value);
      setFailure(message.event.error ?? undefined);
    });
    return () => {
      unlisten();
    };
  }, [client, allowed, setView]);
  return {
    view,
    allowed,
    connected,
    busy,
    loaded: view !== undefined,
    failure,
    now,
    check,
    refresh: async () => {
      if (pending.current) return;
      setCheck("working");
      const ok = await read("calendar.refresh");
      setCheck(ok === undefined ? undefined : ok ? "done" : "failed");
    },
    reload: () => read("calendar.load"),
  };
}
