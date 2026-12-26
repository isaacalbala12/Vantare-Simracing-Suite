import { connect } from "node:net";
import { app } from "electron";
import type { HostToUi, UiToHost } from "../contract/generated/contract";
import {
  invalidReplyLog,
  invalidResponseFailure,
  readReplyEnvelope,
} from "../contract/local-failure";
import type { ObsStatus } from "../contract/obs-bridge";
import {
  bounded,
  FRAME_LIMIT,
  isHostMessage,
  isUiMessage,
} from "../contract/validation";
import { exact, record } from "../contract/validation-common";
import { createMockHostWithTrustedReview, helloForScene } from "./mock-host";
import type { OverlayMonitor } from "./place";
import { mockAllowed } from "./security";
export type Hello = Extract<HostToUi, { kind: "hello" }>;
export interface HostLink {
  hello: Promise<Hello>;
  send: (value: UiToHost, flushed?: () => void) => void;
  listen: (receive: (value: HostToUi) => void) => () => void;
  /**
   * Pregunta dónde está LMU y avisa a quien pregunta. La ruta no pasa por
   * `listen`: así no hay forma de que llegue a la pantalla.
   */
  askPhotosFolder: (receive: (path: string | null) => void) => () => void;
  /** Igual, para el monitor del lienzo: solo lo usa la ventana de colocar. */
  askOverlayMonitor: (
    receive: (monitor: OverlayMonitor | null) => void,
  ) => () => void;
  /** Si la ventana de «Publicar en OBS» está abierta. */
  askObsStatus: (receive: (status: ObsStatus | null) => void) => () => void;
  close: () => void;
}
const obsAnswer = (
  value: unknown,
): value is { kind: "studioObs" } & ObsStatus =>
  record(value) &&
  value.kind === "studioObs" &&
  exact(value, ["kind", "running", "engine"]) &&
  typeof value.running === "boolean" &&
  typeof value.engine === "boolean";
const folderAnswer = (
  value: unknown,
): value is { kind: "photosFolder"; path: string | null } =>
  record(value) &&
  value.kind === "photosFolder" &&
  exact(value, ["kind", "path"]) &&
  (value.path === null ||
    (typeof value.path === "string" && value.path.length <= 32767));
const monitorAnswer = (
  value: unknown,
): value is { kind: "studioMonitor"; monitor: OverlayMonitor | null } =>
  record(value) &&
  value.kind === "studioMonitor" &&
  exact(value, ["kind", "monitor"]) &&
  (value.monitor === null ||
    (record(value.monitor) &&
      exact(value.monitor, ["x", "y", "width", "height"]) &&
      Object.values(value.monitor).every(Number.isFinite)));
