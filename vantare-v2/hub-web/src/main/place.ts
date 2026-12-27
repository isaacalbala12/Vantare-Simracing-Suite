// La ventana de "Colocar en pantalla": transparente, siempre encima y del tamaño
// del monitor de los overlays. Nunca puede quedarse robando el ratón al juego:
// se cierra al salir a pista, si falla o si en 5 s no da señales.
import type {
  HostToUi,
  Request,
  Topic,
  UiToHost,
} from "../contract/generated/contract";
import type { PlaceEnd, PlaceOpen, PlaceState } from "../contract/place-bridge";
import { bounded } from "../contract/validation";
import { isRendererMessage } from "./security";

export const PLACE_TIMEOUT_MS = 5000;
const MONITOR_TIMEOUT_MS = 2000;

/** El monitor del lienzo en las unidades de los overlays: físico / escala. */
export type OverlayMonitor = {
  x: number;
  y: number;
  width: number;
  height: number;
};
type Rect = OverlayMonitor;
export type PlaceDisplay = {
  id: number;
  /** En DIP, lo que pide Electron para colocar la ventana. */
  bounds: Rect;
  /** El mismo rectángulo en píxeles físicos. */
  physical: Rect;
  scaleFactor: number;
};

/** El mismo monitor visto por el núcleo y por Electron. */
export const matchDisplay = (
  monitor: OverlayMonitor,
  displays: readonly PlaceDisplay[],
) =>
  displays.find(
    ({ physical, scaleFactor }) =>
      Math.abs(physical.x / scaleFactor - monitor.x) <= 2 &&
      Math.abs(physical.y / scaleFactor - monitor.y) <= 2 &&
      Math.abs(physical.width / scaleFactor - monitor.width) <= 2 &&
      Math.abs(physical.height / scaleFactor - monitor.height) <= 2,
  );

export type PlaceWindow = {
  show(): void;
  focus(): void;
  destroy(): void;
  isDestroyed(): boolean;
  on(event: string, listener: () => void): unknown;
  webContents: object;
};

export function placement<W extends PlaceWindow>(options: {
  displays: () => PlaceDisplay[];
  screen: Pick<Electron.Screen, "on" | "removeListener">;
  askMonitor: (receive: (monitor: OverlayMonitor | null) => void) => () => void;
  create: (bounds: Rect) => W;
  live: () => boolean;
  changed: (state: PlaceState) => void;
  /** Devuelve el foco al Hub. */
  refocus: () => void;
}) {
  let current:
    | {
        window: W;
        display: number;
        painted: boolean;
        watchdog: ReturnType<typeof setTimeout>;
        release?: () => void;
      }
    | undefined;
  let opening: Promise<PlaceOpen> | undefined;

  function close(reason: PlaceEnd) {
    const open = current;
    if (!open) return;
    current = undefined;
    clearTimeout(open.watchdog);
    options.screen.removeListener("display-removed", removed);
    options.screen.removeListener("display-metrics-changed", changed);
    open.release?.();
    if (!open.window.isDestroyed()) open.window.destroy();
    options.changed({ open: false, reason });
    // Si se ha salido a pista, el foco es del juego.
    if (reason !== "live") options.refocus();
  }
  const removed = (_event: unknown, display: { id: number }) => {
    if (display.id === current?.display) close("monitor");
  };
  const changed = (
    _event: unknown,
    display: { id: number },
    metrics: string[],
  ) => {
    if (
      display.id === current?.display &&
      metrics.some((metric) =>
        ["bounds", "scaleFactor", "rotation"].includes(metric),
      )
    )
      close("monitor");
  };

  function monitor(): Promise<OverlayMonitor | null> {
    return new Promise((resolve) => {
      let cancel = () => {};
      const finish = (value: OverlayMonitor | null) => {
        clearTimeout(timer);
        cancel();
        resolve(value);
      };
      const timer = setTimeout(finish, MONITOR_TIMEOUT_MS, null);
      cancel = options.askMonitor(finish);
    });
  }

  async function start(): Promise<PlaceOpen> {
    if (options.live()) return "live";
    const found = await monitor();
    // La pista puede haber llegado mientras el núcleo contestaba.
    if (options.live()) return "live";
    const display = found && matchDisplay(found, options.displays());
    if (!display) return "noMonitor";
    let window: W;
    try {
      window = options.create(display.bounds);
    } catch {
      return "failed";
    }
    current = {
      window,
      display: display.id,
      painted: false,
      watchdog: setTimeout(close, PLACE_TIMEOUT_MS, "failed"),
    };
    const inside = window.webContents as unknown as NodeJS.EventEmitter;
    const failed = () => {
      if (current?.window === window) close("failed");
    };
    inside.on("render-process-gone", failed);
    inside.on("unresponsive", failed);
    inside.on("did-fail-load", (_event, code, _text, _url, mainFrame) => {
      if (mainFrame && code !== -3) failed();
    });
    // Alt+F4 o el sistema: es un cierre pedido.
    window.on("closed", () => {
      if (current?.window === window) close("done");
    });
    options.screen.on("display-removed", removed);
    options.screen.on("display-metrics-changed", changed);
    options.changed({ open: true });
    return "opened";
  }

  return {
    open(): Promise<PlaceOpen> {
      if (current) {
        current.window.focus();
        return Promise.resolve("opened" as const);
      }
      opening ??= start().finally(() => {
        opening = undefined;
      });
      return opening;
    },
    close,
    /** La ventana abierta; para saber quién envía. */
    window: () => current?.window,
    /** Se ha pintado: se enseña y empieza a mandar el latido. */
    ready() {
      if (!current || current.painted) return;
      if (options.live()) return close("live");
      current.painted = true;
      current.window.show();
      current.window.focus();
      this.beat();
    },
    beat() {
      // Antes de pintarse el plazo no se alarga.
      if (!current?.painted) return;
      clearTimeout(current.watchdog);
      current.watchdog = setTimeout(close, PLACE_TIMEOUT_MS, "failed");
    },
    /** Lo que hay que soltar al cerrar (el canal con el núcleo). */
    holds(release: () => void) {
      if (current) current.release = release;
      else release();
    },
  };
}

