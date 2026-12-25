// Las tres cosas que solo puede hacer Electron o el anfitrión: la carpeta de
// LMU, la ventana oculta de las miniaturas y saber si se está en pista.
import { BrowserWindow } from "electron";
import type { HostToUi, UiToHost } from "../../contract/generated/contract";
import { thumbnailScript } from "./thumbnail-script";

/** Pregunta al anfitrión una vez; lo encontrado vale para toda la sesión. */
export function lmuInstall(host: {
  send: (message: UiToHost) => void;
  listen: (receive: (message: HostToUi) => void) => () => void;
}) {
  let answer: Promise<string | null> | undefined;
  return () => {
    answer ??= new Promise<string | null>((resolve) => {
      const done = (path: string | null) => {
        clearTimeout(timer);
        stop();
        if (path === null) answer = undefined;
        resolve(path);
      };
      const stop = host.listen((message) => {
        if (message.kind === "photosFolder") done(message.path);
      });
      const timer = setTimeout(done, 20_000, null);
      host.send({ kind: "photosFolderRequest" });
    });
    return answer;
  };
}

/** Sigue si hay carrera: por el estado del núcleo o porque el Hub debe cerrarse. */
export function trackWatch(onLive: () => void) {
  let live = false;
  const set = (value: boolean) => {
    live = value;
    if (value) onLive();
  };
  return {
    live: () => live,
    observe(message: HostToUi) {
      if (message.kind === "closeRequested" && message.reason === "live")
        set(true);
      else if (message.kind === "event" && message.event.topic === "core")
        set(message.event.value.live);
      else if (message.kind === "event" && message.event.topic === "simStatus")
        set(message.event.live);
      else if (
        message.kind === "response" &&
        message.result.method === "core.get"
      )
        set(message.result.value.live);
    },
  };
}

/**
 * Una ventana que no se ve, solo para decodificar y encoger sin parar la
 * principal. Se crea al primer encargo y se cierra sola al rato.
 */
export function thumbnailWindow() {
  let window: BrowserWindow | undefined;
  let idle: NodeJS.Timeout | undefined;
  function close() {
    clearTimeout(idle);
    if (window && !window.isDestroyed()) window.destroy();
    window = undefined;
  }
  return {
    close,
    async make(image: Buffer, width: number): Promise<Uint8Array> {
      clearTimeout(idle);
      let timer: NodeJS.Timeout | undefined;
      try {
        if (!window || window.isDestroyed()) {
          window = new BrowserWindow({
            show: false,
            webPreferences: {
              sandbox: true,
              contextIsolation: true,
              nodeIntegration: false,
              devTools: false,
            },
          });
          await window.loadURL("about:blank");
        }
        const result: unknown = await Promise.race([
          window.webContents.executeJavaScript(thumbnailScript(image, width)),
          new Promise((_, reject) => {
            timer = setTimeout(reject, 20_000, new Error("Thumbnail timeout"));
          }),
        ]);
        if (!(result instanceof Uint8Array)) throw new Error("No thumbnail");
        idle = setTimeout(close, 15_000);
        return result;
      } catch (error) {
        close();
        throw error;
      } finally {
        clearTimeout(timer);
      }
    },
  };
}
