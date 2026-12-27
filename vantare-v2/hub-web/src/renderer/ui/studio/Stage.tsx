import { Popover } from "@base-ui/react/popover";
import { type ReactNode, useEffect, useId, useRef, useState } from "react";
import type {
  OverlayInstance,
  StudioView,
} from "../../../contract/generated/contract";
import { Icon } from "../../assets/icons/Icon";
import { studioText as t } from "../../i18n/studio";
import { Button } from "../Button";
import { SlidingMark } from "../SlidingMark";
import { DisabledHint } from "./DisabledHint";
import { useLivePhoto } from "./useLivePhoto";
import { usePreviewPhoto } from "./usePreviewPhoto";
import { VisibilityIcon, WidgetPreview } from "./Widgets";

export function Stage({
  item,
  view,
  name,
  blocked,
  pending,
  onShow,
  actions,
}: {
  item: OverlayInstance;
  view: StudioView;
  name: string;
  blocked: boolean;
  pending: boolean;
  onShow: () => void;
  actions?: ReactNode;
}) {
  const live = useLivePhoto(item, view);
  const example = usePreviewPhoto(item, view, true, live.on);
  // Hasta que llega la primera en vivo se queda la de ejemplo.
  const photo = live.photo
    ? {
        ...example,
        status: "photo" as const,
        src: live.photo.src,
        image: live.photo,
        retrying: false,
      }
    : example;
  const p = t.preview;
  const real = photo.status === "photo";
  const preparing = photo.status === "preparing";
  // While the next one is being made, the previous photo of this widget stays.
  const shown = real || (preparing && !!photo.src);
  const failed = ["gpuUnavailable", "captureFailed", "invalidInput"].includes(
    photo.status,
  );
  const retry =
    !live.on &&
    ([
      "gpuUnavailable",
      "captureFailed",
      "timeout",
      "busy",
      "studioConflict",
    ].includes(photo.status) ||
      photo.retrying);
  const title = preparing
    ? p.preparing
    : real
      ? p.photo
      : failed
        ? p.failed
        : photo.status === "timeout"
          ? p.timeout
          : photo.status === "tooLarge"
            ? p.tooLarge
            : photo.status === "busy"
              ? p.busy
              : p.drawing;
  // En vivo no se anuncia nada en cada foto; al salir solo, lo dice su aviso.
  const announcement =
    live.on ||
    live.ended ||
    preparing ||
    photo.status === "denied" ||
    photo.status === "studioConflict"
      ? ""
      : real
        ? p.announcements.photo
        : photo.status === "noDemo"
          ? p.announcements.noDemo
          : ["unavailable", "graphicsDisabled"].includes(photo.status)
            ? p.announcements.unavailable
            : photo.status === "timeout"
              ? p.announcements.timeout
              : photo.status === "tooLarge"
                ? p.announcements.tooLarge
                : photo.status === "busy"
                  ? p.announcements.busy
                  : p.announcements.failed;
  const info = useRef<HTMLButtonElement>(null);
  const root = useRef<HTMLElement>(null);
  const source = useRef<HTMLSpanElement>(null);
  const retryButton = useRef<HTMLButtonElement>(null);
  const retryFocused = useRef(false);
  const description = useId();
  const fit = useRef<HTMLDivElement>(null);
  const [percent, setPercent] = useState(100);
  useEffect(() => {
    if (real && retryFocused.current) info.current?.focus();
    if (!preparing) retryFocused.current = false;
  }, [real, preparing]);
  const width = photo.image?.width;
  const height = photo.image?.height;
  useEffect(() => {
    const node = fit.current;
    if (!node || !width || !height) return;
    const measure = () => {
      const box = node.getBoundingClientRect();
      setPercent(
        Math.floor(Math.min(1, box.width / width, box.height / height) * 100),
      );
    };
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(node);
    return () => observer.disconnect();
  }, [width, height]);
  return (
    <>
      {!live.on && photo.status === "studioConflict" && (
        <section
          className="v-studio-state-feedback v-preview-conflict"
          role="status"
        >
          <Icon name="refresh" />
          <div>
            <strong>{p.conflictTitle}</strong>
            <p>{p.conflictBody}</p>
          </div>
        </section>
      )}
      <section
        ref={root}
        className="v-focus-stage v-preview-stage"
        data-photo={shown}
      >
        <header>
          <div className="v-preview-source">
            <span
              ref={source}
              className="v-preview-seal"
              data-warning={
                failed ||
                photo.status === "timeout" ||
                photo.status === "tooLarge"
              }
            >
              <span className={preparing ? "v-preview-spinner" : undefined}>
                <Icon
                  name={
                    preparing
                      ? "refresh"
                      : real
                        ? "v-camera"
                        : failed || photo.status === "tooLarge"
                          ? "warn"
                          : photo.status === "timeout" ||
                              photo.status === "busy"
                            ? "clock"
                            : photo.status === "denied"
                              ? "lock"
                              : "pencil"
                  }
                />
              </span>
              <b>{title}</b>
            </span>
            <Popover.Root modal={false}>
              <Popover.Trigger
                ref={info}
                aria-label={p.info}
                className="v-preview-info"
              >
                <Icon name="info" />
              </Popover.Trigger>
              <Popover.Portal container={root}>
                <Popover.Positioner
                  className="v-positioner"
                  anchor={source}
                  align="start"
                  sideOffset={6}
                >
                  <Popover.Popup
                    className="v-preview-help"
                    aria-label={p.helpTitle}
                    initialFocus={false}
                  >
                    <div role="note">
                      <b>{p.helpTitle}</b>
                      <p>
                        {live.photo
                          ? p.liveHelp
                          : real
                            ? p.photoHelp
                            : p.drawingHelp}
                      </p>
                      {real && (
                        <ul>
                          {(live.photo ? p.liveFacts : p.photoFacts).map(
                            (fact) => (
                              <li key={fact}>{fact}</li>
                            ),
                          )}
                        </ul>
                      )}
                    </div>
                  </Popover.Popup>
                </Popover.Positioner>
              </Popover.Portal>
            </Popover.Root>
            {shown && photo.image && (
              <div className="v-preview-metadata">
                {/* A tamaño real ya lo dice el título. */}
                {percent < 100 && (
                  <span className="v-preview-size">{p.size(percent)}</span>
                )}
                <span>
                  <i />
                  {p.transparent}
                </span>
              </div>
            )}
            {retry && (
              <Button
                ref={retryButton}
                className="v-preview-regenerate"
                aria-label={preparing ? p.generatingLabel : p.retryLabel}
                aria-disabled={preparing}
                onClick={() => {
                  if (preparing) return;
                  retryFocused.current =
                    document.activeElement === retryButton.current;
                  photo.regenerate();
                }}
                onBlur={() => {
                  retryFocused.current = false;
                }}
              >
                <Icon name="refresh" />
                {preparing ? p.generating : p.retry}
              </Button>
            )}
          </div>
          <div className="v-studio-stage-actions">
            {actions}
            <fieldset aria-label={t.dataLabel}>
              <span>{t.dataLabel}</span>
              <div className="v-track">
                <Button
                  size="sm"
                  variant="ghost"
                  aria-pressed={!live.on}
                  onClick={live.stop}
                >
                  {t.example}
                </Button>
                {live.available ? (
                  <Button
                    size="sm"
                    variant="ghost"
                    aria-pressed={live.on}
                    onClick={live.start}
                  >
                    {t.live}
                  </Button>
                ) : (
                  <DisabledHint
                    label={item.locked ? t.lockedWidget : t.liveHelp}
                  >
                    <Button size="sm" variant="ghost" disabled>
                      {t.live}
                    </Button>
                  </DisabledHint>
                )}
                <SlidingMark />
              </div>
            </fieldset>
          </div>
          <span className="v-preview-live-note" role="status">
            {live.ended ? t.liveEnded[live.ended] : ""}
          </span>
        </header>
        <div
          className="v-focus-drawing"
          role="img"
          aria-label={
            live.photo
              ? p.liveLabel(name)
              : shown
                ? p.photoLabel(name)
                : p.drawingLabel(name)
          }
          aria-describedby={description}
        >
          {shown && photo.image ? (
            <div className="v-preview-fit" ref={fit}>
              <img
                alt={""}
                className="v-preview-photo"
                src={photo.src}
                style={{
                  width: `${(photo.image.width * percent) / 100}px`,
                  height: `${(photo.image.height * percent) / 100}px`,
                  maxWidth: "100%",
                  maxHeight: "100%",
                }}
              />
            </div>
          ) : (
            <div className="v-preview-illustration" aria-hidden="true">
              <WidgetPreview
                kind={item.kind}
                opacity={item.opacity}
                visible={item.visible}
                locked={item.locked}
                unverified={blocked}
                stage
              />
            </div>
          )}
        </div>
        <span className="v-sr-only" id={description}>
          {live.photo ? p.liveHelp : shown ? p.photoHelp : p.drawingHelp}
        </span>
        <span className="v-sr-only" role="status" aria-atomic="true">
          {announcement}
        </span>
        {!item.visible && (
          <div className="v-focus-hidden">
            <span>
              <VisibilityIcon visible={false} />
              {t.hiddenStage}
            </span>
            <Button
              size="sm"
              variant="neutral"
              disabled={blocked || item.locked}
              aria-disabled={pending}
              onClick={() => {
                if (!pending) onShow();
              }}
            >
              <VisibilityIcon visible />
              {t.showNow}
            </Button>
          </div>
        )}
      </section>
    </>
  );
}
