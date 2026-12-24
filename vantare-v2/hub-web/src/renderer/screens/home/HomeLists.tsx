import { useQuery } from "@tanstack/react-query";
import type { HomeView } from "../../../contract/generated/contract";
import { useHost } from "../../app/Host";
import { closed } from "../../app/navigation";
import { useNewProfile } from "../../app/new-profile";
import { type LaunchStep, useRace } from "../../app/Race";
import { useSettings } from "../../app/SettingsState";
import { useUi } from "../../app/UiState";
import type { GlyphName } from "../../assets/icons/Glyph";
import { homeText as t } from "../../i18n/home";
import { circuit, duration, raceText } from "../../i18n/race";
import { clock, datePart } from "../../ui/calendarDate";
import { FirstStep } from "../../ui/home/Hero";
import {
  Button,
  Empty,
  Failure,
  Row,
  type RowTone,
  Section,
} from "../../ui/kit";
import { raceMinutes } from "../calendar/rows";
import { useNotifications } from "../notifications/NotificationsState";
import { useReports } from "../testing/ReportsState";
import { useAttention } from "./attention";
import { whenText } from "./view";

const shown = 4;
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
    <Section title={t.sections.opening} count={steps.length}>
      {steps.map((step) => {
        const [icon, tone, spin] = stepLook[step.state];
        return (
          <Row
            key={step.key}
            icon={icon}
            tone={tone}
            spin={spin}
            title={step.name}
            detail={raceText.steps[step.state]}
          />
        );
      })}
    </Section>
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
function Overlays({ home }: { home?: HomeView }) {
  const navigate = useUi((state) => state.navigate);
  const widgets = home?.layout.widgets ?? [];
  return (
    <Row
      icon={widgets.length ? "check" : "circle-help"}
      tone={widgets.length ? "ok" : "warn"}
      title={
        widgets.length
          ? t.before.overlays(widgets.length)
          : home?.layout.state === "protected"
            ? t.before.overlaysUnknown
            : t.before.noOverlays
      }
      detail={
        widgets.length
          ? [...new Set(widgets.map((item) => t.widgets[item.kind]))]
              .slice(0, 5)
              .join(", ")
          : t.before.noOverlaysDetail
      }
      action={
        <Button size="sm" variant="ghost" onClick={() => navigate("studio")}>
          {t.actions.move}
        </Button>
      }
    />
  );
}
/** En pista no hay nada que preparar: se dice qué está pasando solo. */
export function During({ home }: { home?: HomeView }) {
  const settings = useSettings();
  const { core } = useRace();
  const general = settings.view?.general;
  const recorded = !closed("analysis", core.access, general?.analisisBeta);
  return (
    <Section title={t.sections.during}>
      <Overlays home={home} />
      {recorded && general && (
        <Row
          icon={general.grabacion ? "check" : "minus"}
          tone={general.grabacion ? "ok" : "quiet"}
          title={general.grabacion ? t.before.recording : t.before.notRecording}
          detail={
            general.grabacion
              ? t.before.recordingDetail
              : t.before.notRecordingDetail
          }
        />
      )}
      <Row
        icon="check"
        tone="ok"
        title={t.before.quiet}
        detail={t.before.quietDetail}
      />
    </Section>
  );
}
export function BeforeStart({ home }: { home?: HomeView }) {
  const race = useRace();
  const navigate = useUi((state) => state.navigate);
  const openRace = useUi((state) => state.openRace);
  const newProfile = useNewProfile();
  const { launcher, profile, next, now, utc, channels } = race;
  const plan = usePlan(next?.series.track);
  const apps = (profile?.apps ?? []).flatMap(
    (id) => launcher?.apps.find((app) => app.id === id) ?? [],
  );
  const missing = apps.find((app) => !app.available);
  const long = next ? raceMinutes(next.series) : 0;
  const ways = channels
    ? (["windows", "inTrack", "sound"] as const)
        .filter((key) => channels[key])
        .map((key) => t.before.channels[key])
        .join(t.hero.and)
    : "";
  return (
    <Section title={t.sections.before}>
      {profile ? (
        <Row
          icon={
            launcher?.scanning
              ? "loader-circle"
              : missing
                ? "triangle-alert"
                : "check"
          }
          spin={launcher?.scanning}
          tone={launcher?.scanning ? "quiet" : missing ? "needs" : "ok"}
          title={
            launcher?.scanning
              ? t.before.scanning
              : missing
                ? t.before.missing(missing.name)
                : t.before.apps
          }
          detail={apps.map((app) => app.name).join(", ")}
          action={
            <Button
              size="sm"
              variant={missing ? "neutral" : "ghost"}
              onClick={() => race.openProfile(profile.id)}
            >
              {missing ? t.actions.fix.launcher : t.actions.change}
            </Button>
          }
        />
      ) : (
        <Row
          icon="circle-help"
          tone="warn"
          title={t.before.noProfile}
          detail={t.before.noProfileDetail}
          action={
            <Button size="sm" onClick={() => void newProfile()}>
              {t.actions.fix.new}
            </Button>
          }
        />
      )}
      <Overlays home={home} />
      {plan?.event ? (
        <Row
          icon="check"
          tone="ok"
          title={t.before.planned}
          detail={plan.event.name}
          action={
            <Button
              size="sm"
              variant="ghost"
              onClick={() => navigate("strategy")}
            >
              {t.actions.plan}
            </Button>
          }
        />
      ) : plan && long >= 60 ? (
        <Row
          icon="circle-help"
          tone="warn"
          title={t.before.unplanned}
          detail={t.before.unplannedDetail(duration(long))}
          action={
            <Button size="sm" onClick={() => navigate("strategy")}>
              {t.actions.prepare}
            </Button>
          }
        />
      ) : null}
      {next &&
        (next.alertTime ? (
          <Row
            icon="check"
            tone="ok"
            title={t.before.alert(clock(next.alertTime, utc))}
            detail={ways || t.before.noChannels}
            action={
              <Button
                size="sm"
                variant="ghost"
                onClick={() => openRace(next.series.id, next.at)}
              >
                {t.actions.change}
              </Button>
            }
          />
        ) : (
          <Row
            icon="circle"
            title={t.before.noAlert}
            detail={t.before.noAlertDetail(whenText(next.at, now, utc))}
            action={
              <Button
                size="sm"
                onClick={() => openRace(next.series.id, next.at)}
              >
                {t.actions.remind}
              </Button>
            }
          />
        ))}
    </Section>
  );
}
export function Waiting({ quiet }: { quiet: boolean }) {
  const { profile } = useRace();
  // Lo que falla del perfil elegido ya sale en «Antes de salir».
  const attention = useAttention().filter(
    (item) => !profile || item.missingIn !== profile.id,
  );
  const { participation, access } = useReports();
  const navigate = useUi((state) => state.navigate);
  const pending = access.tester
    ? participation.questionnaires.find((item) => item.score === null)
    : undefined;
  const count = attention.length + (pending ? 1 : 0);
  return (
    <Section
      title={quiet ? t.sections.canWait : t.sections.waiting}
      count={count}
    >
      {attention.slice(0, pending ? shown - 1 : shown).map((item) => (
        <Row
          key={item.id}
          icon={item.icon}
          tone={item.needs && !quiet ? "needs" : "quiet"}
          title={item.title}
          detail={item.detail}
          action={
            item.action && (
              <Button
                size="sm"
                busy={item.action.busy}
                onClick={item.action.run}
              >
                {item.action.label}
              </Button>
            )
          }
        />
      ))}
      {pending && (
        <Row
          icon="clipboard-check"
          title={t.attention.questionnaire}
          detail={pending.title}
          action={
            <Button size="sm" onClick={() => navigate("testing")}>
              {t.actions.answer}
            </Button>
          }
        />
      )}
      {!count && (
        <Empty
          icon="check"
          title={t.attention.clear}
          detail={t.attention.clearDetail}
        />
      )}
    </Section>
  );
}
export function Coming() {
  const race = useRace();
  const navigate = useUi((state) => state.navigate);
  const { calendar, coming, next, now, utc, following } = race;
  return (
    <Section
      title={
        race.core.live
          ? t.sections.after
          : next
            ? t.sections.else
            : following.length
              ? t.sections.comingMine
              : t.sections.coming
      }
      action={
        calendar.allowed && (
          <Button
            size="sm"
            variant="ghost"
            onClick={() => navigate("calendar")}
          >
            {t.actions.all}
          </Button>
        )
      }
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
      ) : coming.length ? (
        coming.slice(0, shown).map(({ series, at }) => (
          <Row
            key={`${series.id}:${at}`}
            lead={clock(at, utc)}
            title={series.name}
            detail={[
              circuit(series.track).name,
              following.length
                ? undefined
                : series.classes.map((item) => item.name).join(", "),
              duration(raceMinutes(series)),
            ]
              .filter(Boolean)
              .join(t.hero.separator)}
            trailing={raceText.within(at - now)}
            action={
              <Button size="sm" onClick={() => race.choose(series.id, at)}>
                {t.actions.race}
              </Button>
            }
          />
        ))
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
    </Section>
  );
}
export function Last({ home }: { home?: HomeView }) {
  const { client } = useHost();
  const { core, now } = useRace();
  const settings = useSettings();
  const navigate = useUi((state) => state.navigate);
  const { records, read } = useNotifications();
  const analysis = !closed(
    "analysis",
    core.access,
    settings.view?.general.analisisBeta,
  );
  const { data: recordings } = useQuery({
    queryKey: ["home", "recordings"],
    enabled: !!client && analysis && !core.live,
    staleTime: 0,
    queryFn: async () => {
      const reply = await client?.request({ method: "analysis.catalog" });
      return reply?.method === "analysis.catalog" ? reply.recordings : [];
    },
  });
  const items = [
    ...(home?.profiles ?? []).flatMap((profile) => {
      const at = Date.parse(profile.lastLaunchedAt ?? "");
      return Number.isFinite(at)
        ? [
            {
              id: `profile:${profile.id}`,
              at,
              title: t.last.launched(profile.name),
              open: () => navigate("launcher"),
            },
          ]
        : [];
    }),
    ...(recordings ?? [])
      .filter((item) => !item.recording)
      .map((item) => ({
        id: `recording:${item.id}`,
        at: item.startedAtMs,
        title: t.last.recorded,
        open: () => navigate("analysis"),
      })),
    ...records.map((record) => ({
      id: `notice:${record.id}`,
      at: record.occurredAt,
      title: record.title,
      open: () => {
        read(record.id);
        navigate(
          record.action === "launcher"
            ? "launcher"
            : record.action === "settings:updates"
              ? "settings"
              : record.action === "testing:reports"
                ? "testing"
                : "notifications",
          record.action === "testing:reports" ? "reports" : undefined,
        );
      },
    })),
  ]
    .sort((a, b) => b.at - a.at)
    .slice(0, shown);
  const day = (at: number) => {
    const days = Math.round(
      (new Date(now).setHours(0, 0, 0, 0) - new Date(at).setHours(0, 0, 0, 0)) /
        86_400_000,
    );
    return days <= 0
      ? t.last.today
      : days === 1
        ? t.last.yesterday
        : `${datePart(at, "day", false)} ${datePart(at, "month", false)}`;
  };
  return (
    <Section title={t.sections.last}>
      {items.length ? (
        items.map((item) => (
          <Row
            key={item.id}
            lead={`${day(item.at)} ${clock(item.at, false)}`}
            title={item.title}
            strong={false}
            onOpen={item.open}
          />
        ))
      ) : (
        <Empty icon="clock" title={t.last.empty} detail={t.last.emptyDetail} />
      )}
    </Section>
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
