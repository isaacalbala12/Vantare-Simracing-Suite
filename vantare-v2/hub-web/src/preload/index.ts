import { contextBridge, ipcRenderer, webFrame } from "electron";
import {
  launcherReviewChannel,
  reviewResult,
  reviewTicket,
} from "../contract/launcher-review-bridge";

import { obsChannel } from "../contract/obs-bridge";
import { isPhotosRequest, photosChannel } from "../contract/photos-bridge";
import {
  type PlaceCommand,
  type PlaceState,
  placeChannel,
  placeStateChannel,
} from "../contract/place-bridge";
import { isVersionRequest, versionChannel } from "../contract/version-bridge";

let connecting = false;
contextBridge.exposeInMainWorld("vantare", {
  platform: process.platform,
  async photos(request: unknown) {
    if (!isPhotosRequest(request)) return null;
    return await ipcRenderer.invoke(photosChannel, request);
  },
  async version(request: unknown) {
    if (!isVersionRequest(request)) return null;
    return await ipcRenderer.invoke(versionChannel, request);
  },
  async reviewTrust(...args: unknown[]) {
    const ticket = reviewTicket(args);
    if (!ticket) return "unavailable";
    try {
      return reviewResult(
        await ipcRenderer.invoke(launcherReviewChannel, ticket),
      );
    } catch {
      // Only a reply from Main can confirm that the decision was sent.
      return "interrupted";
    }
  },
  obs() {
    return ipcRenderer.invoke(obsChannel);
  },
  place(command: PlaceCommand) {
    return ipcRenderer.invoke(placeChannel, command);
  },
  onPlace(receive: (state: PlaceState) => void) {
    const listener = (_event: unknown, state: PlaceState) => receive(state);
    ipcRenderer.on(placeStateChannel, listener);
    return () => {
      ipcRenderer.removeListener(placeStateChannel, listener);
    };
  },
  viewport() {
    // Client area in DIP, excluding Windows' invisible resize frame. The visual
    // viewport retains subpixel precision after Chromium applies page zoom.
    const factor = webFrame.getZoomFactor();
    return {
      width: (window.visualViewport?.width ?? window.innerWidth) * factor,
      height: (window.visualViewport?.height ?? window.innerHeight) * factor,
    };
  },
  mounted() {
    ipcRenderer.send("vantare:mounted");
  },
  connect() {
    if (connecting) return Promise.reject(new Error("Already connected"));
    connecting = true;
    return new Promise<void>((resolve, reject) => {
      const receive = (event: Electron.IpcRendererEvent) => {
        clearTimeout(timer);
        window.postMessage("vantare:port", "*", event.ports);
        resolve();
      };
      const timer = setTimeout(() => {
        ipcRenderer.removeListener("vantare:port", receive);
        connecting = false;
        reject(new Error("Host port unavailable"));
      }, 10000);
      ipcRenderer.once("vantare:port", receive);
      ipcRenderer.send("vantare:connect");
    });
  },
});