export function createHost(): HostLink {
  const listeners = new Set<(value: HostToUi) => void>();
  const emit = (value: HostToUi) => {
    for (const receive of listeners) receive(value);
  };
  if (process.env.VANTARE_HUB_HOST === "mock" && mockAllowed(app.isPackaged)) {
    const mockReply = createMockHostWithTrustedReview(
      process.env.VANTARE_HUB_SCENE,
      (message) => queueMicrotask(() => emit(message)),
    );
    return {
      hello: Promise.resolve(helloForScene(process.env.VANTARE_HUB_SCENE)),
      send: (message, flushed) => {
        const reply =
          message.kind === "reviewContentRequest" ||
          message.kind === "reviewDecision"
            ? mockReply.trusted(message)
            : mockReply(message);
        if (reply) queueMicrotask(() => emit(reply));
        if (flushed) queueMicrotask(flushed);
      },
      listen: (receive) => {
        listeners.add(receive);
        return () => listeners.delete(receive);
      },
      askPhotosFolder: (receive) => {
        const timer = setTimeout(receive, 0, null);
        return () => clearTimeout(timer);
      },
      // El monitor de mentira: el principal a 1920 × 1080 y sin escala.
      askOverlayMonitor: (receive) => {
        const timer = setTimeout(receive, 0, {
          x: 0,
          y: 0,
          width: 1920,
          height: 1080,
        });
        return () => clearTimeout(timer);
      },
      // Sin núcleo de mentira que abra ventanas: se dice que no está.
      askObsStatus: (receive) => {
        const timer = setTimeout(receive, 0, { running: false, engine: true });
        return () => clearTimeout(timer);
      },
      close: () => listeners.clear(),
    };
  }
  const name = process.env.VANTARE_HUB_PIPE,
    token = process.env.VANTARE_HUB_TOKEN;
  delete process.env.VANTARE_HUB_PIPE;
  delete process.env.VANTARE_HUB_TOKEN;
  if (
    !name ||
    !/^vantare-hub-ui-[0-9a-f]{64}$/.test(name) ||
    !token ||
    !/^[0-9a-f]{64}$/.test(token)
  )
    throw new Error("Host bootstrap unavailable");
  const folderListeners = new Set<(path: string | null) => void>();
  const monitorListeners = new Set<(monitor: OverlayMonitor | null) => void>();
  const obsListeners = new Set<(status: ObsStatus | null) => void>();
  const socket = connect(`\\\\.\\pipe\\${name}`);
  let pending = Buffer.alloc(0);
  let settled = false;
  const logInvalid = invalidReplyLog();
  let acceptHello: (value: Hello) => void = () => {};
  let rejectHello: (error: Error) => void = () => {};
  const hello = new Promise<Hello>((accept, reject) => {
    acceptHello = accept;
    rejectHello = reject;
  });
  const timer = setTimeout(() => {
    rejectHello(new Error("Host bootstrap timeout"));
    socket.destroy();
  }, 15000);
  const write = (value: unknown, flushed?: () => void) => {
    const data = Buffer.from(JSON.stringify(value));
    if (data.length > FRAME_LIMIT) throw new Error("Frame exceeds limit");
    const header = Buffer.alloc(4);
    header.writeUInt32LE(data.length);
    socket.write(Buffer.concat([header, data]), flushed);
  };
  socket.once("connect", () => write({ kind: "authenticate", token }));
  socket.on("data", (chunk) => {
    if (typeof chunk === "string") {
      socket.destroy(new Error("Unexpected decoded host stream"));
      return;
    }
    pending = Buffer.concat([pending, chunk]);
    while (pending.length >= 4) {
      const length = pending.readUInt32LE(0);
      if (length === 0 || length > FRAME_LIMIT) {
        socket.destroy(new Error("Invalid host frame"));
        return;
      }
      if (pending.length < length + 4) return;
      let value: unknown;
      try {
        value = JSON.parse(pending.subarray(4, length + 4).toString("utf8"));
      } catch {
        socket.destroy(new Error("Invalid host JSON"));
        return;
      }
      pending = pending.subarray(length + 4);
      if (folderAnswer(value)) {
        for (const receive of folderListeners) receive(value.path);
        continue;
      }
      if (monitorAnswer(value)) {
        for (const receive of monitorListeners) receive(value.monitor);
        continue;
      }
      if (obsAnswer(value)) {
        const { running, engine } = value;
        for (const receive of obsListeners) receive({ running, engine });
        continue;
      }
      if (!isHostMessage(value)) {
        // Well-formed frame and JSON but the content breaks the contract: a
        // fault of this one reply, not of the connection (#2697).
        const kind = record(value) ? value.kind : undefined;
        // Without a handshake, or a close request that may be lost, the session
        // cannot go on: fail the connection as before.
        if ((kind === "hello" && !settled) || kind === "closeRequested") {
          socket.destroy(new Error("Invalid host message"));
          return;
        }
        const envelope = readReplyEnvelope(value);
        // Only the envelope kind and id are logged, never the content.
        logInvalid(
          envelope ? `${envelope.kind} id=${envelope.id}` : "unreadable",
        );
        if (envelope) emit(invalidResponseFailure(envelope.id));
        continue;
      }
      if (value.kind === "hello" && !settled) {
        settled = true;
        clearTimeout(timer);
        acceptHello(value);
      } else emit(value);
    }
  });
  socket.on("error", () => {
    clearTimeout(timer);
    rejectHello(new Error("Host disconnected"));
  });
  socket.once("close", () => {
    clearTimeout(timer);
    rejectHello(new Error("Host disconnected"));
    emit({ kind: "failure", id: 0, error: { kind: "coreUnavailable" } });
  });
  return {
    hello,
    send: (message, flushed) => {
      if (isUiMessage(message) && bounded(message)) write(message, flushed);
    },
    listen: (receive) => {
      listeners.add(receive);
      return () => listeners.delete(receive);
    },
    askPhotosFolder: (receive) => {
      folderListeners.add(receive);
      write({ kind: "photosFolderRequest" });
      return () => {
        folderListeners.delete(receive);
      };
    },
    askOverlayMonitor: (receive) => {
      monitorListeners.add(receive);
      write({ kind: "studioMonitorRequest" });
      return () => {
        monitorListeners.delete(receive);
      };
    },
    askObsStatus: (receive) => {
      obsListeners.add(receive);
      write({ kind: "studioObsRequest" });
      return () => {
        obsListeners.delete(receive);
      };
    },
    close: () => {
      clearTimeout(timer);
      listeners.clear();
      folderListeners.clear();
      monitorListeners.clear();
      obsListeners.clear();
      socket.destroy();
    },
  };
}
