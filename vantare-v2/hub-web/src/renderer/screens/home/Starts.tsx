import { useRace } from "../../app/Race";
import { pickRows, type StartGroup } from "../../app/race-model";
import { useUi } from "../../app/UiState";
import { and, homeText as t } from "../../i18n/home";
import { circuit, duration, raceText } from "../../i18n/race";
import { civilDay, clock } from "../../ui/calendarDate";
import { dayWord } from "../../ui/home/countdown";
import { focusActions } from "../../ui/home/Hero";
import {
  Column,
  HoursButton,
  InfoRow,
  Lower,
  StartRow,
} from "../../ui/home/Lists";
import { useLeaving, useRows } from "../../ui/home/motion";
import { Button } from "../../ui/kit";
import { raceMinutes } from "../calendar/rows";
import { useReports } from "../testing/ReportsState";
import { useAttention, useSeek } from "./attention";
import type { HomeMoment } from "./view";

/** Lo que te espera en el Hub; nada de lo que ya dice «Antes de salir». */
function usePending() {
  const { profile } = useRace();
  const attention = useAttention().filter(
    (item) => !profile || item.missingIn !== profile.id,
  );
  const seek = useSeek();
  const { participation, access } = useReports();
  const navigate = useUi((state) => state.navigate);
  const items = attention.flatMap((item) => {
    if (!item.action) return [];
    const action = item.app
      ? seek(item.app, t.actions.seek, item.action.run)
      : item.action;
    return [{ ...item, action }];
  });
  const pending = access.tester
    ? participation.questionnaires.find((item) => item.score === null)
    : undefined;
  return [
    ...items,
    ...(pending
      ? [
          {
            id: "questionnaire",
            icon: "clipboard-check" as const,
            needs: false,
            title: t.attention.questionnaire,
            detail: pending.title,
            action: {
              label: t.actions.answer,
              run: () => navigate("testing"),
            },
          },
        ]
      : []),
  ];
}
function StartLine({ group }: { group: StartGroup }) {
  const race = useRace();
  const openRace = useUi((state) => state.openRace);
  const { next, now, utc } = race;
  const { series, times } = group;
  const [first, ...later] = times;
  const day = dayWord(first, now, utc);
  const hours = later.map((at) => clock(at, utc));
  const same = !!next && series.id === next.series.id;
  const name = circuit(series.track).name;
  const when = `${day ? day.toLowerCase() : "hoy"} a las ${clock(first, utc)}`;
  const choose = (at: number) => {
    race.choose(series.id, at);
    focusActions();
  };
  return (
    <StartRow
      id={`${series.id}:${group.day}`}
      time={clock(first, utc)}
      day={day || undefined}
      art={{
        para: `serie:${series.id}`,
        nivel: raceText.level(series),
        track: series.track,
      }}
      name={series.name}
      detail={
        later.length
          ? `${same ? t.lists.theSame : name},`
          : same
            ? t.lists.same
            : `${name}, ${duration(raceMinutes(series))}`
      }
      times={later.length ? t.lists.after(hours) : undefined}
      openLabel={t.actions.sheet}
      onOpen={() => openRace(series.id, first)}
      action={
        later.length ? (
          <HoursButton
            text={t.actions.choose}
            label={t.actions.chooseHours(series.name)}
            items={times.map((at) => ({
              id: `${at}`,
              label: clock(at, utc),
              onSelect: () => choose(at),
            }))}
          />
        ) : (
          <Button
            size="sm"
            variant="ghost"
            aria-label={t.actions.chooseStart(series.name, when)}
            onClick={() => choose(first)}
          >
            {t.actions.choose}
          </Button>
        )
      }
    />
  );
}
export function Starts({ moment }: { moment: HomeMoment }) {
  const race = useRace();
  // Lo resuelto se desvanece antes de que lo demás haga sitio.
  const pending = useLeaving(usePending());
  const base = useRows();
  const { calendar, upcoming, following, next, utc, profile, launcher } = race;
  const live = moment === "live";
  const ok = calendar.allowed && !calendar.failed && !calendar.missing;
  // Sin carrera arriba queda sitio para dos filas más.
  const count = base + (!next && !live && moment !== "ready" ? 2 : 0);
  const aside = !!pending.length && !live;
  const groups = ok
    ? pickRows(upcoming, following, aside ? count : count * 2, (at) =>
        civilDay(at, 0, utc),
      )
    : [];
  const line = (group: StartGroup) => (
    <StartLine key={`${group.series.id}:${group.day}`} group={group} />
  );
  const message = !calendar.allowed
    ? t.empty.noAccess
    : calendar.failed
      ? t.empty.failed
      : race.offline
        ? t.empty.offline
        : calendar.missing
          ? t.empty.missing
          : t.empty.none;
  const why = (
    <>
      <p>{message}</p>
      {calendar.failed && (
        <Button size="sm" onClick={calendar.reload}>
          {t.actions.tryAgain}
        </Button>
      )}
    </>
  );
  const title = live
    ? t.lists.live
    : !next
      ? t.lists.now
      : groups[0] && groups[0].times[0] < next.at
        ? t.lists.other
        : t.lists.next;
  const first = groups.length ? (
    <Column
      title={title}
      tag={race.offline ? t.lists.saved : undefined}
      rows={groups.slice(0, count).map(line)}
    />
  ) : (
    <Column
      title={t.lists.profiles}
      rows={(launcher?.profiles ?? []).slice(0, count).map((item) => {
        const chosen = item.id === profile?.id;
        return (
          <InfoRow
            key={item.id}
            id={`profile:${item.id}`}
            icon={chosen ? "check" : "rocket"}
            title={item.name}
            detail={and(
              item.apps.map(
                (id) => launcher?.apps.find((app) => app.id === id)?.name ?? id,
              ),
            )}
            action={
              <Button
                size="sm"
                variant="ghost"
                disabled={chosen}
                aria-label={
                  chosen ? undefined : t.actions.chooseProfile(item.name)
                }
                onClick={() => {
                  race.pickProfile(item.id);
                  focusActions();
                }}
              >
                {chosen ? t.actions.chosen : t.actions.choose}
              </Button>
            }
          />
        );
      })}
    />
  );
  const later = groups.slice(count);
  const second = aside ? (
    <Column
      title={t.lists.pending}
      rows={pending.slice(0, count).map((item) => (
        <InfoRow
          key={item.id}
          id={item.id}
          leaving={item.leaving}
          icon={item.icon}
          need={item.needs}
          title={item.title}
          detail={item.detail}
          action={
            <Button
              size="sm"
              busy={"busy" in item.action && item.action.busy}
              aria-label={`${item.action.label}: ${item.title}`}
              onClick={item.action.run}
            >
              {item.action.label}
            </Button>
          }
        />
      ))}
    />
  ) : !groups.length ? (
    <Column title={t.lists.upcoming} rows={[]} empty={why} />
  ) : later.length ? (
    <Column title={t.lists.later} rows={later.map(line)} />
  ) : null;
  return (
    <Lower>
      {first}
      {second}
    </Lower>
  );
}
