import { Menu } from "@base-ui/react/menu";
import { useId, useRef, useState } from "react";
import type {
  OverlayInstance,
  StudioView,
} from "../../../contract/generated/studio";
import { studioText as t } from "../../i18n/studio";
import { studioCatalogText as text } from "../../i18n/studio-catalog";
import { obsText } from "../../i18n/studio-obs";
import { placeText } from "../../i18n/studio-place";
import { openPlace, usePlace } from "../../screens/studio/place";
import { Button } from "../Button";
import { MoreActionIcon } from "./MoreActionIcon";
import { ObsDialog } from "./ObsDialog";
import { widgetName } from "./Widgets";
import "./studio-catalog.css";

export function MoreMenu({
  item,
  view,
  pending,
  onRemove,
  readOnly = false,
}: {
  item: OverlayInstance;
  view: StudioView;
  pending: boolean;
  onRemove: () => void;
  readOnly?: boolean;
}) {
  const id = useId();
  const trigger = useRef<HTMLButtonElement>(null);
  const { placing } = usePlace();
  const [obs, setObs] = useState(false);
  const placeReason = !window.vantare?.place
    ? placeText.appOnly
    : readOnly && !placing
      ? t.readOnly
      : view.state !== "ready" || !view.canvas
        ? text.catalogProtected
        : view.plan === "unverified"
          ? t.verifyWidget
          : undefined;
  const reason = readOnly
    ? t.readOnly
    : view.state !== "ready"
      ? text.catalogProtected
      : view.plan === "unverified"
        ? t.verifyWidget
        : item.locked
          ? t.lockedWidget
          : pending
            ? t.saving
            : undefined;
  return (
    <>
      <Menu.Root modal={false}>
        <Menu.Trigger
          ref={trigger}
          render={<Button />}
          aria-label={text.moreLabel}
        >
          <span aria-hidden="true">{text.moreMark}</span>
          {text.more}
        </Menu.Trigger>
        <Menu.Portal>
          <Menu.Positioner
            className="v-positioner"
            side="bottom"
            align="end"
            sideOffset={6}
            anchor={() =>
              trigger.current?.closest(".v-focus-actions") ?? trigger.current
            }
          >
            <Menu.Popup className="v-popup v-studio-more">
              {/* Base UI useMenuItem keeps disabled entries focusable. */}
              <Menu.Item
                className="v-option v-studio-more-item"
                disabled={!!placeReason || placing}
                aria-describedby={`${id}-edit`}
                onClick={() => {
                  if (!placeReason && !placing) void openPlace();
                }}
              >
                <MoreActionIcon action="place" />
                <span>
                  <strong>{t.edit}</strong>
                  <small id={`${id}-edit`}>{placeReason ?? t.editHelp}</small>
                </span>
              </Menu.Item>
              <Menu.Item
                className="v-option v-studio-more-item"
                aria-describedby={`${id}-obs`}
                onClick={() => setObs(true)}
              >
                <MoreActionIcon action="obs" />
                <span>
                  <strong>{obsText.publish}</strong>
                  <small id={`${id}-obs`}>{obsText.menuHelp}</small>
                </span>
              </Menu.Item>
              <Menu.Separator className="v-studio-more-separator" />
              <Menu.Item
                className="v-option v-studio-more-item v-studio-more-remove"
                disabled={!!reason}
                aria-describedby={`${id}-remove`}
                onClick={() => {
                  if (!reason) onRemove();
                }}
              >
                <MoreActionIcon action="remove" />
                <span>
                  <strong>{text.moreRemove(widgetName(item, view))}</strong>
                  <small id={`${id}-remove`}>
                    {reason ?? text.moreRemoveHelp}
                  </small>
                </span>
              </Menu.Item>
            </Menu.Popup>
          </Menu.Positioner>
        </Menu.Portal>
      </Menu.Root>
      {obs && <ObsDialog open={obs} onClose={() => setObs(false)} />}
    </>
  );
}
