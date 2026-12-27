// Lo que la pantalla y el proceso principal se dicen sobre las fotos. Nunca viaja
// una ruta ni un nombre de fichero: cada foto es un identificador opaco.
import { exact, record } from "./validation-common";

export const photosChannel = "vantare:photos";
export const photoWidths = [320, 640, 1280, 1920] as const;

/** Para quién es una foto. */
export type PhotoKey = `serie:${string}` | `perfil:${string}`;
export type PhotosRequest =
  | { op: "show"; key: PhotoKey }
  /** `choice`: un identificador de foto, sin foto o automática. */
  | { op: "choose"; key: PhotoKey; choice: string }
  | { op: "list" }
  | { op: "pickFolder" }
  | { op: "lmuFolder" };
export type PhotoShown = {
  id: string | null;
  choice: "auto" | "chosen" | "none";
};
export type PhotoList = {
  state: "ready" | "empty" | "missing" | "paused";
  folder: "lmu" | "custom";
  photos: string[];
};

const id = /^[0-9a-f]{32}$/;
const isKey = (value: unknown) =>
  typeof value === "string" && /^(serie|perfil):[^\p{Cc}]{1,256}$/u.test(value);

export function isPhotosRequest(value: unknown): value is PhotosRequest {
  if (!record(value)) return false;
  switch (value.op) {
    case "show":
      return exact(value, ["op", "key"]) && isKey(value.key);
    case "choose":
      return (
        exact(value, ["op", "key", "choice"]) &&
        isKey(value.key) &&
        typeof value.choice === "string" &&
        (value.choice === "none" ||
          value.choice === "auto" ||
          id.test(value.choice))
      );
    case "list":
    case "pickFolder":
    case "lmuFolder":
      return exact(value, ["op"]);
    default:
      return false;
  }
}

export const photoUrl = (photo: string, width: number) =>
  `app://hub/foto/${photo}?w=${width}`;

/** La miniatura más pequeña que cubre lo que se pinta. */
export const photoWidth = (painted: number) =>
  photoWidths.find((width) => width >= painted) ?? photoWidths[3];
