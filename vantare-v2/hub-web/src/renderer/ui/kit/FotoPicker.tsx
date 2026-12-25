import { useCallback, useEffect, useState } from "react";
import {
  type PhotoKey,
  type PhotoList,
  type PhotosRequest,
  photoUrl,
} from "../../../contract/photos-bridge";
import { fotos } from "../../i18n/photos";
import { Button } from "../Button";
import { ActionGroup } from "../ShellLayout";
import { WindowDialog as Dialog } from "../WindowDialog";
import { askPhotos, photosChanged, usePhoto } from "./fotos-store";
import "./foto.css";

const decorative = "";

/** La ventana de elegir la foto de una serie o un perfil. */
export function FotoPicker({
  para,
  open,
  onClose,
}: {
  para: PhotoKey;
  open: boolean;
  onClose: () => void;
}) {
  return (
    <Dialog.Root open={open} onOpenChange={(value) => value || onClose()}>
      <Dialog.Portal>
        <Dialog.Backdrop className="v-backdrop" />
        <Dialog.Popup className="v-dialog h-fotos">
          {open && <Choices para={para} onClose={onClose} />}
        </Dialog.Popup>
      </Dialog.Portal>
    </Dialog.Root>
  );
}

function Choices({ para, onClose }: { para: PhotoKey; onClose: () => void }) {
  const shown = usePhoto(para);
  const [list, setList] = useState<PhotoList | null>();
  const ask = useCallback(async (request: PhotosRequest) => {
    setList(undefined);
    const next = await askPhotos<PhotoList>(request);
    setList(next);
    if (request.op !== "list") photosChanged();
  }, []);
  useEffect(() => {
    void ask({ op: "list" });
  }, [ask]);
  async function choose(choice: string) {
    await askPhotos({ op: "choose", key: para, choice });
    photosChanged();
    onClose();
  }
  const message =
    list === undefined
      ? fotos.loading
      : list === null
        ? fotos.failed
        : list.state === "ready"
          ? undefined
          : fotos[list.state];
  return (
    <>
      <Dialog.Title>{fotos.title}</Dialog.Title>
      <ActionGroup>
        <Button
          aria-pressed={shown?.choice === "auto"}
          onClick={() => choose("auto")}
        >
          {fotos.auto}
        </Button>
        <Button
          aria-pressed={shown?.choice === "none"}
          onClick={() => choose("none")}
        >
          {fotos.none}
        </Button>
        <Button variant="ghost" onClick={() => ask({ op: "pickFolder" })}>
          {fotos.otherFolder}
        </Button>
        {list?.folder === "custom" && (
          <Button variant="ghost" onClick={() => ask({ op: "lmuFolder" })}>
            {fotos.lmuFolder}
          </Button>
        )}
      </ActionGroup>
      {message ? (
        <p role="status">{message}</p>
      ) : (
        <ul className="h-fotos-grid">
          {list?.photos.map((id, index) => (
            <li key={id}>
              <button
                type="button"
                aria-pressed={shown?.choice === "chosen" && shown.id === id}
                aria-label={fotos.photo(index + 1)}
                onClick={() => choose(id)}
              >
                <img
                  src={photoUrl(id, 320)}
                  // El botón ya la nombra.
                  alt={decorative}
                  width={320}
                  height={180}
                  loading="lazy"
                  decoding="async"
                />
              </button>
            </li>
          ))}
        </ul>
      )}
      <ActionGroup>
        <Button onClick={onClose}>{fotos.close}</Button>
      </ActionGroup>
    </>
  );
}