/* El canal de la ventana de colocar con el núcleo. */

/** Sus peticiones viajan desplazadas para no chocar con las del Hub. */
const OFFSET = 0x4000_0000;
export const isPlaceId = (id: number) => id >= OFFSET && id < OFFSET * 2;
/** Lo único que puede pedir: leer, mover, deshacer y rehacer. */
const methods: readonly Request["method"][] = [
  "studio.get",
  "studio.geometry",
  "studio.undo",
  "studio.redo",
];
const topics: readonly Topic[] = ["studio", "core"];
export type Owner = "hub" | "place";

/**
 * El núcleo tiene una sola suscripción por tema para las dos ventanas: solo se
 * le da de baja cuando ya no lo quiere ninguna.
 */
export function sharedTopics() {
  const wanted: Record<Owner, Set<string>> = {
    hub: new Set(),
    place: new Set(),
  };
  return {
    /** true si el mensaje debe llegar al núcleo. */
    pass(owner: Owner, message: UiToHost): boolean {
      if (message.kind === "subscribe") wanted[owner].add(message.topic);
      if (message.kind !== "unsubscribe") return true;
      wanted[owner].delete(message.topic);
      return !wanted[owner === "hub" ? "place" : "hub"].has(message.topic);
    },
    /** Da de baja todo lo de una ventana que se va. */
    drop(owner: Owner, send: (message: UiToHost) => void) {
      for (const topic of [...wanted[owner]] as Topic[]) {
        const message = { kind: "unsubscribe", topic } as const;
        if (this.pass(owner, message)) send(message);
      }
    },
  };
}

type Port = {
  postMessage(message: unknown): void;
  on(event: "message", listener: (event: { data: unknown }) => void): unknown;
  start(): void;
  close(): void;
};

export function placeRelay(options: {
  port: Port;
  send: (message: UiToHost) => void;
  listen: (receive: (message: HostToUi) => void) => () => void;
  shared: ReturnType<typeof sharedTopics>;
}) {
  const { port, shared } = options;
  let alive = true;
  const unsubscribe = options.listen((message) => {
    if ("id" in message) {
      if (isPlaceId(message.id))
        port.postMessage({ ...message, id: message.id - OFFSET });
    } else if (
      message.kind === "event" &&
      (topics as readonly string[]).includes(message.event.topic)
    )
      port.postMessage(message);
  });
  port.on("message", ({ data }) => {
    if (!alive || !isRendererMessage(data) || !bounded(data)) return;
    if (data.kind === "request") {
      if (methods.includes(data.request.method) && data.id < OFFSET)
        options.send({ ...data, id: data.id + OFFSET });
      else
        port.postMessage({
          kind: "failure",
          id: data.id,
          error: { kind: "io" },
        });
    } else if (
      (data.kind === "subscribe" || data.kind === "unsubscribe") &&
      topics.includes(data.topic) &&
      shared.pass("place", data)
    )
      options.send(data);
  });
  port.start();
  return () => {
    if (!alive) return;
    alive = false;
    unsubscribe();
    port.close();
    shared.drop("place", options.send);
  };
}
