import {
  createContext,
  type ReactNode,
  useContext,
  useEffect,
  useState,
} from "react";
import { useStore } from "zustand";
import { createStore } from "zustand/vanilla";
import type { HostError } from "../../../contract/generated/contract";
import { useAccountSession } from "../../app/AccountSession";
import { deletedRecordings } from "../../app/analysis-recording-status";
import { useHost } from "../../app/Host";
import { notices as text } from "../../i18n/notifications";
import { recordingStatusText } from "../../i18n/recording-status.es";
import { seedNotificationScene } from "../../qa/notifications-scene";
import { type Center, type Filter, type NoticeInput, publish } from "./center";
import { connectEmitters } from "./emitters";

const notifiableFailures = [
  "io",
  "unsupported",
  "incompatible",
] as const satisfies readonly HostError["kind"][];

interface State extends Center {
  filter: Filter;
  setFilter: (filter: Filter) => void;
  add: (input: NoticeInput, at?: number, muted?: boolean) => void;
  read: (id?: string) => void;
  /** Devuelve cómo deshacerlo. */
  clear: () => () => void;
  resetReports: () => void;
  /** A status read whose reply must not publish the cleanup notice. */
  quietStatus: (id: number) => void;
  takeQuietStatus: (id: number) => boolean;
}
export function createNotifications() {
  const dismissed = new Set<string>();
  const quiet = new Set<number>();
  const store = createStore<State>((set, get) => ({
    filter: "all",
    setFilter: (filter) => set({ filter }),
    records: [],
    sequence: 0,
    add: (input, at = Date.now(), muted = false) =>
      set((state) =>
        dismissed.has(input.dedupeKey)
          ? state
          : publish(state, input, at, muted),
      ),
    read: (id) =>
      set((state) => ({
        records: state.records.map((record) =>
          !id || record.id === id ? { ...record, unread: false } : record,
        ),
      })),
    clear: () => {
      const cleared = get().records;
      const added: string[] = [];
      for (const record of cleared) {
        if (
          record.source === "report" ||
          record.source === "updater" ||
          record.dedupeKey.startsWith("analysis.prune.")
        )
          if (!dismissed.has(record.dedupeKey)) {
            dismissed.add(record.dedupeKey);
            added.push(record.dedupeKey);
          }
      }
      set({ records: [] });
      return () => {
        for (const key of added) dismissed.delete(key);
        // Lo llegado después se queda; lo repetido no se duplica.
        set(({ records }) => ({
          records: [
            ...records,
            ...cleared.filter((old) =>
              records.every((now) => now.dedupeKey !== old.dedupeKey),
            ),
          ],
        }));
      };
    },
    resetReports: () => {
      for (const key of dismissed)
        if (key.startsWith("report:")) dismissed.delete(key);
      set({
        records: get().records.filter((record) => record.source !== "report"),
      });
    },
    quietStatus: (id) => {
      quiet.add(id);
    },
    takeQuietStatus: (id) => quiet.delete(id),
  }));
  seedNotificationScene(store.getState().add);
  return store;
}
const Context = createContext<
  ReturnType<typeof createNotifications> | undefined
>(undefined);
// Mount under AccountProvider: report notices share its synchronous access generation.
export function NotificationsProvider({ children }: { children: ReactNode }) {
  const [store] = useState(createNotifications);
  const { client } = useHost();
  const session = useAccountSession();
  useEffect(() => {
    if (!client) return;
    const emitters = connectEmitters(
      client,
      {
        resetReports: () => store.getState().resetReports(),
        add: (input) => store.getState().add(input),
        changeReports: (update) =>
          store.setState((state) => ({ records: update(state.records) })),
      },
      session,
    );
    const dispose = client?.listen((message) => {
      if (
        message.kind === "response" &&
        message.result.method === "analysis.status" &&
        !store.getState().takeQuietStatus(message.id)
      ) {
        const batch = deletedRecordings(message.result.status);
        if (batch)
          store.getState().add(
            {
              source: "system",
              severity: "info",
              dedupeKey: `analysis.prune.${batch.atMs}`,
              title: recordingStatusText.notification,
              text: recordingStatusText.notice(batch.items.length),
            },
            batch.atMs,
          );
      }
      if (
        message.kind === "response" &&
        message.result.method === "notifications.test"
      )
        store.getState().add({
          source: "system",
          severity: message.result.accepted ? "info" : "warning",
          dedupeKey: "system.test",
          title: text.test,
          text: message.result.accepted ? text.testSent : text.testFailed,
        });
      if (
        message.kind === "failure" &&
        !emitters.ownsFailure(message.id) &&
        notifiableFailures.some((kind) => kind === message.error.kind)
      )
        store.getState().add({
          source: "system",
          severity: "error",
          dedupeKey: `hub.failure.${message.error.kind}`,
          title: text.localError,
          text: text.failure,
        });
    });
    return () => {
      emitters.dispose();
      dispose?.();
    };
  }, [client, store, session]);
  return <Context.Provider value={store}>{children}</Context.Provider>;
}
export function useNotifications() {
  const store = useContext(Context);
  if (!store) throw Error("Notifications provider missing");
  return useStore(store, (state) => state);
}
