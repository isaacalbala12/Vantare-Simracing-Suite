import { useQuery } from "@tanstack/react-query";
import type { HomeView } from "../../../contract/generated/contract";
import { useHost } from "../../app/Host";
import { closed } from "../../app/navigation";
import { useNewProfile } from "../../app/new-profile";
import { type LaunchStep, useRace } from "../../app/Race";
import { useRefreshFailed } from "../../app/refresh-failed";
import { useSettings } from "../../app/SettingsState";
import { useUi } from "../../app/UiState";
import type { GlyphName } from "../../assets/icons/Glyph";
import { HostFailure } from "../../bridge/client";
import { commandsText } from "../../i18n/commands.es";
import { homeText as t } from "../../i18n/home";
import { circuit, duration } from "../../i18n/race";
import type { Check, CheckTone } from "../../ui/home/Card";
import { Button } from "../../ui/kit";
import { raceMinutes } from "../calendar/rows";

/** Desde cuánto se pide tener un plan. */
const longRace = 60;

/**
 * El plan aceptado para este circuito. Sin abrir, el anfitrión niega la lectura:
 * entonces se abre, como al entrar en Estrategia.
 */
function usePlan(track: string | undefined) {
  const { client } = useHost();
  const { core } = useRace();
  const settings = useSettings();
  const open =
    !!track &&
    !closed("strategy", core.access, settings.view?.general.analisisBeta);
  const { data, isError } = useQuery({
    queryKey: ["home", "strategy"],
    gcTime: Number.POSITIVE_INFINITY,
    enabled: !!client && open,
    staleTime: 0,
    queryFn: async () => {
      if (!client) return null;
      const reply = await client
        .request({ method: "strategy.view" })
        .catch((error: unknown) => {
          if (error instanceof HostFailure && error.detail.kind === "denied")
            return client.request({ method: "strategy.open" });
          throw error;
        });
      return reply.method === "strategy.view" ||
        reply.method === "strategy.open"
        ? reply.value.events
        : null;
    },
  });
  useRefreshFailed(isError && !!data);
  if (!open || !track || !data) return undefined;
  const name = circuit(track).name.toLowerCase();
  const here = data.filter((item) => item.track.toLowerCase().includes(name));
  return here.some((item) => item.acceptedPlan === "accepted")
    ? "accepted"
    : here.some((item) => item.acceptedPlan === "stale")
      ? "stale"
      : "none";
}
function button(label: string, run: () => void, name: string, primary = false) {
  return (
    <Button
      size="sm"
      variant={primary ? "primary" : "neutral"}
      aria-label={`${label}: ${name}`}
      onClick={run}
    >
      {label}
    </Button>
  );
}
function check(
  id: string,
  tone: CheckTone,
  title: string,
  detail: string,
  action?: Check["action"],
  icon: GlyphName = tone === "ok"
    ? "check"
    : tone === "bad"
      ? "triangle-alert"
      : "circle",
): Check {
  return { id, tone, icon, title, detail, action };
}
function useOverlays(home?: HomeView) {
  const race = useRace();
  const navigate = useUi((state) => state.navigate);
  const open = () => navigate("studio");
  const count = home?.layout.widgets.length;
  if (count)
    return check("overlays", "ok", t.check.overlays, t.check.placed(count));
  if (!home) return undefined;
  const first = !race.next && !race.profile;
  return check(
    "overlays",
    "todo",
    t.check.overlays,
    home.layout.state === "protected"
      ? t.check.unread
      : first
        ? t.check.overlaysFirst
        : t.check.none,
    button(
      first ? t.actions.pickOverlays : t.actions.place,
      open,
      t.check.overlays,
    ),
  );
}
function usePrograms(home?: HomeView): Check | undefined {
  const { launcher, profile, block, next } = useRace();
  const newProfile = useNewProfile();
  const title = t.check.programs;
  if (!launcher) return block && check("programs", "bad", title, block.reason);
  if (!profile)
    return check(
      "profile",
      "todo",
      t.check.profile,
      t.check.profileDetail,
      next
        ? undefined
        : button(
            t.actions.newProfile,
            () => void newProfile(),
            t.check.profile,
            true,
          ),
    );
  const missing = profile.apps
    .flatMap((id) => launcher.apps.find((app) => app.id === id) ?? [])
    .find((app) => !app.available);
  if (launcher.scanning)
    return check("programs", "todo", title, commandsText.scanning);
  if (missing)
    return check("programs", "bad", title, t.check.missing(missing.name));
  if (block?.fix === "launcher")
    return check("programs", "bad", title, block.reason);
  const count = profile.apps.length;
  return check(
    "programs",
    "ok",
    title,
    home?.sim.connected ? t.check.opened(count) : t.check.onPc(count),
  );
}
/** «Antes de salir»: programas, overlays, estrategia y aviso, con su botón. */
export function useBefore(home?: HomeView): Check[] {
  const { next, now, channels } = useRace();
  const navigate = useUi((state) => state.navigate);
  const openRace = useUi((state) => state.openRace);
  const programs = usePrograms(home);
  const overlays = useOverlays(home);
  const plan = usePlan(next?.series.track);
  const { leadMinutes: lead } = useRace();
  const items = [programs, overlays].filter((item) => item !== undefined);
  if (!next) return items;
  const long = raceMinutes(next.series);
  const strategy = () => navigate("strategy");
  if (plan === "accepted")
    items.push(check("plan", "ok", t.check.strategy, t.check.planned));
  else if (plan === "stale")
    items.push(
      check(
        "plan",
        "todo",
        t.check.strategy,
        t.check.stale,
        button(t.actions.review, strategy, t.check.strategy),
      ),
    );
  else if (plan && long >= longRace)
    items.push(
      check(
        "plan",
        "todo",
        t.check.strategy,
        t.check.unplanned(duration(long)),
        button(t.actions.prepare, strategy, t.check.strategy),
      ),
    );
  else if (plan)
    items.push(
      check(
        "plan",
        "todo",
        t.check.strategy,
        t.check.short,
        undefined,
        "minus",
      ),
    );
  if (next.at > now && channels)
    items.push(
      next.alertTime
        ? check("alert", "ok", t.check.notice, t.check.notified(lead))
        : check(
            "alert",
            "todo",
            t.check.notice,
            t.check.unnotified,
            button(
              t.actions.remind,
              () => openRace(next.series.id, next.at),
              t.check.notice,
            ),
          ),
    );
  return items;
}
/** En pista no hay nada que preparar: solo lo que no está pasando. */
export function useDuring(home?: HomeView): Check[] {
  const settings = useSettings();
  const navigate = useUi((state) => state.navigate);
  const { core } = useRace();
  const overlays = useOverlays(home);
  const general = settings.view?.general;
  const items = overlays ? [overlays] : [];
  if (general && !closed("analysis", core.access, general.analisisBeta))
    items.push(
      general.grabacion
        ? check("laps", "ok", t.check.laps, t.check.recording)
        : check(
            "laps",
            "todo",
            t.check.laps,
            t.check.notRecording,
            button(t.actions.change, () => navigate("settings"), t.check.laps),
          ),
    );
  return items;
}
const look: Record<LaunchStep["state"], [CheckTone, GlyphName]> = {
  "not-selected": ["todo", "minus"],
  pending: ["todo", "circle"],
  waiting: ["todo", "circle"],
  launching: ["now", "circle-dot"],
  ready: ["ok", "check"],
  failed: ["bad", "triangle-alert"],
  cancelled: ["todo", "minus"],
  "not-run": ["todo", "circle"],
};
/** Al lanzar, la misma lista cuenta los pasos reales, con sus fallos. */
export function stepChecks(steps: LaunchStep[], asked?: string): Check[] {
  return steps.map((step) => {
    const asking = step.name === asked && step.state !== "failed";
    const [tone, icon] = asking
      ? (["now", "circle-help"] as const)
      : look[step.state];
    return {
      id: step.key,
      tone,
      icon,
      title: step.name,
      detail: t.steps[asking ? "asking" : step.state],
    };
  });
}
