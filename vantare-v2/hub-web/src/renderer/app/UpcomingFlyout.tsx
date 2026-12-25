import { frameText } from "../i18n/frame";
import { circuit, raceText } from "../i18n/race";
import { civilDay, clock, datePart } from "../ui/calendarDate";
import { FloatingPanel } from "../ui/kit/Floating";
import { Foto } from "../ui/kit/Foto";
import { useRace } from "./Race";
import { useUi } from "./UiState";

const decorative = "";

/** Lo que sale después, sin salir de donde estás. */
export function UpcomingFlyout({
  open,
  onClose,
}: {
  open: boolean;
  onClose: () => void;
}) {
  const race = useRace();
  const navigate = useUi((state) => state.navigate);
  const { next, now, utc } = race;
  const starts = [...(next ? [next] : []), ...race.coming].slice(0, 5);
  const when = (at: number) => {
    const day = civilDay(at, 0, utc);
    const lead =
      day === civilDay(now, 0, utc)
        ? frameText.today
        : `${datePart(at, "weekday", utc)} ${datePart(at, "day", utc)}`;
    return `${lead} ${clock(at, utc)}`;
  };
  return (
    <FloatingPanel
      open={open}
      onClose={onClose}
      trigger="upcoming"
      title={frameText.upcoming}
      count={starts.length}
      footer={{ label: frameText.seeCalendar, run: () => navigate("calendar") }}
    >
      {starts.length ? (
        starts.map(({ series, at }) => (
          <button
            key={`${series.id}:${at}`}
            type="button"
            className="v-flyout-row"
            onClick={() => {
              race.choose(series.id, at);
              navigate("home");
              onClose();
            }}
          >
            <span className="v-flyout-thumb">
              <Foto
                para={`serie:${series.id}`}
                ancho={40}
                alto={40}
                alt={decorative}
                nivel={raceText.level(series)}
                circuito={series.track}
              />
            </span>
            <span className="v-flyout-text">
              <b>{series.name}</b>{" "}
              <small>{`${when(at)}, ${circuit(series.track).name}`}</small>
            </span>
          </button>
        ))
      ) : (
        <p className="v-flyout-none">{frameText.nothingUpcoming}</p>
      )}
    </FloatingPanel>
  );
}
