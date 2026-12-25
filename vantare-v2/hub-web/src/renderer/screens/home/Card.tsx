import type { HomeView } from "../../../contract/generated/contract";
import type { HomeMark } from "../../../contract/generated/home";
import { useNewProfile } from "../../app/new-profile";
import { useRace } from "../../app/Race";
import { useUi } from "../../app/UiState";
import { Glyph } from "../../assets/icons/Glyph";
import { and, homeText as t } from "../../i18n/home";
import { circuit, duration, raceText } from "../../i18n/race";
import { classNames } from "../../ui/calendar/format";
import { clock } from "../../ui/calendarDate";
import {
  Checklist,
  Phrase,
  type Point,
  RaceCard,
  type Span,
  Timeline,
} from "../../ui/home/Card";
import { CircuitPanel, useArt } from "../../ui/home/Circuit";
import { Countdown } from "../../ui/home/Clock";
import { dayWord } from "../../ui/home/countdown";
import { Actions, focusActions, Joined, TitleRow } from "../../ui/home/Hero";
import { Button, MenuButton, type MenuEntry } from "../../ui/kit";
import { raceMinutes } from "../calendar/rows";
import { useSeek } from "./attention";
import { stepChecks, useBefore, useDuring } from "./checks";
import { circuitFacts } from "./marks";
import { type HomeMoment, sortAnswers } from "./view";

const minute = 60_000;
const game = "Le Mans Ultimate";

