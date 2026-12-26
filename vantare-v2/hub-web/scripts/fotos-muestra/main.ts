// Proceso principal de la muestra: el mismo servidor de fotos, la misma ventana
// oculta, el mismo esquema, CSP y preload que el Hub. Solo cambia la página.
import { join, resolve, sep } from "node:path";
import { pathToFileURL } from "node:url";
import { app, BrowserWindow, ipcMain, net, protocol } from "electron";
import {
  isPhotosRequest,
  photosChannel,
} from "../../src/contract/photos-bridge";
import { thumbnailWindow } from "../../src/main/photos/electron";
import { photos } from "../../src/main/photos/photos";
import { assetPath, CSP, webPreferences } from "../../src/main/security";

const env = (name: string) => process.env[name] as string;
protocol.registerSchemesAsPrivileged([
  {
    scheme: "app",
    privileges: { standard: true, secure: true, supportFetchAPI: true },
  },
]);
app.setPath("userData", join(env("MUESTRA_DATOS"), "hub-ui"));
void app.whenReady().then(async () => {
  const thumbnails = thumbnailWindow();
  const hub = photos({
    directory: join(env("MUESTRA_DATOS"), "hub-ui"),
    lmuInstall: async () => env("MUESTRA_LMU"),
    pickDirectory: async () => env("MUESTRA_OTRA"),
    thumbnail: thumbnails.make,
    paused: () => false,
  });
  const renderer = env("MUESTRA_WEB");
  protocol.handle("app", async (request) => {
    if (request.url.startsWith("app://hub/foto/"))
      return hub.serve(request.url);
    const relative = assetPath(request.url);
    const file = relative ? resolve(renderer, relative) : "";
    if (!file.startsWith(renderer + sep))
      return new Response(null, { status: 403 });
    const response = await net.fetch(pathToFileURL(file).href);
    const headers = new Headers(response.headers);
    headers.set("Content-Security-Policy", CSP);
    return new Response(response.body, { status: response.status, headers });
  });
  ipcMain.handle(photosChannel, (_event, message: unknown) =>
    isPhotosRequest(message) ? hub.request(message) : null,
  );
  const window = new BrowserWindow({
    show: false,
    width: 1420,
    height: 700,
    useContentSize: true,
    webPreferences: webPreferences(env("MUESTRA_PRELOAD"), false),
  });
  window.once("closed", thumbnails.close);
  await window.loadURL("app://hub/index.html");
});
app.on("window-all-closed", () => app.quit());
