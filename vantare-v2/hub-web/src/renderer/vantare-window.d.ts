interface Window {
  vantare?: {
    platform: string;
    photos?(
      request: import("../contract/photos-bridge").PhotosRequest,
    ): Promise<unknown>;
    connect(): Promise<void>;
    reviewTrust(
      ticket: string,
    ): Promise<
      import("../contract/launcher-review-bridge").LauncherReviewResult
    >;
    viewport(): { width: number; height: number };
    /** "Colocar en pantalla": Main contesta a `open` y obedece el resto. */
    place?(
      command: import("../contract/place-bridge").PlaceCommand,
    ): Promise<unknown>;
    onPlace?(
      receive: (state: import("../contract/place-bridge").PlaceState) => void,
    ): () => void;
    /** «Publicar en OBS»: si la ventana que captura OBS está abierta. */
    obs?(): Promise<import("../contract/obs-bridge").ObsStatus | null>;
    /** Versión instalada: desde cuándo, última búsqueda y descarga. */
    version?(
      request: import("../contract/version-bridge").VersionRequest,
    ): Promise<import("../contract/version-bridge").VersionInfo | null>;
    /** The real content mounted; Main may then confirm the boot (ISA-2785). */
    mounted?(): void;
  };
}
