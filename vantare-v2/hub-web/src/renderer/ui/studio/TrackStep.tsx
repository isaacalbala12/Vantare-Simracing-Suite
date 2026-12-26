import { type ReactNode, useId } from "react";
import type {
  InstancePatch,
  OverlayInstance,
} from "../../../contract/generated/studio";
import { studioLimits } from "../../../contract/generated/studio";
import { Icon } from "../../assets/icons/Icon";
import { studioText as t } from "../../i18n/studio";
import { trackSessions, useTrack } from "../../screens/studio/track";
import { Button } from "../Button";
import { Select, Slider, Switch } from "../Forms";
import { AdditionalBehavior } from "./AdditionalWidgetFields";
import { FrequencyControls } from "./FrequencyControls";
import { SessionAlertBehavior } from "./SessionAlertFields";
import "./studio-track-step.css";

const labels = {
  practice: t.practiceShort,
  qualifying: t.qualifyingShort,
  race: t.raceShort,
};
type OffTrack = Extract<InstancePatch, { field: "offTrack" }>["value"];
const offTrackOptions: { value: OffTrack; label: string }[] = [
  { value: "inherit", label: t.inherit },
  { value: "alwaysVisible", label: t.always },
  { value: "hide", label: t.offHide },
];
export function TrackStep({ item }: { item: OverlayInstance }) {
  const model = useTrack(item);
  const visibleHelp = useId();
  if (!model.readable) return <p>{t.appearanceUnavailable}</p>;
  const { disabled, pending, saving } = model;
  return (
    <div className="v-studio-track-groups" data-pending={pending}>
      <Group
        title={t.visibilityGroup}
        active={saving === "visible" || saving === "opacity"}
      >
        <div className="v-studio-track-pair">
          <span>
            {t.visibleOnTrack}
            <small id={visibleHelp} className="v-sr-only">
              {t.visibleOnTrackHelp}
            </small>
          </span>
          <Switch
            hideLabel
            aria-describedby={visibleHelp}
            label={t.visibleOnTrack}
            checked={item.visible}
            disabled={disabled}
            pending={pending}
            onCheckedChange={(value) => void model.visibility(value)}
          />
        </div>
        <Slider
          label={t.opacity}
          formatValue={t.opacityValue}
          value={model.opacity}
          min={studioLimits.opacityMin}
          max={studioLimits.opacityMax}
          disabled={disabled}
          pending={pending}
          onChange={model.setOpacity}
          onValueCommitted={(value) =>
            void model.patch({ field: "opacity", value })
          }
        />
      </Group>
      <Group
        title={t.whenGroup}
        active={saving === "showIn" || saving === "offTrack"}
      >
        <fieldset className="v-studio-track-sessions" aria-label={t.showIn}>
          {trackSessions.map((key) => (
            <Button
              key={key}
              variant="ghost"
              size="sm"
              disabled={disabled}
              aria-disabled={pending || undefined}
              aria-pressed={item.showIn[key]}
              onClick={() => {
                if (!pending)
                  void model.patch({
                    field: "showIn",
                    value: { ...item.showIn, [key]: !item.showIn[key] },
                  });
              }}
            >
              {item.showIn[key] && <Icon name="check" />}
              {labels[key]}
            </Button>
          ))}
        </fieldset>
        <div className="v-studio-track-pair">
          <span>
            {t.offTrack}
            <small className="v-sr-only">{t.offTrackHelp}</small>
          </span>
          <Select
            hideLabel
            label={t.offTrack}
            value={item.offTrack}
            options={offTrackOptions}
            disabled={disabled}
            pending={pending}
            onChange={(value) => {
              const option = offTrackOptions.find(
                (option) => option.value === value,
              );
              if (option)
                void model.patch({ field: "offTrack", value: option.value });
            }}
          />
        </div>
      </Group>
      <FrequencyControls item={item} model={model} />
      <AdditionalBehavior item={item} />
      <SessionAlertBehavior item={item} />
    </div>
  );
}
function Group({
  title,
  active,
  children,
}: {
  title: string;
  active?: boolean;
  children: ReactNode;
}) {
  return (
    <section
      className="v-studio-track-group"
      aria-label={title}
      data-active={active}
    >
      <h3>{title}</h3>
      {children}
    </section>
  );
}
