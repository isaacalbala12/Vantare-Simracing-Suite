import { join, resolve, sep } from "node:path";
import { pathToFileURL } from "node:url";
import {
  app,
  BrowserWindow,
  clipboard,
  dialog,
  type IpcMainEvent,
  ipcMain,
  Menu,
  MessageChannelMain,
  nativeTheme,
  net,
  protocol,
  screen,
  session,
  shell,
} from "electron";
import { calendarIcsName } from "../contract/generated/calendar";
import type { HostToUi, SettingsView } from "../contract/generated/contract";
import {
  HOST_PROTOCOL_VERSION,
  reportExportName,
} from "../contract/generated/contract";
import {
  launcherReviewChannel,
  reviewTicket,
} from "../contract/launcher-review-bridge";
import { obsChannel } from "../contract/obs-bridge";
import { isPhotosRequest, photosChannel } from "../contract/photos-bridge";
import {
  placeChannel,
  placeMode,
  placeStateChannel,
} from "../contract/place-bridge";
import { bounded, postHostMessageToRenderer } from "../contract/validation";
import { isVersionRequest, versionChannel } from "../contract/version-bridge";
import { es } from "../renderer/i18n/es";
import { appText } from "../renderer/i18n/launcher-apps";
import { fotos } from "../renderer/i18n/photos";
import { paintWindow, resolveTheme, zoomWindow } from "./appearance";
import { calendarExportSession } from "./calendar-export";
import { calendarExportQa } from "./calendar-export-qa";
import { copyLimiter } from "./copy-limit";
import { draftsFile } from "./drafts-file";
import { externalPages, windowOpenGate } from "./external-pages";
import { createHost } from "./host";
import { executablePicker, internalIds } from "./launcher-picker";
import { launcherReview } from "./launcher-review";
import { notificationDelivery } from "./notification-delivery";
import { observeOperationNoticeSafely } from "./operation-notices";
import { lmuInstall, thumbnailWindow, trackWatch } from "./photos/electron";
import { photos } from "./photos/photos";
import { isPlaceId, placement, placeRelay, sharedTopics } from "./place";
import { reportExportSession } from "./report-export";
import {
  assetPath,
  CSP,
  developmentUrl,
  fitWindow,
  hasDebuggerArguments,
  isRendererMessage,
  mockAllowed,
  navigationAllowed,
  QA_DRIVER,
  requireDataDirectory,
  webPreferences,
} from "./security";
import { strategyFilePicker } from "./strategy-file-picker";
import { HOST_BACKGROUND_ID } from "./transport-ids";
import { versionRequest } from "./version-info";
import { bindWindowControls } from "./window-controls";

const openPublicPage = externalPages((url) => shell.openExternal(url));

