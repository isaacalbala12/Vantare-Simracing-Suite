import { type ReactNode, type Ref, useState } from "react";
import type {
  LauncherProfile,
  LauncherView,
} from "../../../contract/generated/contract";
import type { PhotoKey } from "../../../contract/photos-bridge";
import { Glyph } from "../../assets/icons/Glyph";
import { launcherText as text } from "../../i18n/launcher";
import { resultsText } from "../../i18n/launcher-results";
import { Button } from "../Button";
import { Page, PageHead } from "../kit";
import { Foto } from "../kit/Foto";
import { FotoPicker } from "../kit/FotoPicker";
import { type ProfileCardAction, ProfileCardActions } from "./ProfileActions";
import { canDuplicate, Watermark } from "./Profiles";
import { profileTint } from "./profileColor";
import "./lanzador.css";

const decorative = "";

/** Lo que dice la tarjeta debajo del nombre: sus programas, o lo que le falta. */
function summary(view: LauncherView, item: LauncherProfile) {
  if (item.imported) return text.importedOrigin;
  const apps = item.apps.map((id) => view.apps.find((app) => app.id === id));
  const missing = apps.flatMap((app) =>
    app && !app.available ? [app.name] : [],
  );
  if (missing.length) return text.missing(missing);
  const names = apps.map((app) => app?.name ?? resultsText.missingApp);
  return text.summary(names.slice(0, 3), names.length - 3);
}

/** El resumen del Lanzador: una tarjeta con foto por perfil. */
export function LauncherSummary({
  view,
  disabled,
  notices,
  launch,
  onOpen,
  onAction,
  onNew,
  headingRef,
}: {
  headingRef?: Ref<HTMLHeadingElement>;
  view: LauncherView;
  disabled: boolean;
  /** Lo que ha ido mal, encima de las tarjetas. */
  notices?: ReactNode;
  launch?: { profile: LauncherProfile; disabled: boolean; run: () => void };
  onOpen: (id: string) => void;
  onAction: (profile: LauncherProfile, action: ProfileCardAction) => void;
  onNew: () => void;
}) {
  const [photo, setPhoto] = useState<PhotoKey>();
  const locked = disabled || view.protected;
  return (
    <Page scroll>
      <PageHead
        title={view.profiles.length ? text.summaryTitle : text.emptyTitle}
        actions={
          <>
            <Button disabled={locked} onClick={onNew}>
              <Glyph name="plus" size={15} />
              {text.newProfile}
            </Button>
            {launch && (
              <Button
                variant="primary"
                className="v-launcher-launch"
                disabled={launch.disabled}
                onClick={launch.run}
              >
                <Glyph name="play" size={15} />
                {text.launchProfile(launch.profile.name)}
              </Button>
            )}
          </>
        }
      />
      <h2 ref={headingRef} tabIndex={-1} className="v-sr-only">
        {text.title}
      </h2>
      {notices}
      <ul className="v-launcher-summary" aria-label={text.yourProfiles}>
        {view.profiles.map((item) => (
          <li key={item.id}>
            <ProfileCardActions
              profile={item}
              canDuplicate={canDuplicate(view, item)}
              triggered={view.lmuTrigger === item.id}
              disabled={locked}
              onAction={(action) => onAction(item, action)}
              onPhoto={() => setPhoto(`perfil:${item.id}`)}
            >
              <button
                type="button"
                className="v-launcher-summary-open"
                onClick={() => onOpen(item.id)}
              >
                <span
                  className="v-launcher-summary-photo"
                  data-tint={profileTint(item.apps)}
                >
                  <Foto
                    para={`perfil:${item.id}`}
                    ancho={520}
                    alto={260}
                    alt={decorative}
                  />
                  <Watermark apps={item.apps} />
                </span>
                <b>{item.name}</b> <small>{summary(view, item)}</small>
              </button>
            </ProfileCardActions>
            <button
              type="button"
              className="v-launcher-summary-star"
              aria-pressed={item.favorite}
              aria-label={text.favoriteOf(item.name)}
              disabled={locked}
              onClick={() => onAction(item, "favorite")}
            >
              <Glyph name="star" size={16} />
            </button>
          </li>
        ))}
      </ul>
      {photo && (
        <FotoPicker para={photo} open onClose={() => setPhoto(undefined)} />
      )}
    </Page>
  );
}