/** Lanzar con el perfil a la vista; si no se puede, el botón lleva a arreglarlo. */
function LaunchButtons() {
  const race = useRace();
  const navigate = useUi((state) => state.navigate);
  const newProfile = useNewProfile();
  const seek = useSeek();
  const { block, profile, launcher } = race;
  const appName = (id: string) =>
    launcher?.apps.find((app) => app.id === id)?.name ?? id;
  const profiles: MenuEntry[] = [
    ...(launcher?.profiles ?? []).map((item) => ({
      id: item.id,
      label: item.name,
      detail: and(item.apps.map(appName)),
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
  const missing = profile?.apps
    .flatMap((id) => launcher?.apps.find((app) => app.id === id) ?? [])
    .find((app) => !app.available);
  const fix = block?.fix;
  const open = () => profile && race.openProfile(profile.id);
  const found =
    missing && fix === "launcher" && !launcher?.scanning
      ? seek(missing.id, t.actions.find(missing.name), open)
      : undefined;
  const main = found ? (
    <Button variant="primary" size="lg" busy={found.busy} onClick={found.run}>
      {found.seeking && <Glyph name="search" size={16} />}
      {found.label}
    </Button>
  ) : fix ? (
    <Button
      variant="primary"
      size="lg"
      onClick={() => {
        if (fix === "new") void newProfile();
        else if (fix === "launcher" && profile) open();
        else navigate(fix);
      }}
    >
      {t.actions.fix[fix]}
    </Button>
  ) : (
    <Button
      variant="primary"
      size="lg"
      disabled={!!block}
      title={block?.reason}
      aria-keyshortcuts={profile?.favorite ? "Control+L" : undefined}
      onClick={race.start}
    >
      <Glyph name="play" size={16} />
      {t.actions.launch(profile?.name ?? "")}
      {/* Ctrl L lanza siempre el favorito; con otro elegido, no se promete. */}
      {profile?.favorite && <kbd>{t.actions.launchKey}</kbd>}
    </Button>
  );
  if (fix === "new" || !launcher?.profiles.length) return main;
  return (
    <Joined>
      {main}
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
function CardActions({
  moment,
  home,
}: {
  moment: HomeMoment;
  home?: HomeView;
}) {
  const race = useRace();
  const navigate = useUi((state) => state.navigate);
  const { launch, program, launcher, profile, utc } = race;
  const question = launch.kind === "question" ? launch.question : undefined;
  if (moment === "first") return null;
  if (question) {
    const answers = sortAnswers(question.actions);
    // Confiar en un perfil se decide viéndolo entero, en el Lanzador.
    const elsewhere =
      question.kind === "authorization" ||
      !answers.some((action) => race.canAnswer(action));
    const [main, ...rest] = answers;
    return (
      <Actions>
        {elsewhere || !main ? (
          <Button
            variant="primary"
            size="lg"
            onClick={() => navigate("launcher")}
          >
            {question.kind === "authorization"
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
              {t.answers[main]}
            </Button>
            {rest.map((action) => (
              <Button key={action} onClick={() => race.answer(action)}>
                {t.answers[action]}
              </Button>
            ))}
          </>
        )}
      </Actions>
    );
  }
  if (launch.kind === "failed")
    return (
      <Actions>
        <Button variant="primary" size="lg" onClick={race.retry}>
          <Glyph name="refresh-cw" size={16} />
          {t.actions.retry(launch.current ?? "")}
        </Button>
        <Button onClick={race.dismiss}>{t.actions.dismiss}</Button>
        <Button
          onClick={() =>
            profile ? race.openProfile(profile.id) : navigate("launcher")
          }
        >
          {t.actions.reviewProfile}
        </Button>
      </Actions>
    );
  if (launch.kind === "opening")
    return (
      <Actions>
        {race.cancel && (
          <Button
            size="lg"
            disabled={race.cancel.disabled}
            onClick={race.cancel.run}
          >
            <Glyph name="x" size={16} />
            {t.actions.cancel}
          </Button>
        )}
      </Actions>
    );
  const running = !!home?.sim.connected || race.core.live;
  const missing = profile?.apps.some(
    (id) => launcher?.apps.find((app) => app.id === id)?.available === false,
  );
  return (
    <Actions>
      {running ? (
        <Button size="lg" onClick={() => navigate("studio")}>
          <Glyph name="layers" size={16} />
          {t.actions.studio}
        </Button>
      ) : (
        <>
          <LaunchButtons />
          {program && profile && !missing && (
            <Button
              busy={program.busy}
              disabled={program.disabled}
              onClick={program.toggle}
            >
              <Glyph name={program.on ? "x" : "clock"} size={16} />
              {program.on
                ? t.actions.noOpen
                : t.actions.openAt(clock(program.at, utc))}
            </Button>
          )}
        </>
      )}
    </Actions>
  );
}
/** Las otras salidas, sin salir de Inicio. */
function useRaceMenu(): MenuEntry[] {
  const race = useRace();
  const openRace = useUi((state) => state.openRace);
  const navigate = useUi((state) => state.navigate);
  const { next, upcoming, following, now, utc } = race;
  if (!next) return [];
  const mine = upcoming.filter((item) => following.includes(item.series.id));
  const list = (mine.length ? mine : [...upcoming]).sort((a, b) => a.at - b.at);
  return [
    ...list.slice(0, 5).map(({ series, at }): MenuEntry => {
      const day = dayWord(at, now, utc);
      const time = clock(at, utc);
      return {
        id: `${series.id}:${at}`,
        label: series.name,
        detail:
          series.id === next.series.id
            ? t.lists.same
            : `${circuit(series.track).name}, ${duration(raceMinutes(series))}`,
        trailing: day ? `${day} ${time}` : time,
        onSelect: () => {
          race.choose(series.id, at);
          focusActions();
        },
      };
    }),
    { id: "line", separator: true },
    {
      id: "sheet",
      label: t.actions.details(next.series.name),
      icon: "flag",
      onSelect: () => openRace(next.series.id, next.at),
    },
    {
      id: "all",
      label: t.actions.allStarts,
      icon: "calendar",
      onSelect: () => navigate("calendar"),
    },
  ];
}
function timelineParts(
  race: ReturnType<typeof useRace>,
): ({ point: Point } | { span: Span })[] {
  const { next, now, utc, program } = race;
  if (!next) return [];
  const { at, raceAt, endAt, series } = next;
  const tomorrow = dayWord(at, now, utc) === t.clock.tomorrow;
  const point = (id: string, time: number, label: string, past = false) => ({
    point: { id, time: clock(time, utc), label, past },
  });
  return [
    ...(program?.on
      ? [
          point("opens", program.at, t.timeline.opens),
          { span: { id: "opening" } },
        ]
      : []),
    point(
      "enter",
      at,
      tomorrow ? t.timeline.enterTomorrow : t.timeline.enter,
      at <= now,
    ),
    {
      span: {
        id: "lead",
        length: duration((raceAt - at) / minute),
        label: t.timeline.lead,
        now: at <= now && now < raceAt,
      },
    },
    point("start", raceAt, t.timeline.start),
    {
      span: {
        id: "race",
        length: duration(raceMinutes(series)),
        label: t.timeline.race,
      },
    },
    point("end", endAt, t.timeline.end),
  ];
}
export function HomeCard({
  moment,
  home,
  marks = [],
}: {
  moment: Exclude<HomeMoment, "loading">;
  home?: HomeView;
  marks?: readonly HomeMark[];
}) {
  const race = useRace();
  const { next, launch, profile, block, now, utc } = race;
  const before = useBefore(home);
  const during = useDuring(home);
  const menu = useRaceMenu();
  const live = moment === "live";
  const track = live ? (home?.sim.track ?? undefined) : next?.series.track;
  const art = {
    para: next
      ? (`serie:${next.series.id}` as const)
      : ("perfil:ninguno" as const),
    nivel: next && raceText.level(next.series),
    track,
  };
  const kind = useArt(art);
  // Con la carrera a la vista van su nombre, la cuenta y la tira.
  const shown = live ? undefined : next;
  const practice =
    (shown?.series.sessions.find((s) => s.name === "practice")?.durationMin ??
      3) * minute;
  const steps = launch.kind !== "idle" ? launch.steps : [];
  const list = live
    ? { title: t.check.during, items: during }
    : launch.kind !== "idle" && steps.length
      ? {
          title:
            launch.kind === "failed"
              ? launch.profile || t.check.programs
              : t.phrase.opening(launch.profile),
          items: stepChecks(
            steps,
            launch.kind === "question" &&
              launch.question.kind === "alreadyRunning"
              ? launch.current
              : undefined,
          ),
        }
      : { title: t.check.before, items: before };
  const phrase = live
    ? {
        title: track ?? game,
        detail: next
          ? t.cap.after(next.series.name, clock(next.at, utc))
          : t.cap.track,
      }
    : launch.kind !== "idle"
      ? { title: t.phrase.opening(launch.profile || (profile?.name ?? "")) }
      : moment === "first"
        ? { title: t.phrase.first, detail: t.cap.first }
        : moment === "choose"
          ? { title: t.phrase.choose, detail: t.cap.choose }
          : block
            ? { title: t.phrase.waiting, detail: block.reason }
            : { title: t.phrase.ready, detail: t.cap.ready };
  return (
    <RaceCard
      short={moment === "ready"}
      head={
        shown && (
          <TitleRow
            name={shown.series.name}
            menu={
              launch.kind === "idle" ? (
                <MenuButton
                  label={t.actions.changeRace}
                  variant="ghost"
                  size="sm"
                  items={menu}
                >
                  {t.actions.changeRace}
                </MenuButton>
              ) : undefined
            }
            note={kind ? undefined : circuit(shown.series.track).name}
          />
        )
      }
      main={
        shown ? (
          <Countdown
            at={shown.at}
            raceAt={shown.raceAt}
            practiceEnd={shown.at + practice}
            utc={utc}
          />
        ) : (
          <Phrase {...phrase} />
        )
      }
      actions={<CardActions moment={moment} home={home} />}
      list={<Checklist title={list.title} items={list.items} />}
      timeline={
        shown ? <Timeline parts={timelineParts({ ...race, now })} /> : undefined
      }
      side={
        kind && (next || live) ? (
          <CircuitPanel
            art={art}
            kind={kind}
            named={!live}
            facts={circuitFacts(
              marks,
              track,
              next ? classNames(next.series) : [],
              now,
              utc,
            )}
          />
        ) : undefined
      }
    />
  );
}
