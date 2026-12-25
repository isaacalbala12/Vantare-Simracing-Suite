import { useQuery } from "@tanstack/react-query";
import type { HomeView } from "../../../contract/generated/contract";
import { useHost } from "../../app/Host";
import { closed } from "../../app/navigation";
import { useNewProfile } from "../../app/new-profile";
import { type LaunchStep, useRace } from "../../app/Race";
import { useSettings } from "../../app/SettingsState";
import { useUi } from "../../app/UiState";
import { Glyph, type GlyphName } from "../../assets/icons/Glyph";
import { calendarText } from "../../i18n/calendar";
import { calendarHubText as hubText } from "../../i18n/calendarHub";
import { homeText as t } from "../../i18n/home";
import { circuit, duration, raceText } from "../../i18n/race";
import { capital, cityName, dayName } from "../../ui/calendar/format";
import { clock } from "../../ui/calendarDate";
import { FirstStep } from "../../ui/home/Hero";
import { After, Strip } from "../../ui/home/Lists";
import {
  Button,
  Empty,
  Failure,
  Row,
  type RowTone,
  Section,
} from "../../ui/kit";
import { raceMinutes } from "../calendar/rows";
import { useReports } from "../testing/ReportsState";
import { useAttention } from "./attention";

const stripShown = 4;
const stepLook: Record<LaunchStep["state"], [GlyphName, RowTone, boolean?]> = {
  "not-selected": ["minus", "quiet"],
  pending: ["circle", "quiet"],
  waiting: ["circle", "quiet"],
  launching: ["loader-circle", "quiet", true],
  ready: ["check", "ok"],
  failed: ["triangle-alert", "needs"],
  cancelled: ["minus", "quiet"],
  "not-run": ["circle", "quiet"],
};
export function OpeningSteps({ steps }: { steps: LaunchStep[] }) {
  return (
    <Strip
      title={t.sections.opening}
      rows={steps.map((step) => {
        const [icon, tone, spin] = stepLook[step.state];
        return {
          id: step.key,
          row: (
            <Row
              icon={icon}
              tone={tone}
              spin={spin}
              title={step.name}
              detail={raceText.steps[step.state]}
            />
          ),
        };
      })}
    />
  );
}
/** Estrategia aceptada para este circuito; solo lee lo que ya está abierto. */
function usePlan(track: string | undefined) {
  const { client } = useHost();
  const { core } = useRace();
  const settings = useSettings();
  const open =
    !!track &&
    !closed("strategy", core.access, settings.view?.general.analisisBeta);
  const { data } = useQuery({
    queryKey: ["home", "strategy"],
    enabled: !!client && open,
    staleTime: 0,
    queryFn: async () => {
      const reply = await client?.request({ method: "strategy.view" });
      if (reply?.method !== "strategy.view") return null;
      return reply.value.events;
    },
  });
  if (!open || !track) return undefined;
  const name = circuit(track).name.toLowerCase();
  const event = data?.find(
    (item) =>
      item.acceptedPlan !== "none" && item.track.toLowerCase().includes(name),
  );
  return { event };
}
interface Todo {
  id: string;
  icon: GlyphName;
  tone: RowTone;
  title: string;
  detail?: string;
  action: { label: string; busy?: boolean; run: () => void };
}
/** Lo que falta antes de salir; lo que está bien no se dice. */
function useBefore(home?: HomeView): Todo[] {
  const race = useRace();
  const navigate = useUi((state) => state.navigate);
  const openRace = useUi((state) => state.openRace);
  const newProfile = useNewProfile();
  const { launcher, profile, next } = race;
  const plan = usePlan(next?.series.track);
  const missing = (profile?.apps ?? [])
    .flatMap((id) => launcher?.apps.find((app) => app.id === id) ?? [])
    .find((app) => !app.available);
  const long = next ? raceMinutes(next.series) : 0;
  const items: Todo[] = [];
  // Si el botón grande ya es «Arreglar» o «Crear perfil», no se repite aquí.
  const said = !home?.sim.connected && !!race.block?.fix;
  if (!said && !profile)
    items.push({
      id: "profile",
      icon: "circle-help",
      tone: "warn",
      title: t.before.noProfile,
      detail: t.before.noProfileDetail,
      action: { label: t.actions.fix.new, run: () => void newProfile() },
    });
  else if (!said && profile && missing && !launcher?.scanning)
    items.push({
      id: "missing",
      icon: "triangle-alert",
      tone: "needs",
      title: t.before.missing(missing.name),
      action: {
        label: t.actions.fix.launcher,
        run: () => race.openProfile(profile.id),
      },
    });
  items.push(...overlays(home, () => navigate("studio")));
  if (plan && !plan.event && long >= 60)
    items.push({
      id: "plan",
      icon: "circle-help",
      tone: "warn",
      title: t.before.unplanned(duration(long)),
      action: { label: t.actions.prepare, run: () => navigate("strategy") },
    });
  if (next && !next.alertTime)
    items.push({
      id: "alert",
      icon: "circle",
      tone: "quiet",
      title: t.before.noAlert,
      action: {
        label: t.actions.remind,
        run: () => openRace(next.series.id, next.at),
      },
    });
  return items;
}
function overlays(home: HomeView | undefined, open: () => void): Todo[] {
  if (!home || home.layout.widgets.length) return [];
  return [
    {
      id: "overlays",
      icon: "circle-help",
      tone: "warn",
      title:
        home.layout.state === "protected"
          ? t.before.overlaysUnknown
          : t.before.noOverlays,
      action: { label: t.actions.place, run: open },
    },
  ];
}
/** En pista no hay nada que preparar: solo lo que no está pasando. */
function useDuring(home?: HomeView): Todo[] {
  const settings = useSettings();
  const navigate = useUi((state) => state.navigate);
  const { core } = useRace();
  const general = settings.view?.general;
  const items = overlays(home, () => navigate("studio"));
  if (
    !closed("analysis", core.access, general?.analisisBeta) &&
    general &&
    !general.grabacion
  )
    items.push({
      id: "recording",
      icon: "minus",
      tone: "quiet",
      title: t.before.notRecording,
      action: { label: t.actions.change, run: () => navigate("settings") },
    });
  return items;
}
/** Lo que te espera y se puede resolver con un botón. */
function useWaiting(quiet: boolean): Todo[] {
  const { profile } = useRace();
  // Lo que falla del perfil elegido ya sale en «Antes de salir».
  const attention = useAttention().filter(
    (item) => !profile || item.missingIn !== profile.id,
  );
  const { participation, access } = useReports();
  const navigate = useUi((state) => state.navigate);
  const items: Todo[] = attention.flatMap((item) =>
    item.action
      ? [
          {
            id: item.id,
            icon: item.icon,
            tone: item.needs && !quiet ? "needs" : "quiet",
            title: item.title,
            detail: item.detail,
            action: item.action,
          },
        ]
      : [],
  );
  const pending = access.tester
    ? participation.questionnaires.find((item) => item.score === null)
    : undefined;
  if (pending)
    items.push({
      id: "questionnaire",
      icon: "clipboard-check",
      tone: "quiet",
      title: t.attention.questionnaire,
      detail: pending.title,
      action: { label: t.actions.answer, run: () => navigate("testing") },
    });
  return items;
}
/** La franja entre la foto y «Después»; sin nada que hacer, no existe. */
export function Attention({
  home,
  moment,
}: {
  home?: HomeView;
  moment: "track" | "busy" | "calm";
}) {
  const before = useBefore(home);
  const during = useDuring(home);
  const waiting = useWaiting(moment !== "calm");
  const prepare = moment === "track" ? during : moment === "calm" ? before : [];
  const items = [...prepare, ...(moment === "track" ? [] : waiting)];
  if (!items.length) return null;
  return (
    <Strip
      title={prepare.length ? t.sections.before : t.sections.waiting}
      rows={items.slice(0, stripShown).map((item) => ({
        id: item.id,
        row: (
          <Row
            icon={item.icon}
            tone={item.tone}
            title={item.title}
            detail={item.detail}
            action={
              <Button
                size="sm"
                busy={item.action.busy}
                onClick={item.action.run}
              >
                {item.action.label}
              </Button>
            }
          />
        ),
      }))}
    />
  );
}
/** «20:20» si es hoy; si no, con el día delante. */
function cardTime(at: number, now: number, utc: boolean) {
  const day = dayName(at, now, utc);
  const time = clock(at, utc);
  return day === calendarText.today ? time : `${capital(day)} ${time}`;
}
export function Coming() {
  const race = useRace();
  const openRace = useUi((state) => state.openRace);
  const { calendar, coming, next, now, utc, following } = race;
  const title = race.core.live
    ? t.sections.after
    : next
      ? t.sections.next
      : following.length
        ? t.sections.comingMine
        : t.sections.coming;
  const city = cityName();
  const zone = utc
    ? hubText.head.utc
    : city
      ? hubText.head.of(city)
      : hubText.head.local;
  const cards = calendar.allowed && !calendar.failed ? coming.slice(0, 3) : [];
  return (
    <After
      title={title}
      zone={cards.length ? t.zone(zone) : undefined}
      cards={cards.map(({ series, at }) => ({
        id: `${series.id}:${at}`,
        para: `serie:${series.id}`,
        nivel: raceText.level(series),
        circuito: series.track,
        title: series.name,
        detail: [
          cardTime(at, now, utc),
          circuit(series.track).name,
          duration(raceMinutes(series)),
        ].join(", "),
        onOpen: () => openRace(series.id, at),
        action: (
          <Button size="sm" onClick={() => race.choose(series.id, at)}>
            <Glyph name="check" size={14} />
            {t.actions.race}
          </Button>
        ),
      }))}
    >
      {!calendar.allowed ? (
        <Empty
          icon="lock"
          title={t.coming.noAccess}
          detail={t.coming.noAccessDetail}
        />
      ) : calendar.failed ? (
        <Failure
          title={t.leads.calendarFailed}
          retry={calendar.reload}
          retryLabel={t.actions.tryAgain}
        />
      ) : (
        <Empty
          icon={race.offline ? "wifi-off" : "calendar"}
          title={
            race.offline
              ? t.coming.offline
              : calendar.missing
                ? t.coming.missing
                : t.coming.empty
          }
          detail={
            calendar.missing && !race.offline
              ? t.coming.missingDetail
              : undefined
          }
        />
      )}
    </After>
  );
}
export function FirstSteps({ home }: { home?: HomeView }) {
  const newProfile = useNewProfile();
  const navigate = useUi((state) => state.navigate);
  const placed = !!home?.layout.widgets.length;
  return (
    <>
      <FirstStep
        color="blue"
        icon="rocket"
        title={t.first.profile}
        detail={t.first.profileDetail}
        action={
          <Button variant="strong" onClick={() => void newProfile()}>
            {t.first.profileAction}
          </Button>
        }
      />
      <FirstStep
        color="violet"
        icon="layers"
        done={placed}
        title={t.first.overlays}
        detail={
          placed
            ? t.before.overlays(home?.layout.widgets.length ?? 0)
            : t.first.overlaysDetail
        }
        action={
          <Button onClick={() => navigate("studio")}>
            {placed ? t.actions.move : t.first.overlaysAction}
          </Button>
        }
      />
    </>
  );
}
export function Later() {
  return (
    <Section title={t.sections.later}>
      {t.first.later.map(([icon, title, detail]) => (
        <Row key={title} icon={icon} title={title} detail={detail} />
      ))}
    </Section>
  );
}
