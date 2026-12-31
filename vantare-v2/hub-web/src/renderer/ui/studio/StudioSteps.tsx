import { Tabs } from "@base-ui/react/tabs";
import { useId } from "react";
import type { OverlayInstance } from "../../../contract/generated/studio";
import { useKept } from "../../app/kept";
import { Icon } from "../../assets/icons/Icon";
import { studioText as t } from "../../i18n/studio";
import { useStudio } from "../../screens/studio/state";
import { Spinner } from "../Data";
import { Tooltip } from "../Layers";
import { AppearanceStep } from "./AppearanceStep";
import { ContentStep } from "./ContentStep";
import { TrackStep } from "./TrackStep";
import "./studio-steps.css";
import { SlidingMark } from "../SlidingMark";
export function StudioSteps({
  item,
  readOnly = false,
}: {
  item: OverlayInstance;
  readOnly?: boolean;
}) {
  return <Steps key={item.id} item={item} readOnly={readOnly} />;
}
function Steps({
  item,
  readOnly,
}: {
  item: OverlayInstance;
  readOnly: boolean;
}) {
  const state = useStudio();
  const hint = useId();
  const hasAppearance = !!item.settings && "designSystem" in item.settings;
  const [kept, setStep] = useKept(
    "studio.step",
    hasAppearance ? "appearance" : "track",
  );
  const step =
    (kept === "appearance" && !hasAppearance) ||
    (kept === "content" && !item.settings)
      ? "track"
      : kept;
  if (state.view?.state !== "ready" && !readOnly)
    return <p>{t.appearanceUnavailable}</p>;
  const disabled = readOnly || item.locked || state.view?.plan === "unverified";
  return (
    <Tabs.Root
      className="v-studio-steps"
      value={step}
      onValueChange={(value) => {
        if (
          !readOnly &&
          (value === "track" ||
            (value === "appearance" && hasAppearance) ||
            (value === "content" && item.settings))
        )
          setStep(String(value));
      }}
    >
      <div className="v-studio-steps-header">
        <Tabs.List
          className="v-track"
          aria-label={t.inspectorTabs}
          activateOnFocus
        >
          <Tooltip
            id={hasAppearance ? undefined : `${hint}-appearance`}
            label={hasAppearance ? t.appearance : t.soonTooltip}
          >
            <Tabs.Tab
              value="appearance"
              aria-describedby={
                hasAppearance ? undefined : `${hint}-appearance`
              }
              aria-disabled={readOnly || !hasAppearance || undefined}
            >
              {t.appearance}
            </Tabs.Tab>
          </Tooltip>
          <Tabs.Tab value="track" aria-disabled={readOnly || undefined}>
            {t.track}
          </Tabs.Tab>
          <Tooltip
            id={item.settings ? undefined : `${hint}-content`}
            label={item.settings ? t.content : t.contentSoonHelp}
          >
            <Tabs.Tab
              value="content"
              aria-describedby={item.settings ? undefined : `${hint}-content`}
              aria-disabled={readOnly || !item.settings || undefined}
            >
              {t.content}
              {!item.settings && (
                <small aria-hidden="true">{t.contentSoonBadge}</small>
              )}
            </Tabs.Tab>
          </Tooltip>
          <SlidingMark />
        </Tabs.List>
        <div
          role="status"
          className="v-step-save"
          data-failed={!readOnly && !!state.failure}
          data-quiet={
            !readOnly && !state.pending && !state.failure && !disabled
          }
        >
          {readOnly ? (
            t.readOnly
          ) : state.pending ? (
            <>
              <Spinner label={t.saving} />
              {t.saving}
            </>
          ) : state.failure ? (
            <>
              <Icon name="alert" />
              {t.notSaved}
            </>
          ) : disabled ? (
            state.view?.plan === "unverified" ? (
              t.verifyWidget
            ) : (
              t.lockedWidget
            )
          ) : (
            t.autoSaved
          )}
        </div>
      </div>
      {readOnly ? (
        <p className="v-studio-readonly-note">{t.appearanceUnavailable}</p>
      ) : (
        <>
          <Tabs.Panel value="appearance">
            <AppearanceStep item={item} />
          </Tabs.Panel>
          <Tabs.Panel value="track">
            <TrackStep item={item} />
          </Tabs.Panel>
          <Tabs.Panel value="content">
            <ContentStep item={item} />
          </Tabs.Panel>
        </>
      )}
    </Tabs.Root>
  );
}
