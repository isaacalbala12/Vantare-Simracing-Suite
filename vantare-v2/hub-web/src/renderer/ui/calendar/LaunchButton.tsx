import { useId } from "react";
import { useRace } from "../../app/Race";
import { Glyph } from "../../assets/icons/Glyph";
import { calendarText } from "../../i18n/calendar";
import { calendarHubText as text } from "../../i18n/calendarHub";
import { Button } from "../Button";

/** Abre ya el perfil de carrera; si no se puede, dice por qué. */
export function LaunchButton({
  size,
  shortcut = false,
}: {
  size?: "sm";
  shortcut?: boolean;
}) {
  const race = useRace();
  const hint = useId();
  return (
    <>
      <Button
        variant="primary"
        size={size}
        disabled={!!race.block}
        title={race.block?.reason}
        aria-describedby={race.block ? hint : undefined}
        onClick={race.start}
      >
        <Glyph name="play" size={15} />
        {race.profile
          ? text.panel.racingProfile(race.profile.name)
          : text.panel.racing}
        {shortcut && race.profile?.favorite && (
          <kbd>{calendarText.launchShortcut}</kbd>
        )}
      </Button>
      {race.block && (
        <span className="v-sr-only" id={hint}>
          {race.block.reason}
        </span>
      )}
    </>
  );
}
