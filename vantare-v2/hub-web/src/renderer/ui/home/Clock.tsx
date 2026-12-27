import { useVisibleNow } from "../useVisibleNow";
import { raceClock } from "./countdown";
import "./home.css";

/** La cuenta atrás: se repinta ella sola cada segundo, no la pantalla. */
export function Countdown({
  at,
  raceAt,
  closesAt,
  utc,
}: {
  at: number;
  raceAt: number;
  closesAt: number;
  utc: boolean;
}) {
  const now = useVisibleNow(1000);
  const clock = raceClock(at, raceAt, closesAt, now, utc);
  return (
    <div className="h-home-clock">
      <span
        className="h-home-big"
        data-words={clock.words || undefined}
        data-hot={clock.hot || undefined}
        role="timer"
      >
        {clock.text}
      </span>
      <span className="h-home-cap">{clock.caption}</span>
    </div>
  );
}
