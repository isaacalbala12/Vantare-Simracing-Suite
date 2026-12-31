import { type FormEvent, useRef, useState } from "react";
import {
  type PilotFields,
  pilotEditorLimits,
} from "../../../contract/generated/contract";
import { usePilot } from "../../app/PilotState";
import { Glyph } from "../../assets/icons/Glyph";
import { cuentaText as text } from "../../i18n/account.es";
import { t } from "../../i18n/es";
import { undoText } from "../../i18n/undo.es";
import { Button } from "../Button";
import { initials } from "../initials";
import { MenuButton, type MenuEntry } from "../kit/Menu";
import { shake } from "../kit/motion";
import { PilotCropper } from "../PilotCropper";
import { useUndo } from "../undo";
import { WindowDialog as Dialog } from "../WindowDialog";

export const photoUrl = (fields?: PilotFields) =>
  fields?.photo ? `data:image/jpeg;base64,${fields.photo}` : undefined;

/** Foto, nombre y correo. El nombre y la foto del Hub mandan sobre los de la cuenta. */
export function Head({
  name,
  fallbackPhoto,
  plan,
  email,
  disabled,
  onChangeEmail,
}: {
  name: string;
  fallbackPhoto?: string;
  plan: string;
  /** Sin él, el servidor no lo ha dado: no se enseña nada. */
  email?: string;
  disabled: boolean;
  onChangeEmail?: () => void;
}) {
  const pilot = usePilot();
  const offerUndo = useUndo();
  const [editing, setEditing] = useState<string>();
  const [wrong, setWrong] = useState(false);
  const [shown, setShown] = useState(false);
  const input = useRef<HTMLInputElement>(null);
  const file = useRef<HTMLInputElement>(null);
  const hubPhoto = photoUrl(pilot.view?.fields);
  const photo = hubPhoto ?? fallbackPhoto;
  const locked = !pilot.view || pilot.busy || pilot.photoBusy;

  function saveName(event: FormEvent) {
    event.preventDefault();
    const value = editing?.trim();
    if (!value) {
      setWrong(true);
      if (input.current) shake(input.current);
      input.current?.focus();
      return;
    }
    setEditing(undefined);
    void pilot.save({ publicName: value });
  }
  const pick = () => file.current?.click();
  const menu: MenuEntry[] = [
    { id: "new", label: text.photoNew, onSelect: pick },
    { id: "crop", label: text.photoCrop, onSelect: pilot.cropSaved },
    {
      id: "remove",
      label: text.photoRemove,
      onSelect: () =>
        void pilot.removePhoto().then((removed) => {
          if (removed) offerUndo({ title: undoText.photo, ...removed });
        }),
    },
  ];
  const face = photo ? (
    <img alt={""} src={photo} />
  ) : (
    <span aria-hidden="true">{initials(name)}</span>
  );
  return (
    <header className="v-cuenta-head">
      <div className="v-cuenta-photo">
        {face}
        {hubPhoto ? (
          <span className="v-cuenta-camera">
            <MenuButton
              label={text.photoChange}
              items={menu}
              chevron={false}
              disabled={locked}
            >
              <Glyph name="camera" />
              <span className="v-sr-only">{text.photoChange}</span>
            </MenuButton>
          </span>
        ) : (
          <span className="v-cuenta-camera">
            <Button aria-label={text.photoAdd} disabled={locked} onClick={pick}>
              <Glyph name="camera" />
            </Button>
          </span>
        )}
        <input
          hidden
          ref={file}
          type="file"
          accept="image/jpeg,image/png"
          aria-label={text.photoNew}
          onChange={(event) => {
            const chosen = event.currentTarget.files?.[0];
            event.currentTarget.value = "";
            if (chosen) void pilot.choosePhoto(chosen);
          }}
        />
      </div>
      <div className="v-cuenta-who">
        {editing === undefined ? (
          <div className="v-cuenta-line">
            <h1 tabIndex={-1}>{name}</h1>
            <span className="v-cuenta-plan">{plan}</span>
            <Button
              variant="ghost"
              size="sm"
              disabled={locked}
              onClick={() => {
                setWrong(false);
                setEditing(name);
              }}
            >
              {text.rename}
            </Button>
          </div>
        ) : (
          <form className="v-cuenta-line" onSubmit={saveName} noValidate>
            <h1 className="v-sr-only">{name}</h1>
            <input
              // biome-ignore lint/a11y/noAutofocus: se abre al pulsar «Cambiar el nombre».
              autoFocus
              ref={input}
              className="v-input"
              aria-label={text.nameLabel}
              aria-invalid={wrong || undefined}
              maxLength={pilotEditorLimits.name}
              value={editing}
              onChange={(event) => {
                setWrong(false);
                setEditing(event.currentTarget.value);
              }}
              onKeyDown={(event) => {
                if (event.key === "Escape") setEditing(undefined);
              }}
            />
            <Button type="submit" size="sm">
              {text.save}
            </Button>
            <Button size="sm" onClick={() => setEditing(undefined)}>
              {text.cancel}
            </Button>
          </form>
        )}
        {wrong && (
          <p className="v-cuenta-error" role="alert">
            {text.noName}
          </p>
        )}
        <div className="v-cuenta-line">
          {email &&
            (shown ? (
              <p className="v-cuenta-email">{email}</p>
            ) : (
              <p
                className="v-cuenta-email is-masked"
                role="img"
                aria-label={text.hiddenEmail}
              >
                {text.mask}
              </p>
            ))}
          {email && (
            <Button size="sm" onClick={() => setShown(!shown)}>
              {shown ? text.hideEmail : text.showEmail}
            </Button>
          )}
          {onChangeEmail && (
            <Button
              variant="ghost"
              size="sm"
              disabled={disabled}
              onClick={onChangeEmail}
            >
              {text.changeEmail}
            </Button>
          )}
        </div>
        {pilot.photoError && (
          <p className="v-cuenta-error" role="alert">
            {t("pilot.photoFailed")}
          </p>
        )}
      </div>
      <Dialog.Root
        open={!!pilot.photo}
        onOpenChange={(open) => {
          if (!open) pilot.cancelPhoto();
        }}
      >
        <Dialog.Portal>
          <Dialog.Backdrop className="v-backdrop" />
          <Dialog.Popup className="h v-dialog v-cuenta-crop">
            <Dialog.Title>{text.photoTitle}</Dialog.Title>
            {pilot.photo && (
              <PilotCropper
                image={pilot.photo.image}
                crop={pilot.photo.crop}
                pending={pilot.busy}
                onChange={pilot.cropPhoto}
                onCancel={pilot.cancelPhoto}
                onApply={() => {
                  const value = pilot.applyPhoto();
                  if (value) void pilot.save({ photo: value });
                }}
              />
            )}
          </Dialog.Popup>
        </Dialog.Portal>
      </Dialog.Root>
    </header>
  );
}
