import type { HomeView } from "../../../contract/generated/contract";
import type { PhotoKey } from "../../../contract/photos-bridge";
import { useNewProfile } from "../../app/new-profile";
import { useRace } from "../../app/Race";
import { useUi } from "../../app/UiState";
import { Glyph } from "../../assets/icons/Glyph";
import { homeText as t } from "../../i18n/home";
import { circuit, countdown, duration, raceText } from "../../i18n/race";
import { clock } from "../../ui/calendarDate";
import { Joined } from "../../ui/home/Hero";
import { PhotoHero } from "../../ui/home/PhotoHero";
import { Button, MenuButton, type MenuEntry } from "../../ui/kit";
import { raceMinutes } from "../calendar/rows";
import { type HomeMoment, sortAnswers, whenText } from "./view";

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
/** El perfil que se va a abrir, para su foto. */
function profileKey(id: string | undefined): PhotoKey {
  return `perfil:${id ?? "ninguno"}`;
}
function LaunchHero() {
  const race = useRace();
  const navigate = useUi((state) => state.navigate);
  const { launch, next, profile, now, utc } = race;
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
    <PhotoHero
      para={next ? `serie:${next.series.id}` : profileKey(profile?.id)}
      nivel={next && raceText.level(next.series)}
      track={next?.series.track}
      title={
        launch.current
          ? launch.kind === "failed"
            ? t.hero.missing(launch.current)
            : launch.current
          : raceText.mini[launch.kind]
      }
      line={[
        launch.profile || t.hero.profile,
        total ? `${launch.ready}/${total} ${t.hero.opened}` : undefined,
        next ? `${next.series.name} ${whenText(next.at, now, utc)}` : undefined,
        left !== undefined && left < 86_400_000
          ? t.hero.left(countdown(left))
          : undefined,
      ]
        .filter(Boolean)
        .join(", ")}
      menu={[]}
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
            {rest.map((action) => (
              <Button
                key={action}
                size="lg"
                onClick={() => race.answer(action)}
              >
                {raceText.answers[action]}
              </Button>
            ))}
            <Button
              variant="primary"
              size="lg"
              onClick={() => race.answer(main)}
            >
              {raceText.answers[main]}
            </Button>
          </>
        )
      ) : launch.kind === "failed" ? (
        <>
          <Button size="lg" onClick={race.dismiss}>
            {t.actions.dismiss}
          </Button>
          <Button size="lg" onClick={() => navigate("launcher")}>
            {t.actions.fix.launcher}
          </Button>
          <Button variant="primary" size="lg" onClick={race.retry}>
            <Glyph name="refresh-cw" size={16} />
            {t.actions.retry}
          </Button>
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
    </PhotoHero>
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
  const openRace = useUi((state) => state.openRace);
  const navigate = useUi((state) => state.navigate);
  const { next, coming, now, profile, program, launcher, utc } = race;
  if (moment === "question" || moment === "failed" || moment === "opening")
    return <LaunchHero />;
  if (moment === "track")
    return (
      <PhotoHero
        para={next ? `serie:${next.series.id}` : profileKey(profile?.id)}
        nivel={next && raceText.level(next.series)}
        track={home?.sim.track ?? undefined}
        title={home?.sim.track ?? "Le Mans Ultimate"}
        line={t.hero.onTrack}
      >
        <OverlaysButton />
      </PhotoHero>
    );
  if (moment === "race" && next) {
    const others: MenuEntry[] = [
      {
        id: "details",
        label: t.actions.details,
        icon: "flag",
        onSelect: () => openRace(next.series.id, next.at),
      },
      {
        id: "other",
        heading: t.actions.otherRace,
        items: [
          ...coming.map(
            ({ series, at }): MenuEntry => ({
              id: `${series.id}:${at}`,
              label: series.name,
              detail: circuit(series.track).name,
              trailing: whenText(at, now, utc).replace(/^a las /u, ""),
              onSelect: () => race.choose(series.id, at),
            }),
          ),
          {
            id: "all",
            label: t.actions.allStarts,
            icon: "calendar",
            onSelect: () => navigate("calendar"),
          },
        ],
      },
    ];
    return (
      <PhotoHero
        para={`serie:${next.series.id}`}
        nivel={raceText.level(next.series)}
        track={next.series.track}
        title={t.hero.race(next.series.name, whenText(next.at, now, utc))}
        line={t.hero.line(
          circuit(next.series.track).name,
          duration(raceMinutes(next.series)),
          clock(next.raceAt, utc),
        )}
        menu={others}
      >
        {program && !home?.sim.connected && (
          <Button
            size="lg"
            aria-pressed={program.on}
            aria-label={(program.on ? t.actions.openingAt : t.actions.openAt)(
              clock(program.at, utc),
            )}
            busy={program.busy}
            disabled={program.disabled}
            onClick={program.toggle}
          >
            <Glyph name={program.on ? "check" : "clock"} size={16} />
            {t.actions.at(clock(program.at, utc))}
          </Button>
        )}
        {home?.sim.connected ? <OverlaysButton /> : <LaunchButton />}
      </PhotoHero>
    );
  }
  // Sin carrera elegida: el perfil, que se puede lanzar igual.
  const apps = profile?.apps.map(
    (id) => launcher?.apps.find((app) => app.id === id)?.name ?? id,
  );
  return (
    <PhotoHero
      para={profileKey(profile?.id)}
      title={profile?.name ?? t.before.noProfile}
      line={apps?.length ? apps.join(", ") : t.before.noProfileDetail}
      menuLabel={t.hero.moreProfile}
    >
      {home?.sim.connected ? <OverlaysButton /> : <LaunchButton />}
    </PhotoHero>
  );
}
