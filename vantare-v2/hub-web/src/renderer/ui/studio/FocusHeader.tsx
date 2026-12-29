import type {
  OverlayInstance,
  StudioView,
} from "../../../contract/generated/contract";
import { Icon } from "../../assets/icons/Icon";
import { acc } from "../../i18n/acc.es";
import { studioText as t } from "../../i18n/studio";
import { AccNote } from "../AccNote";
import { Button } from "../Button";
import { CanvasViewSwitch } from "./CanvasViewSwitch";
import { DisabledHint } from "./DisabledHint";
import { MoreMenu } from "./MoreMenu";
import { WidgetThumb, widgetName } from "./Widgets";

export function FocusHeader({
  item,
  view,
  pending,
  onTrack,
  onRemove,
  readOnly = false,
}: {
  item?: OverlayInstance;
  view: StudioView;
  pending: boolean;
  onTrack: () => void;
  onRemove: () => void;
  readOnly?: boolean;
}) {
  const unavailable =
    !view.showing &&
    (view.state !== "ready" ||
      view.plan === "unverified" ||
      !view.instances.length);
  return (
    <header className="v-focus-header">
      <div className="v-focus-heading">
        <h1>
          {item ? (
            <>
              <WidgetThumb kind={item.kind} icon />
              {widgetName(item, view)}
            </>
          ) : view.state === "ready" ? (
            t.emptyTitle
          ) : (
            t.title
          )}
        </h1>
        {item && <p>{t.stageSize(item.size.width, item.size.height)}</p>}
        {item?.kind.startsWith("car-damage") && <AccNote text={acc.noDamage} />}
        {item?.kind === "fuel-strategy" && <AccNote text={acc.noFuel} />}
      </div>
      <div className="v-focus-actions">
        <CanvasViewSwitch />
        {item && (
          <MoreMenu
            item={item}
            view={view}
            pending={pending}
            onRemove={onRemove}
            readOnly={readOnly}
          />
        )}
        <DisabledHint
          disabled={unavailable}
          label={
            view.state === "protected"
              ? t.protectedAction
              : view.state === "missing"
                ? t.missingHelp
                : view.plan === "unverified"
                  ? t.verifyWidget
                  : t.showNeedsWidget
          }
        >
          <Button
            variant={
              !view.showing && view.instances.length ? "primary" : "neutral"
            }
            disabled={unavailable}
            aria-disabled={pending}
            onClick={() => {
              if (!pending) onTrack();
            }}
          >
            <Icon name={view.showing ? "stop" : "play"} />
            {view.showing ? t.hide : t.show}
          </Button>
        </DisabledHint>
      </div>
    </header>
  );
}
