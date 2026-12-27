// Lo que la pantalla sabe de las fotos: se lo pregunta al proceso principal y
// vuelve a preguntar cuando alguien cambia una elección o la carpeta.
import { useEffect, useState, useSyncExternalStore } from "react";
import type {
  PhotoKey,
  PhotoShown,
  PhotosRequest,
} from "../../../contract/photos-bridge";

let version = 0;
const listeners = new Set<() => void>();
const subscribe = (listener: () => void) => {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
};

/** null fuera del Hub de escritorio o si no se pudo preguntar. */
export async function askPhotos<T>(request: PhotosRequest): Promise<T | null> {
  try {
    return ((await window.vantare?.photos?.(request)) ?? null) as T | null;
  } catch {
    return null;
  }
}
export function photosChanged() {
  version++;
  for (const listener of listeners) listener();
}
export const usePhotosVersion = () =>
  useSyncExternalStore(subscribe, () => version);

/** La foto que toca a una serie o perfil. */
export function usePhoto(key: PhotoKey) {
  const current = usePhotosVersion();
  const asked = `${current} ${key}`;
  const [answer, setAnswer] = useState<{ asked: string; shown: PhotoShown }>();
  useEffect(() => {
    let alive = true;
    void askPhotos<PhotoShown>({ op: "show", key }).then((shown) => {
      if (alive && shown) setAnswer({ asked, shown });
    });
    return () => {
      alive = false;
    };
  }, [asked, key]);
  return answer?.asked === asked ? answer.shown : undefined;
}
