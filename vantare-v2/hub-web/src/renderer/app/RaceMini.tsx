import { frameText } from "../i18n/frame";
import { raceText as text } from "../i18n/race";
import { clock } from "../ui/calendarDate";
import { MiniLaunch, MiniProgress } from "../ui/MiniRace";
import { useRace } from "./Race";
import { useUi } from "./UiState";

/** El botón de lanzar con su reloj, en el menú de todas las secciones. */
export function RaceMini({ collapsed }: { collapsed: boolean }) {
  const race = useRace();
  const section = useUi((state) => state.section);
  const navigate = useUi((state) => state.navigate);
  // En Inicio ya está en grande.
  if (section === "home" || race.core.live) return null;
  const { launch, next, profile } = race;
  const open = () => navigate("home");
  if (launch.kind !== "idle")
    return (
      <MiniProgress
        collapsed={collapsed}
        title={text.mini[launch.kind]}
        detail={launch.profile || (profile?.name ?? "")}
        ready={launch.ready}
        total={launch.steps.length}
        onOpen={open}
        openLabel={frameText.sections.home}
      />
    );
  if (!profile) return null;
  return (
    <MiniLaunch
      collapsed={collapsed}
      color={next ? text.color(next.series) : "blue"}
      progress={next ? 1 - (next.at - race.now) / 3_600_000 : 0}
      title={
        next
          ? `${clock(next.at, race.utc)} · ${text.within(next.at - race.now)}`
          : profile.name
      }
      detail={next ? next.series.name : text.favorite}
      launchLabel={text.launchProfile(profile.name)}
      disabledReason={race.block?.reason}
      onLaunch={race.start}
      onOpen={open}
    />
  );
}
