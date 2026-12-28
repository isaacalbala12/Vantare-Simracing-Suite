import { useQuery } from "@tanstack/react-query";
import type { LauncherView } from "../../../contract/generated/contract";
import { useHost } from "../../app/Host";
import { useUi } from "../../app/UiState";
import { launcherText as text } from "../../i18n/launcher";
import { clock, datePart } from "../../ui/calendarDate";
import { Empty, Page, PageHead, Panel, Row } from "../../ui/kit";
import { ResidentResults } from "../../ui/launcher/ResidentResults";
import { useVisibleNow } from "../../ui/useVisibleNow";
import { useNotifications } from "../notifications/NotificationsState";
import type { ResidentControlController } from "./resident-control";

const shown = 8;
/** Lo lanzado y los avisos del Lanzador, del más reciente al más antiguo. */
function useRecentLaunches(
  control: ResidentControlController,
  onOpen: (id: string) => void,
) {
  const { client } = useHost();
  const navigate = useUi((state) => state.navigate);
  const { records, read } = useNotifications();
  const now = useVisibleNow(60_000);
  const { data: profiles } = useQuery({
    queryKey: ["launcher", "recent"],
    enabled: !!client,
    staleTime: 0,
    queryFn: async () => {
      const reply = await client?.request({ method: "home.get" });
      return reply?.method === "home.get" ? reply.value.profiles : [];
    },
  });
  const items = [
    ...(profiles ?? []).flatMap((profile) => {
      const at = Date.parse(profile.lastLaunchedAt ?? "");
      return Number.isFinite(at)
        ? [
            {
              id: `profile:${profile.id}`,
              at,
              title: text.launched(profile.name),
              open: () => onOpen(profile.id),
            },
          ]
        : [];
    }),
    ...records
      .filter((record) => record.action === "launcher")
      .map((record) => ({
        id: `notice:${record.id}`,
        at: record.occurredAt,
        title: record.title,
        open: () => {
          read(record.id);
          navigate("launcher");
        },
      })),
  ].sort((a, b) => b.at - a.at);
  const day = (at: number) => {
    const days = Math.round(
      (new Date(now).setHours(0, 0, 0, 0) - new Date(at).setHours(0, 0, 0, 0)) /
        86_400_000,
    );
    return days <= 0
      ? text.today
      : days === 1
        ? text.yesterday
        : `${datePart(at, "day", false)} ${datePart(at, "month", false)}`;
  };
  return items.map((item) => ({
    ...item,
    when: `${day(item.at)} ${clock(item.at, false)}`,
  }));
}
/** Los tres últimos, debajo de los carriles del resumen. */
export function RecentLaunches({
  control,
  onOpen,
}: {
  control: ResidentControlController;
  onOpen: (id: string) => void;
}) {
  const items = useRecentLaunches(control, onOpen).slice(0, 3);
  if (!items.length) return null;
  return (
    <section className="v-launcher-recent" aria-label={text.recentTab}>
      <h2>{text.recentTab}</h2>
      <ul>
        {items.map((item) => (
          <li key={item.id}>
            <button type="button" onClick={item.open}>
              <b>{item.title}</b>
              <span>{item.when}</span>
            </button>
          </li>
        ))}
      </ul>
    </section>
  );
}
/** Qué se ha abierto últimamente; si el último falló, por qué y reintentar. */
export function Recent({
  view,
  control,
  onOpen,
}: {
  view?: LauncherView;
  control: ResidentControlController;
  onOpen: (id: string) => void;
}) {
  const items = useRecentLaunches(control, onOpen).slice(0, shown);
  const last =
    control.results.kind === "known" && control.results.value.outcome
      ? control.results.value
      : undefined;
  const failed =
    last?.revision === view?.revision
      ? last?.steps.find((step) => step.state === "failed")
      : undefined;
  const app = failed
    ? view?.profiles.find((item) => item.id === last?.profile)?.apps[
        failed.index
      ]
    : undefined;
  return (
    <Page scroll>
      <PageHead title={text.recentTab} />
      {view && failed && (
        <ResidentResults
          control={control}
          view={view}
          failedName={
            app === undefined
              ? undefined
              : (view.apps.find((item) => item.id === app)?.name ?? app)
          }
          stopped
        />
      )}
      <Panel>
        {items.length ? (
          items.map((item) => (
            <Row
              key={item.id}
              lead={item.when}
              title={item.title}
              strong={false}
              onOpen={item.open}
            />
          ))
        ) : (
          <Empty icon="clock" title={text.recentEmpty} />
        )}
      </Panel>
    </Page>
  );
}
