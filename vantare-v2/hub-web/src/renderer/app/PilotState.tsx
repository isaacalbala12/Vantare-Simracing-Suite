import {
  createContext,
  type ReactNode,
  useCallback,
  useContext,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  useSyncExternalStore,
} from "react";
import type { PilotFields, PilotView } from "../../contract/generated/contract";
import { isPilotFields } from "../../contract/pilot-validation";
import { centeredCrop, type PhotoCrop } from "../screens/settings/photo-crop";
import {
  encodePilotPhoto,
  openPilotPhoto,
} from "../screens/settings/pilot-photo";
import { useAccountSession } from "./AccountSession";
import { useDrafts } from "./drafts";
import { useHost } from "./Host";

interface State {
  available: boolean;
  sessionGeneration: number;
  sessionDiscarded: boolean;
  dismissSessionDiscarded(): void;
  photo?: { image: ImageBitmap; crop: PhotoCrop };
  photoBusy: boolean;
  photoError: boolean;
  choosePhoto(file: File): Promise<void>;
  cropPhoto(crop: PhotoCrop | ((current: PhotoCrop) => PhotoCrop)): void;
  cancelPhoto(): void;
  /** Deja el recorte en el borrador y lo devuelve. */
  applyPhoto(): string | undefined;
  /** Vuelve a abrir en el recorte la foto ya guardada. */
  cropSaved(): void;
  view?: PilotView;
  draft?: PilotFields;
  busy: boolean;
  error: boolean;
  dirty: boolean;
  lastSaved: boolean;
  closeVeto: boolean;
  load(): Promise<void>;
  /** Guarda el borrador; `patch` son los cambios que van directos. */
  save(patch?: Partial<PilotFields>): Promise<void>;
  /** Quita la foto; devuelve cómo devolverla, si se ha podido quitar. */
  removePhoto(): Promise<
    | { undo: () => void; until: (withdraw: () => void) => () => void }
    | undefined
  >;
  retry(): Promise<void>;
  discard(): void;
  edit(fields: PilotFields | ((current: PilotFields) => PilotFields)): void;
}
export const pilotDraft = "pilot";
export interface PilotKept {
  base: PilotFields;
  draft: PilotFields;
}
/** Sobre lo último guardado, solo lo que la persona cambió. */
function reapply(latest: PilotFields, { base, draft }: PilotKept) {
  const fields = structuredClone(latest);
  const apply = <K extends keyof PilotFields>(key: K) => {
    if (JSON.stringify(base[key]) !== JSON.stringify(draft[key]))
      fields[key] = structuredClone(draft[key]);
  };
  for (const key of Object.keys(base) as (keyof PilotFields)[]) apply(key);
  return fields;
}
const Context = createContext<State | undefined>(undefined);
/** Lee el perfil una vez por sesión, desde donde haga falta enseñarlo. */
export function useAutoLoadPilot(enabled: boolean) {
  const { available, sessionGeneration, view, load } = usePilot();
  const { client } = useHost();
  const attempted = useRef<number | undefined>(undefined);
  useEffect(() => {
    if (!available) {
      attempted.current = undefined;
      return;
    }
    if (client && enabled && !view && attempted.current !== sessionGeneration) {
      attempted.current = sessionGeneration;
      void load();
    }
  }, [client, enabled, available, sessionGeneration, view, load]);
}
export function usePilot() {
  const state = useContext(Context);
  if (!state) throw new Error("PilotProvider missing");
  return state;
}
export function PilotProvider({ children }: { children: ReactNode }) {
  const { client } = useHost();
  const session = useAccountSession();
  const snapshot = useSyncExternalStore(session.subscribe, session.getSnapshot);
  const epoch = useRef(0);
  const active = useRef(true);
  const hasChanges = useRef(false);
  const [sessionDiscarded, setSessionDiscarded] = useState(false);
  const dismissSessionDiscarded = useCallback(
    () => setSessionDiscarded(false),
    [],
  );
  const currentSession = () =>
    active.current &&
    session.getSnapshot().ready &&
    session.getSnapshot().generation === snapshot.generation;
  const [photo, setPhoto] = useState<{ image: ImageBitmap; crop: PhotoCrop }>();
  const [photoBusy, setPhotoBusy] = useState(false);
  const [photoError, setPhotoError] = useState(false);
  const photoResource = useRef<ImageBitmap | undefined>(undefined);
  const photoGeneration = useRef(0);
  const photoLoading = useRef(false);
  useEffect(
    () => () => {
      photoGeneration.current++;
      photoResource.current?.close();
      photoResource.current = undefined;
    },
    [],
  );
  const cancelPhoto = useCallback(() => {
    photoGeneration.current++;
    photoLoading.current = false;
    photoResource.current?.close();
    photoResource.current = undefined;
    setPhoto(undefined);
    setPhotoBusy(false);
    setPhotoError(false);
  }, []);
  async function choosePhoto(file: File) {
    if (
      !currentSession() ||
      saving.current ||
      photoLoading.current ||
      photoResource.current
    )
      return;
    const generation = ++photoGeneration.current;
    photoLoading.current = true;
    unsaved.current = true;
    hasChanges.current = true;
    setPhotoBusy(true);
    setPhotoError(false);
    setLastSaved(false);
    try {
      const image = await openPilotPhoto(file);
      if (generation !== photoGeneration.current) {
        image.close();
        return;
      }
      photoResource.current = image;
      setPhoto({ image, crop: centeredCrop(image.width, image.height) });
    } catch {
      if (generation === photoGeneration.current) setPhotoError(true);
    } finally {
      if (generation === photoGeneration.current) {
        photoLoading.current = false;
        setPhotoBusy(false);
      }
    }
  }
  function cropSaved() {
    const saved = view?.fields.photo;
    if (!saved) return;
    const bytes = Uint8Array.from(atob(saved), (c) => c.charCodeAt(0));
    void choosePhoto(new File([bytes], "foto.jpg", { type: "image/jpeg" }));
  }
  function applyPhoto() {
    if (!currentSession() || !photo || saving.current) return;
    try {
      const value = encodePilotPhoto(photo.image, photo.crop);
      setDraft((current) => current && { ...current, photo: value });
      setLastSaved(false);
      cancelPhoto();
      return value;
    } catch {
      setPhotoError(true);
    }
  }
  const [lastSaved, setLastSaved] = useState(false);
  const [closeVeto, setCloseVeto] = useState(false);
  const [view, setView] = useState<PilotView>();
  const [draft, setDraft] = useState<PilotFields>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState(false);
  const saving = useRef(false);
  const dirty =
    photoBusy ||
    !!photo ||
    (!!view &&
      !!draft &&
      JSON.stringify(view.fields) !== JSON.stringify(draft));
  const unsaved = useRef(false);
  unsaved.current = dirty || busy;
  hasChanges.current = dirty;
  const operation = useRef<Promise<void> | undefined>(undefined);
  // Lo cambiado, sin la foto, queda apuntado por si hay que salir a pista.
  const drafts = useDrafts();
  const kept = useSyncExternalStore(drafts.subscribe, () =>
    drafts.get<PilotKept>(pilotDraft),
  );
  useEffect(() => {
    if (!view || !draft) return;
    const base = { ...view.fields, photo: null };
    const changed = { ...draft, photo: null };
    drafts.set(
      pilotDraft,
      JSON.stringify(base) === JSON.stringify(changed)
        ? undefined
        : { base, draft: changed },
    );
  }, [drafts, view, draft]);
  // Abandona lo que esté en marcha; lo escrito se queda.
  const suspend = useCallback(() => {
    epoch.current++;
    saving.current = false;
    operation.current = undefined;
    setBusy(false);
  }, []);
  // Otra persona: no queda nada de la anterior.
  const invalidate = useCallback(() => {
    suspend();
    if (hasChanges.current) setSessionDiscarded(true);
    cancelPhoto();
    unsaved.current = false;
    hasChanges.current = false;
    setView(undefined);
    setDraft(undefined);
    setError(false);
    setLastSaved(false);
    setCloseVeto(false);
  }, [suspend, cancelPhoto]);
  useLayoutEffect(() => {
    active.current = !!client;
    let observed = session.getSnapshot().generation;
    invalidate();
    const stop = session.subscribe(() => {
      const next = session.getSnapshot();
      if (next.generation !== observed) {
        observed = next.generation;
        drafts.set(pilotDraft, undefined);
        invalidate();
      } else if (!next.ready) suspend();
    });
    return () => {
      active.current = false;
      epoch.current++;
      stop();
      cancelPhoto();
    };
  }, [client, session, invalidate, suspend, cancelPhoto, drafts]);
  useEffect(() => {
    if (!client) return;
    return client.addCloseGuard(async (reason) => {
      if (reason === "live") {
        invalidate();
        return true;
      }
      await operation.current;
      if (!unsaved.current) return true;
      setCloseVeto(true);
      return false;
    });
  }, [client, invalidate]);
  async function run(action: (current: () => boolean) => Promise<void>) {
    if (!currentSession() || saving.current) return;
    const started = epoch.current;
    const current = () => currentSession() && epoch.current === started;
    saving.current = true;
    setBusy(true);
    setError(false);
    operation.current = action(current)
      .catch(() => {
        if (!current()) return;
        setError(true);
        setLastSaved(false);
      })
      .finally(() => {
        if (!current()) return;
        saving.current = false;
        setBusy(false);
      });
    await operation.current;
  }
  async function load() {
    if (!currentSession()) return;
    cancelPhoto();
    await run(async (current) => {
      const reply = await client?.request({ method: "pilot.load" });
      if (!current()) return;
      if (reply?.method !== "pilot.load") throw new Error("pilot unavailable");
      setView(reply.value);
      const recovered = !view && drafts.get<PilotKept>(pilotDraft);
      setDraft(
        recovered
          ? reapply(reply.value.fields, recovered)
          : structuredClone(reply.value.fields),
      );
      unsaved.current = false;
      hasChanges.current = false;
      setCloseVeto(false);
      setLastSaved(false);
    });
  }
  // Un perfil recuperado se abre solo: así se ve y la X lo tiene en cuenta.
  const recover = useRef(load);
  recover.current = load;
  useEffect(() => {
    if (client && kept && !view && snapshot.ready) void recover.current();
  }, [client, kept, view, snapshot.ready]);
  const save = async (patch?: Partial<PilotFields>) => {
    await persist(patch);
  };
  async function persist(patch?: Partial<PilotFields>) {
    if (photoLoading.current || photoResource.current || !view || !draft)
      return;
    const fields = { ...structuredClone(draft), ...patch };
    if (!isPilotFields(fields)) return;
    // Si falla, «Reintentar» tiene que llevar también estos cambios.
    if (patch && currentSession()) setDraft(structuredClone(fields));
    let done = false;
    await run(async (current) => {
      const reply = await client?.request({
        method: "pilot.save",
        fields,
        baseRevision: view.revision,
      });
      if (!current()) return;
      if (reply?.method !== "pilot.save") throw new Error("pilot not saved");
      setView(reply.value);
      setDraft(structuredClone(reply.value.fields));
      unsaved.current = false;
      hasChanges.current = false;
      setLastSaved(true);
      setCloseVeto(false);
      done = true;
    });
    return done;
  }
  // «Deshacer» guarda con lo que haya entonces, no con lo que había al quitar.
  const latestSave = useRef(save);
  latestSave.current = save;
  const newPhoto = useRef(new Set<() => void>());
  const photoNow = draft?.photo ?? view?.fields.photo;
  useEffect(() => {
    if (!photoNow) return;
    for (const withdraw of [...newPhoto.current]) withdraw();
  }, [photoNow]);
  async function removePhoto() {
    const photo = view?.fields.photo;
    const epoch = drafts.epoch();
    if (!photo || !(await persist({ photo: null }))) return;
    if (drafts.epoch() !== epoch) return;
    return {
      undo: () => void latestSave.current({ photo }),
      // Con una foto puesta después, recuperar la de antes la pisaría.
      until(withdraw: () => void) {
        newPhoto.current.add(withdraw);
        return () => {
          newPhoto.current.delete(withdraw);
        };
      },
    };
  }
  async function retry() {
    if (
      photoLoading.current ||
      photoResource.current ||
      !view ||
      !draft ||
      !isPilotFields(draft)
    )
      return;
    const base = structuredClone(view.fields);
    const intent = structuredClone(draft);
    await run(async (current) => {
      const latest = await client?.request({ method: "pilot.load" });
      if (!current()) return;
      if (latest?.method !== "pilot.load") throw new Error("pilot unavailable");
      const fields = reapply(latest.value.fields, { base, draft: intent });
      setView(latest.value);
      setDraft(fields);
      const saved = await client?.request({
        method: "pilot.save",
        fields,
        baseRevision: latest.value.revision,
      });
      if (!current()) return;
      if (saved?.method !== "pilot.save") throw new Error("pilot not saved");
      setView(saved.value);
      setDraft(structuredClone(saved.value.fields));
      unsaved.current = false;
      hasChanges.current = false;
      setLastSaved(true);
      setCloseVeto(false);
    });
  }
  return (
    <Context.Provider
      value={{
        available: snapshot.ready,
        sessionGeneration: snapshot.generation,
        sessionDiscarded,
        dismissSessionDiscarded,
        photo,
        photoBusy,
        photoError,
        choosePhoto,
        cancelPhoto: () => {
          if (currentSession()) cancelPhoto();
        },
        applyPhoto,
        cropSaved,
        cropPhoto: (crop) => {
          if (currentSession() && !saving.current)
            setPhoto(
              (current) =>
                current && {
                  ...current,
                  crop: typeof crop === "function" ? crop(current.crop) : crop,
                },
            );
        },
        view,
        draft,
        busy,
        error,
        dirty,
        lastSaved,
        closeVeto,
        load,
        save,
        removePhoto,
        retry,
        discard: () => {
          if (!currentSession()) return;
          dismissSessionDiscarded();
          cancelPhoto();
          setDraft(view && structuredClone(view.fields));
          setError(false);
          setLastSaved(false);
          setCloseVeto(false);
        },
        edit: (fields) => {
          if (currentSession() && !saving.current) {
            dismissSessionDiscarded();
            hasChanges.current = true;
            setLastSaved(false);
            setDraft((current) =>
              typeof fields === "function"
                ? current && fields(current)
                : fields,
            );
          }
        },
      }}
    >
      {children}
    </Context.Provider>
  );
}