protocol.registerSchemesAsPrivileged([
  {
    scheme: "app",
    privileges: { standard: true, secure: true, supportFetchAPI: true },
  },
]);
async function start() {
  if (app.isPackaged && !QA_DRIVER && hasDebuggerArguments(process.argv)) {
    app.commandLine.removeSwitch("remote-debugging-port");
    app.commandLine.removeSwitch("remote-debugging-pipe");
    console.error(
      "Hub initialization rejected: debugging disabled in distribution",
    );
    app.exit(1);
    return;
  }
  const dataDir = requireDataDirectory(process.env.VANTARE_HUB_DATA_DIR);
  app.setPath("userData", join(dataDir, "hub-ui"));
  app.setPath("sessionData", join(dataDir, "hub-ui"));
  if (!app.requestSingleInstanceLock()) {
    app.quit();
    return;
  }
  let window: BrowserWindow | undefined;
  let windowReady = false;
  let activateWhenReady = false;
  app.on("second-instance", () => {
    if (!windowReady) {
      activateWhenReady = true;
      return;
    }
    if (!window || window.isDestroyed()) return;
    if (window.isMinimized()) window.restore();
    window.focus();
  });
  app.on("window-all-closed", () => app.quit());
  await app.whenReady();
  const host = createHost();
  const drafts = draftsFile(join(dataDir, "hub-ui"));
  drafts.purge();
  const hello = await host.hello;
  const compatible = hello.version === HOST_PROTOCOL_VERSION;
  if (compatible) host.send({ kind: "hello", version: HOST_PROTOCOL_VERSION });
  const renderer = resolve(import.meta.dirname, "../renderer");
  const thumbnails = thumbnailWindow();
  const track = trackWatch(thumbnails.close);
  let photosParent: BrowserWindow | undefined;
  const hubPhotos = photos({
    directory: join(dataDir, "hub-ui"),
    lmuInstall: lmuInstall(host),
    pickDirectory: async () => {
      if (!photosParent || photosParent.isDestroyed()) return undefined;
      const picked = await dialog.showOpenDialog(photosParent, {
        title: fotos.otherFolder,
        properties: ["openDirectory"],
      });
      return picked.canceled ? undefined : picked.filePaths[0];
    },
    thumbnail: thumbnails.make,
    paused: track.live,
  });
  const serveApp = async (request: Request) => {
    if (request.url.startsWith("app://hub/foto/"))
      return hubPhotos.serve(request.url);
    const relative = assetPath(request.url);
    if (!relative) return new Response(null, { status: 403 });
    const file = resolve(renderer, relative);
    if (!file.startsWith(renderer + sep))
      return new Response(null, { status: 403 });
    try {
      const response = await net.fetch(pathToFileURL(file).href);
      const headers = new Headers(response.headers);
      headers.set("Content-Security-Policy", CSP);
      return new Response(response.body, {
        status: response.status,
        headers,
      });
    } catch {
      return new Response(null, { status: 404 });
    }
  };
  protocol.handle("app", serveApp);
  // La ventana de colocar va en su propia partición: el zoom de Chromium es por
  // origen y sesión, y el del Hub la sacaría de la escala 1:1.
  const placeSession = session.fromPartition(placeMode);
  placeSession.protocol.handle("app", serveApp);
  for (const each of [session.defaultSession, placeSession]) {
    each.setPermissionRequestHandler((_contents, _permission, callback) =>
      callback(false),
    );
    each.setPermissionCheckHandler(() => false);
  }
  Menu.setApplicationMenu(null);
  nativeTheme.themeSource = hello.theme.scheme;
  const colors = resolveTheme(hello.theme);
  window = new BrowserWindow({
    ...fitWindow(hello.window, screen.getPrimaryDisplay().workAreaSize),
    show: false,
    backgroundColor: colors["bg-window"],
    title: "Vantare · Hub",
    frame: false,
    webPreferences: webPreferences(
      join(import.meta.dirname, "../preload/index.cjs"),
      !app.isPackaged,
    ),
  });
  const currentWindow = window;
  photosParent = currentWindow;
  // Sin la ventana principal, la oculta no puede mantener vivo el Hub.
  currentWindow.once("closed", thumbnails.close);
  const contents = currentWindow.webContents;
  let settings: SettingsView | undefined;
  const repaint = () => {
    if (window)
      paintWindow(
        window,
        settings ? settings.appearance : hello.theme,
        settings?.zoom ?? hello.window.zoom,
      );
  };
  const resize = () =>
    zoomWindow(currentWindow, settings?.zoom ?? hello.window.zoom);
  repaint();
  currentWindow.on("resize", resize);
  nativeTheme.on("updated", repaint);
  const devUrl = !app.isPackaged
    ? developmentUrl(process.env.ELECTRON_RENDERER_URL)
    : undefined;
  const allowed = (value: string) => navigationAllowed(value, devUrl);
  const review = launcherReview(
    async (options) =>
      (await dialog.showMessageBox(currentWindow, options)).response,
    (message) => host.send(message),
  );
  const denyNavigation = (event: Electron.Event, url: string) => {
    if (!allowed(url)) {
      event.preventDefault();
      if (QA_DRIVER) console.error("HUB_QA_NAVIGATION_BLOCKED");
    }
  };
  contents.on("will-navigate", denyNavigation);
  contents.on("will-redirect", denyNavigation);
  contents.on("render-process-gone", (_event, details) => {
    console.error("Hub renderer stopped:", details.reason, details.exitCode);
    app.exit(1);
  });
  contents.on("did-fail-load", (_event, code, description, _url, mainFrame) => {
    if (!mainFrame || code === -3) return;
    console.error("Hub document failed:", code, description);
    app.exit(1);
  });
  contents.setWindowOpenHandler(windowOpenGate(openPublicPage));
  let disconnect: (() => void) | undefined;
  // `ready` lets the launcher confirm an updated generation and retire the
  // previous one (#2785). A first paint, or providers connected to the host,
  // may still be a bundle whose content fails to mount: wait for the trusted
  // main frame to report its first real screen (see HubMounted for which, and
  // for the Shell case it does not cover). Sent once; a navigation forgets the
  // previous page's signals.
  let painted = false,
    connected = false,
    mounted = false,
    acknowledged = false;
  const acknowledge = () => {
    if (!compatible || !painted || !connected || !mounted || acknowledged)
      return;
    acknowledged = true;
    host.send({ kind: "ready" });
  };
  const removeReview = host.listen(review.receive);
  // Un cierre pedido (Alt+F4) antes de que la interfaz conecte se guarda para
  // ella: el host solo lo pide una vez.
  let missedClose: HostToUi | undefined;
  const removeMissedClose = host.listen((message) => {
    if (message.kind === "closeRequested" && !disconnect) missedClose = message;
  });
  // The same closed QA bootstrap as createHost; captures never emit OS notices.
  const notices = notificationDelivery({
    mockRequested: process.env.VANTARE_HUB_HOST === "mock",
    mockAllowed: mockAllowed(app.isPackaged),
    qa: QA_DRIVER,
  });
  const calendarNotices = notices.calendar;
  const removeHostFailure = host.listen((message) => {
    track.observe(message);
    if (track.live()) place.close("live");
    else if (message.kind === "closeRequested") place.close("done");
    if (!currentWindow.isDestroyed())
      observeOperationNoticeSafely(notices.operations, message);
    if (
      message.kind === "event" &&
      message.event.topic === "calendarNotice" &&
      !currentWindow.isDestroyed()
    )
      calendarNotices.receive(message.event.value);
    if (
      message.kind === "response" &&
      (message.result.method === "settings.get" ||
        message.result.method === "settings.update" ||
        message.result.method === "settings.retry" ||
        message.result.method === "settings.discard")
    ) {
      settings = message.result.value;
      repaint();
    }
    if (message.kind === "failure" && message.error.kind === "conflict") {
      settings = message.error.current;
      repaint();
    }
    if (
      message.kind === "failure" &&
      message.id === 0 &&
      message.error.kind === "coreUnavailable"
    )
      window?.destroy();
  });
  // Muere con el Hub: si no, mantendría viva la aplicación.
  currentWindow.once("closed", () => place.close("done"));
  contents.once("destroyed", () => {
    place.close("done");
    ipcMain.removeHandler(placeChannel);
    currentWindow.removeListener("resize", resize);
    nativeTheme.removeListener("updated", repaint);
    disconnect?.();
    ipcMain.removeListener("vantare:connect", connectRenderer);
    ipcMain.removeListener("vantare:mounted", contentMounted);
    ipcMain.removeHandler(launcherReviewChannel);
    ipcMain.removeHandler(photosChannel);
    ipcMain.removeHandler(obsChannel);
    ipcMain.removeHandler(versionChannel);
    thumbnails.close();
    removeReview();
    removeMissedClose();
    removeHostFailure();
    calendarNotices.close();
    notices.operations.close();
    host.close();
  });
  window.on("close", (event) => {
    if (!compatible) return;
    event.preventDefault();
    host.send({
      kind: "request",
      id: 0,
      request: { method: "window.close" },
    });
  });
  const shared = sharedTopics();
  const place = placement<BrowserWindow>({
    displays: () =>
      screen.getAllDisplays().map((display) => ({
        id: display.id,
        bounds: display.bounds,
        scaleFactor: display.scaleFactor,
        physical: screen.dipToScreenRect(null, display.bounds),
      })),
    screen,
    askMonitor: host.askOverlayMonitor,
    create: createPlaceWindow,
    live: track.live,
    changed: (state) => {
      if (!contents.isDestroyed()) contents.send(placeStateChannel, state);
    },
    refocus: () => {
      if (!currentWindow.isDestroyed() && !currentWindow.isMinimized())
        currentWindow.focus();
    },
  });
  function createPlaceWindow(bounds: Electron.Rectangle) {
    const preferences = webPreferences(
      join(import.meta.dirname, "../preload/index.cjs"),
      !app.isPackaged,
    );
    const created = new BrowserWindow({
      ...bounds,
      show: false,
      title: "Vantare · Hub",
      frame: false,
      transparent: true,
      backgroundColor: "#00000000",
      hasShadow: false,
      resizable: false,
      movable: false,
      minimizable: false,
      maximizable: false,
      fullscreenable: false,
      skipTaskbar: true,
      webPreferences: { ...preferences, partition: placeMode },
    });
    created.setAlwaysOnTop(true, "screen-saver");
    // Con escalas distintas por monitor, Windows ajusta a la segunda.
    created.setBounds(bounds);
    created.setBounds(bounds);
    const inside = created.webContents;
    inside.on("will-navigate", denyNavigation);
    inside.on("will-redirect", denyNavigation);
    inside.setWindowOpenHandler(() => ({ action: "deny" }));
    const url = new URL(devUrl ?? "app://hub/");
    url.searchParams.set("modo", placeMode);
    void created.loadURL(url.href).catch(() => place.close("failed"));
    return created;
  }
  const pickerIds = internalIds();
  const pickStrategyFile = strategyFilePicker(
    async (mode, suggestedName) => {
      if (!window || window.isDestroyed())
        throw new Error("Window unavailable");
      if (mode === "export") {
        // the host chose the suggestion (a plain name); Windows asks before it
        // replaces a file that exists
        const picked = await dialog.showSaveDialog(window, {
          title: "Guardar el plan como hoja de cálculo",
          defaultPath: suggestedName,
          filters: [{ name: "Hoja de cálculo (CSV)", extensions: ["csv"] }],
        });
        return picked.canceled ? undefined : picked.filePath;
      }
      const filters = [{ name: "JSON", extensions: ["json"] }];
      if (mode === "open") {
        const picked = await dialog.showOpenDialog(window, {
          title: "Abrir otro archivo de estrategia",
          properties: ["openFile"],
          filters,
        });
        return picked.canceled ? undefined : picked.filePaths[0];
      }
      const picked = await dialog.showSaveDialog(window, {
        title: "Guardar estrategia como",
        defaultPath: "estrategia.json",
        filters,
      });
      return picked.canceled ? undefined : picked.filePath;
    },
    (message) => host.send(message),
    Date.now,
    pickerIds,
  );
  const pickExecutable = executablePicker(
    async () => {
      if (!window || window.isDestroyed())
        throw new Error("Window unavailable");
      const picked = await dialog.showOpenDialog(window, {
        title: appText.dialogTitle,
        properties: ["openFile"],
        filters: [{ name: appText.dialogFilter, extensions: ["exe"] }],
      });
      return picked.canceled ? undefined : picked.filePaths[0];
    },
    (message) => host.send(message),
    Date.now,
    pickerIds,
  );
  function trustedFrame(
    event: IpcMainEvent | Electron.IpcMainInvokeEvent,
    from: Electron.WebContents | undefined = contents,
  ) {
    const frame = event.senderFrame;
    return from &&
      !from.isDestroyed() &&
      frame &&
      !frame.isDestroyed() &&
      !frame.detached &&
      event.sender === from &&
      frame === from.mainFrame &&
      allowed(frame.url)
      ? frame
      : undefined;
  }
  const placeContents = () => place.window()?.webContents;
  // La ventana de colocar recibe su propio canal, con lo justo.
  const connectPlace = (event: IpcMainEvent) => {
    const frame = placeContents() && trustedFrame(event, placeContents());
    if (!frame || !compatible) return;
    const { port1, port2 } = new MessageChannelMain();
    const release = placeRelay({
      port: port1,
      send: host.send,
      listen: host.listen,
      shared,
    });
    place.holds(release);
    frame.postMessage("vantare:port", null, [port2]);
    port1.postMessage(
      settings
        ? {
            ...hello,
            theme: {
              ...hello.theme,
              palette: settings.appearance.palette,
              scheme: settings.appearance.scheme,
            },
          }
        : hello,
    );
  };
  const connectRenderer = (event: IpcMainEvent) => {
    const frame = trustedFrame(event);
    if (!frame) return connectPlace(event);
    disconnect?.();
    const { port1, port2 } = new MessageChannelMain();
    let portAlive = true;
    // the requests whose answer carries a text that main puts on the clipboard
    const copies = new Map<number, "diagnostics.copy" | "strategy.export">();
    // one copy of the plan to the clipboard per second
    const planCopies = copyLimiter();
    const reportExport = reportExportSession(async () => {
      if (!window || window.isDestroyed()) return undefined;
      const result = await dialog.showSaveDialog(window, {
        defaultPath: reportExportName,
        filters: [{ name: "JSON", extensions: ["json"] }],
      });
      return result.canceled ? undefined : result.filePath;
    });
    const calendarQa = calendarExportQa(
      QA_DRIVER,
      process.env.VANTARE_HUB_HOST,
      process.env.VANTARE_HUB_SCENE,
      dataDir,
    );
    const calendarExport = calendarExportSession(
      calendarQa?.pick ??
        (async () => {
          if (!window || window.isDestroyed()) return undefined;
          const result = await dialog.showSaveDialog(window, {
            defaultPath: calendarIcsName,
            filters: [{ name: "iCalendar", extensions: ["ics"] }],
          });
          return result.canceled ? undefined : result.filePath;
        }),
      undefined,
      calendarQa?.now,
    );
    const unsubscribe = host.listen((message) => {
      if (
        "id" in message &&
        (message.id === HOST_BACKGROUND_ID || isPlaceId(message.id))
      )
        return;
      const observed = calendarNotices.observe(message);
      if (!observed) return;
      message = observed;
      if (pickStrategyFile.receive(message)) return;
      if (pickExecutable.receive(message)) return;
      message = reportExport.observe(message);
      message = calendarExport.observe(message);
      if (message.kind === "response" && copies.has(message.id)) {
        const method = copies.get(message.id);
        copies.delete(message.id);
        const result = message.result;
        try {
          if (result.method !== method) throw new Error("Unexpected answer");
          if (result.method === "diagnostics.copy")
            clipboard.writeText(result.text);
          else if (result.method === "strategy.export")
            clipboard.writeText(result.value.text);
        } catch {
          port1.postMessage({
            kind: "failure",
            id: message.id,
            error: { kind: "io" },
          });
          return;
        }
      }
      if (message.kind === "failure") copies.delete(message.id);
      postHostMessageToRenderer(message, (forward) =>
        port1.postMessage(forward),
      );
    });
    const controls = bindWindowControls(
      currentWindow,
      (message) => {
        if (!portAlive) return;
        try {
          port1.postMessage(message);
        } catch {
          dispose();
        }
      },
      compatible,
    );
    function dispose() {
      if (!portAlive) return;
      portAlive = false;
      if (disconnect === dispose) disconnect = undefined;
      controls.dispose();
      review.invalidate();
      unsubscribe();
      pickExecutable.cancel();
      pickStrategyFile.cancel();
      port1.close();
      shared.drop("hub", host.send);
      copies.clear();
      reportExport.close();
      calendarExport.close();
    }
    disconnect = dispose;
    port1.once("close", dispose);
    port1.on("message", ({ data }: { data: unknown }) => {
      // los borradores se quedan aquí: nunca llegan al anfitrión
      if (drafts.receive(data, (answer) => port1.postMessage(answer))) return;
      if (!isRendererMessage(data) || !bounded(data)) return;
      if (
        QA_DRIVER &&
        data.kind === "request" &&
        data.request.method === "window.close"
      )
        console.error("HUB_QA_CLOSE_REQUESTED");
      if (controls.dispatch(data)) return;
      if (!compatible) return;
      if (
        data.kind === "request" &&
        data.request.method === "launcher.resident.reviewOpen"
      ) {
        if (review.expect(data.id, data.request.target)) host.send(data);
        else
          port1.postMessage({
            kind: "failure",
            id: data.id,
            error: { kind: "busy" },
          });
        return;
      }
      if (
        data.kind === "request" &&
        data.request.method === "strategy.pickFile"
      ) {
        pickStrategyFile.request(
          data.id,
          data.request.mode,
          data.request.revision,
          (message) => port1.postMessage(message),
          () => portAlive,
        );
        return;
      }
      if (
        data.kind === "request" &&
        data.request.method === "strategy.exportFile"
      ) {
        pickStrategyFile.requestExport(
          data.id,
          data.request.revision,
          data.request.target,
          (message) => port1.postMessage(message),
          () => portAlive,
        );
        return;
      }
      if (
        data.kind === "request" &&
        data.request.method === "launcher.app.pick"
      ) {
        pickExecutable.request(
          data.id,
          data.request.id,
          (message) => port1.postMessage(message),
          () => portAlive,
        );
        return;
      }
      if (
        data.kind === "request" &&
        data.request.method === "report.localPrepare"
      ) {
        if (!reportExport.expect(data.id)) {
          port1.postMessage({
            kind: "failure",
            id: data.id,
            error: { kind: "busy" },
          });
          return;
        }
      }
      if (
        data.kind === "request" &&
        data.request.method === "report.localExport"
      ) {
        void reportExport.export(data.request.preparedHash).then((outcome) => {
          if (!portAlive) return;
          port1.postMessage(
            "error" in outcome
              ? { kind: "failure", id: data.id, error: outcome.error }
              : {
                  kind: "response",
                  id: data.id,
                  result: {
                    method: "report.localExport",
                    status: outcome.status,
                  },
                },
          );
        });
        return;
      }
      if (
        data.kind === "request" &&
        data.request.method === "calendar.icsPrepare"
      ) {
        if (!calendarExport.expect(data.id)) {
          port1.postMessage({
            kind: "failure",
            id: data.id,
            error: { kind: "busy" },
          });
          return;
        }
      }
      if (
        data.kind === "request" &&
        (data.request.method === "calendar.icsExport" ||
          data.request.method === "calendar.icsReplace")
      ) {
        const method = data.request.method;
        const result =
          data.request.method === "calendar.icsExport"
            ? calendarExport.export(data.request.preparedHash)
            : calendarExport.replace(
                data.request.confirmationId,
                data.request.replace,
              );
        void result.then((outcome) => {
          if (!portAlive) return;
          port1.postMessage(
            "error" in outcome
              ? { kind: "failure", id: data.id, error: outcome.error }
              : {
                  kind: "response",
                  id: data.id,
                  result: {
                    method,
                    ...outcome,
                  },
                },
          );
        });
        return;
      }
      if (
        data.kind === "request" &&
        (data.request.method === "privacy.policy" ||
          data.request.method === "onboarding.prices")
      ) {
        const method = data.request.method;
        void openPublicPage(method).then((accepted) => {
          if (portAlive)
            port1.postMessage({
              kind: "response",
              id: data.id,
              result: { method, accepted },
            });
        });
        return;
      }
      if (
        data.kind === "request" &&
        data.request.method === "notifications.test"
      ) {
        port1.postMessage({
          kind: "response",
          id: data.id,
          result: {
            method: "notifications.test",
            accepted: notices.test(settings),
          },
        });
        return;
      }
      if (data.kind === "request" && data.request.method === "diagnostics.copy")
        copies.set(data.id, "diagnostics.copy");
      // the plan as text goes to the clipboard from here, like the report
      if (
        data.kind === "request" &&
        data.request.method === "strategy.export"
      ) {
        if (!planCopies.allow()) {
          port1.postMessage({
            kind: "failure",
            id: data.id,
            error: { kind: "busy" },
          });
          return;
        }
        copies.set(data.id, "strategy.export");
      }
      if (QA_DRIVER && data.kind === "closeAnswer" && !data.allow)
        console.error("HUB_QA_CLOSE_BLOCKED");
      if (QA_DRIVER && data.kind === "closeAnswer" && data.allow)
        console.error("HUB_QA_CLOSE_ALLOWED");
      if (data.kind === "closeAnswer" && data.allow)
        host.send(data, () => window?.destroy());
      else if (shared.pass("hub", data)) host.send(data);
    });
    port1.start();
    try {
      frame.postMessage("vantare:port", null, [port2]);
      port1.postMessage(hello);
      if (missedClose) port1.postMessage(missedClose);
      missedClose = undefined;
      connected = true;
      acknowledge();
    } catch {
      disconnect?.();
    }
  };
  ipcMain.on("vantare:connect", connectRenderer);
  const contentMounted = (event: IpcMainEvent) => {
    if (!trustedFrame(event)) return;
    mounted = true;
    acknowledge();
  };
  ipcMain.on("vantare:mounted", contentMounted);
  ipcMain.handle(launcherReviewChannel, (event, ...args: unknown[]) => {
    const ticket = reviewTicket(args);
    return compatible && disconnect && trustedFrame(event) && ticket
      ? review.open(ticket)
      : "unavailable";
  });
  ipcMain.handle(photosChannel, (event, message: unknown) =>
    trustedFrame(event) && isPhotosRequest(message)
      ? hubPhotos.request(message)
      : null,
  );
  ipcMain.handle(versionChannel, (event, message: unknown) =>
    trustedFrame(event) && isVersionRequest(message)
      ? versionRequest(
          message,
          process.env.VANTARE_BETA_ROOT,
          process.execPath,
        ).catch(() => null)
      : null,
  );
  ipcMain.handle(obsChannel, (event) =>
    trustedFrame(event) && compatible
      ? new Promise((resolve) => {
          const done = (status: unknown) => {
            clearTimeout(timer);
            release();
            resolve(status);
          };
          const timer = setTimeout(done, 2000, null);
          const release = host.askObsStatus(done);
        })
      : null,
  );
  ipcMain.handle(placeChannel, (event, command: unknown) => {
    if (trustedFrame(event)) {
      if (command === "open")
        return compatible && disconnect ? place.open() : "failed";
      if (command === "close") place.close("done");
    } else if (placeContents() && trustedFrame(event, placeContents())) {
      if (command === "ready") place.ready();
      else if (command === "beat") place.beat();
      else if (command === "close") place.close("done");
      else if (command === "fail") place.close("failed");
    }
    return null;
  });
  contents.on(
    "did-frame-navigate",
    (_event, _url, _code, _status, mainFrame) => {
      if (mainFrame) {
        disconnect?.();
        disconnect = undefined;
        connected = false;
        mounted = false;
      }
    },
  );
  window.once("ready-to-show", () => {
    if (currentWindow.isDestroyed()) return;
    windowReady = true;
    if (hello.window.minimized && !activateWhenReady) {
      // On Windows minimize() shows a hidden window in its minimized state.
      // Suppress activation during that transition; restore taskbar/focusability
      // afterwards so a later user activation works normally.
      currentWindow.setFocusable(false);
      try {
        currentWindow.minimize();
      } finally {
        if (!currentWindow.isDestroyed()) currentWindow.setFocusable(true);
      }
    } else currentWindow.show();
    painted = true;
    acknowledge();
  });
  if (devUrl) await window.loadURL(devUrl);
  else await window.loadURL("app://hub/");
}
void start().catch((error: unknown) => {
  console.error(
    "Hub initialization failed:",
    error instanceof Error ? error.message : "Unknown initialization failure",
  );
  dialog.showErrorBox(es.startupErrorTitle, es.startupError);
  app.exit(1);
});
