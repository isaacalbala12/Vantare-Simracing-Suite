import type { HomeView } from "../../../contract/generated/contract";
import { useNewProfile } from "../../app/new-profile";
import { useRace } from "../../app/Race";
import { useUi } from "../../app/UiState";
import { Glyph } from "../../assets/icons/Glyph";
import { homeText as t } from "../../i18n/home";
import { circuit, countdown, raceText } from "../../i18n/race";
import { clock } from "../../ui/calendarDate";
import { Hero, HeroNote, Hours, Joined, Pair } from "../../ui/home/Hero";
import { timeline } from "../../ui/home/timeline";
import { Button, MenuButton, type MenuEntry } from "../../ui/kit";
import {
  type HomeMoment,
  raceDetail,
  raceEyebrow,
  sortAnswers,
  whenText,
} from "./view";

/** Lanzar con el perfil a la vista; si no se puede, el botón lleva a arreglarlo. */
function LaunchButton() {
  const race = useRace();
  const navigate = useUi((state) => state.navigate);
  const newProfile = useNewProfile();
  const { block, profile, launcher } = race;
  if (block?.fix) {
    const { fix } = block;
    return (
      <Button
        variant="strong"
        size="lg"
        onClick={() => {
          if (fix === "new") void newProfile();
          else if (fix === "launcher" && profile) race.openProfile(profile.id);
          else navigate(fix);
        }}
      >
        {t.actions.fix[fix]}
      </Button>
    );
  }
  const appName = (id: string) =>
    launcher?.apps.find((app) => app.id === id)?.name ?? id;
  const profiles: MenuEntry[] = [
    ...(launcher?.profiles ?? []).map((item) => ({
      id: item.id,
      label: item.name,
      detail: item.apps.map(appName).join(", "),
      icon: "play" as const,
      checked: item.id === profile?.id,
      onSelect: () => race.pickProfile(item.id),
    })),
    { id: "line", separator: true },
    {
      id: "edit",
      label: t.actions.editProfiles,
      icon: "pencil",
      onSelect: () => navigate("launcher"),
    },
  ];
  return (
    <Joined>
      <Button
        variant="primary"
        size="lg"
        disabled={!!block}
        title={block?.reason}
        onClick={race.start}
      >
        <Glyph name="play" size={16} />
        {t.actions.launch}{" "}
        {/* Ctrl L lanza siempre el favorito; con otro elegido, no se promete. */}
        {profile?.favorite && <kbd>{t.actions.launchKey}</kbd>}
      </Button>
      <MenuButton
        label={t.actions.otherProfile}
        variant="primary"
        size="lg"
        align="end"
        items={profiles}
      />
    </Joined>
  );
}
/** Con el juego ya abierto, lo que queda por hacer es colocar overlays. */
function OverlaysButton() {
  const navigate = useUi((state) => state.navigate);
  return (
    <Button size="lg" onClick={() => navigate("studio")}>
      <Glyph name="layers" size={16} />
      {t.actions.studio}
    </Button>
  );
}
function RaceLinks() {
  const race = useRace();
  const openRace = useUi((state) => state.openRace);
  const navigate = useUi((state) => state.navigate);
  const { next, coming, now, utc } = race;
  if (!next) return null;
  return (
    <>
      <Button
        size="sm"
        variant="ghost"
        onClick={() => openRace(next.series.id, next.at)}
      >
        {t.actions.details}
      </Button>
      <MenuButton
        label={t.actions.otherRace}
        size="sm"
        variant="ghost"
        items={[
          ...coming.map(
            ({ series, at }): MenuEntry => ({
              id: `${series.id}:${at}`,
              label: series.name,
              detail: circuit(series.track).name,
              icon: "flag",
              trailing: whenText(at, now, utc).replace(/^a las /u, ""),
              onSelect: () => race.choose(series.id, at),
            }),
          ),
          { id: "line", separator: true },
          {
            id: "all",
            label: t.actions.allStarts,
            icon: "calendar",
            onSelect: () => navigate("calendar"),
          },
        ]}
      >
        {t.actions.otherRace}
      </MenuButton>
    </>
  );
}
function LaunchHero() {
  const race = useRace();
  const navigate = useUi((state) => state.navigate);
  const { launch, next, now, utc } = race;
  if (launch.kind === "idle") return null;
  const total = launch.steps.length;
  const left = next ? next.at - now : undefined;
  const question = launch.kind === "question" ? launch.question : undefined;
  const answers = question ? sortAnswers(question.actions) : [];
  // Confiar en un perfil se decide viéndolo entero, en el Lanzador.
  const elsewhere =
    !!question &&
    (question.kind === "authorization" ||
      !answers.some((action) => race.canAnswer(action)));
  const [main, ...rest] = answers;
  return (
    <Hero
      color="blue"
      progress={total ? launch.ready / total : 0}
      icon="rocket"
      eyebrow={launch.profile || t.hero.profile}
      title={
        launch.current
          ? launch.kind === "failed"
            ? t.hero.missing(launch.current)
            : launch.current
          : raceText.mini[launch.kind]
      }
      detail={
        next ? `${next.series.name}, ${whenText(next.at, now, utc)}` : undefined
      }
      figure={total ? `${launch.ready}/${total}` : undefined}
      figureDetail={
        left !== undefined && left < 86_400_000
          ? t.hero.left(countdown(left))
          : t.hero.opened
      }
      figureLabel={`${launch.ready}/${total} ${t.hero.opened}`}
      footer={<NextHours />}
    >
      {launch.kind === "question" ? (
        elsewhere || !main ? (
          <Button
            variant="strong"
            size="lg"
            onClick={() => navigate("launcher")}
          >
            {question?.kind === "authorization"
              ? t.actions.review
              : t.actions.inLauncher}
          </Button>
        ) : (
          <>
            <Button
              variant="primary"
              size="lg"
              onClick={() => race.answer(main)}
            >
              {raceText.answers[main]}
            </Button>
            {rest.length > 0 && (
              <Pair>
                {rest.map((action) => (
                  <Button key={action} onClick={() => race.answer(action)}>
                    {raceText.answers[action]}
                  </Button>
                ))}
              </Pair>
            )}
          </>
        )
      ) : launch.kind === "failed" ? (
        <>
          <Button variant="primary" size="lg" onClick={race.retry}>
            <Glyph name="refresh-cw" size={16} />
            {t.actions.retry}
          </Button>
          <Pair>
            <Button onClick={race.dismiss}>{t.actions.dismiss}</Button>
            <Button onClick={() => navigate("launcher")}>
              {t.actions.fix.launcher}
            </Button>
          </Pair>
        </>
      ) : race.cancel ? (
        <Button
          size="lg"
          disabled={race.cancel.disabled}
          onClick={race.cancel.run}
        >
          <Glyph name="x" size={16} />
          {t.actions.cancel}
        </Button>
      ) : null}
    </Hero>
  );
}
function NextHours() {
  const race = useRace();
  const { next, now, utc } = race;
  if (!next) return null;
  const practice =
    next.series.sessions.find((item) => item.name === "practice")
      ?.durationMin ?? 0;
  return (
    <Hours
      value={timeline(
        next,
        now,
        practice,
        race.launch.kind === "idle" ? race.program?.at : undefined,
      )}
      format={(at) => clock(at, utc)}
      programmed={!!race.program?.on}
    />
  );
}
export function HomeHero({
  moment,
  home,
}: {
  moment: Exclude<HomeMoment, "loading" | "first">;
  home?: HomeView;
}) {
  const race = useRace();
  const { next, now, profile, program, launcher, utc } = race;
  if (moment === "track")
    return (
      <Hero
        color={next ? raceText.color(next.series) : "orange"}
        progress={1}
        track={home?.sim.track ?? undefined}
        icon="flag"
        eyebrow={t.hero.onTrack}
        title={home?.sim.track ?? "Le Mans Ultimate"}
      >
        <OverlaysButton />
      </Hero>
    );
  if (moment === "question" || moment === "failed" || moment === "opening")
    return <LaunchHero />;
  if (moment === "race" && next) {
    const left = next.at - now;
    return (
      <Hero
        color={raceText.color(next.series)}
        progress={1 - left / 3_600_000}
        track={next.series.track}
        icon="flag"
        eyebrow={raceEyebrow(next)}
        title={next.series.name}
        detail={raceDetail(next)}
        links={<RaceLinks />}
        figure={countdown(left)}
        figureDetail={t.hero.toTrack}
        figureLabel={`${raceText.remaining(left)} ${t.hero.toTrack}`}
        footer={<NextHours />}
      >
        {home?.sim.connected ? <OverlaysButton /> : <LaunchButton />}
        {program && !home?.sim.connected && (
          <Button
            aria-pressed={program.on}
            busy={program.busy}
            disabled={program.disabled}
            onClick={program.toggle}
          >
            <Glyph name={program.on ? "check" : "clock"} size={15} />
            {program.on
              ? t.actions.openingAt(clock(program.at, utc))
              : t.actions.openAt(clock(program.at, utc))}
          </Button>
        )}
      </Hero>
    );
  }
  // Sin carrera elegida: el perfil, que se puede lanzar igual.
  const apps = profile?.apps.map(
    (id) => launcher?.apps.find((app) => app.id === id)?.name ?? id,
  );
  return (
    <Hero
      color="blue"
      progress={0}
      icon="rocket"
      eyebrow={t.hero.profile}
      title={profile?.name ?? t.before.noProfile}
      detail={apps?.length ? apps.join(", ") : t.before.noProfileDetail}
    >
      {home?.sim.connected ? <OverlaysButton /> : <LaunchButton />}
      {profile && !race.block && !home?.sim.connected && (
        <HeroNote>{t.hero.openAll}</HeroNote>
      )}
    </Hero>
  );
}
