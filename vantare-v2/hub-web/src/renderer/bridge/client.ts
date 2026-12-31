import { isDraftsMessage, type KeptDrafts } from "../../contract/drafts-bridge";
import type {
  CloseReason,
  HostError,
  HostToUi,
  Reply,
  Request,
  Topic,
  UiToHost,
} from "../../contract/generated/contract";
import type { LauncherReviewResult } from "../../contract/launcher-review-bridge";
import {
  invalidReplyLog,
  isInvalidResponseFailure,
  readReplyEnvelope,
} from "../../contract/local-failure";
import { bounded, isHostMessage } from "../../contract/validation";
import {
  type CloseClock,
  type ReportCloseHandler,
  ReportClosePreparation,
  reportCloseMethods,
} from "./report-close";
import { requestDeadline } from "./request-deadlines";

declare const __VANTARE_RENDERER_MOCK__: boolean;
/** Lo único que puede salir mientras el Hub se cierra por salir a pista. */
export const liveSaveMethods = ["draft.save"] as const;
export type Savable = Extract<
  Request,
  { method: (typeof liveSaveMethods)[number] }
>;
export class HostFailure extends Error {
  constructor(readonly detail: HostError) {
    super(detail.kind);
  }
}
// The core answered a request with a reply that breaks the contract.
// Detected by the Hub, so it is not a core failure; `detail` is the generic `io`
// error so screens without a specific message show their generic text.
export class InvalidHostResponse extends HostFailure {
  constructor(
    readonly method: Request["method"],
    readonly requestId: number,
  ) {
    super({ kind: "io" });
  }
}
// Local cancellation of a clean Testing request during Window close, not a core failure.
export class ReportCloseDiscarded extends HostFailure {
  constructor() {
    super({ kind: "busy" });
  }
}
type CloseTask = (vetoable: boolean) => Promise<boolean> | undefined;
/** Lo que como mucho se espera a lo pendiente al cerrar. */
const closeWorkMs = 2000;
/** Desde la bandeja: a los 2 s el anfitrión ya no atiende (hubhost/session.go). */
const ownerGoneWorkMs = 1500;
export type RequestObservation = {
  id: number;
  method: Request["method"];
} & ({ phase: "start" } | { phase: "done"; reply?: Reply; error?: HostError });
export class Client {
  private disposed = false;
  private logInvalid = invalidReplyLog();
  private requestListeners = new Set<(event: RequestObservation) => void>();
  private subscriptions = new Map<Topic, number>();
  observeRequests(receive: (event: RequestObservation) => void) {
    this.requestListeners.add(receive);
    return () => {
      this.requestListeners.delete(receive);
    };
  }
  private observed(event: RequestObservation) {
    for (const receive of this.requestListeners) {
      try {
        receive(event);
      } catch {
        /* Observers must never own request settlement. */
      }
    }
  }
  private sequence = 0;
  /** Hay un cierre pedido y aún sin contestar o ya aceptado. */
  get isClosing() {
    return this.closing;
  }
  private closing = false;
  private closeAnswered = false;
  private closeSequence = 0;
  private closeReason: CloseReason = "window";
  private reportClose: ReportClosePreparation;
  private extraGuards = new Set<
    (reason: CloseReason) => boolean | Promise<boolean>
  >();
  private liveSaves = new Set<() => Savable | undefined>();
  private closeTasks = new Set<CloseTask>();
  /** Deja de esperar a lo pendiente y cierra ya. */
  private skipWork?: () => void;
  private vetoListeners = new Set<(reason: CloseReason) => void>();
  private closeListeners = new Set<
    (reason: CloseReason, allow: boolean) => void
  >();
  private closeGuard?: (reason: CloseReason) => boolean | Promise<boolean>;
  private pending = new Map<
    number,
    {
      method: Request["method"];
      /** De lo que se aplica aunque el Hub se esté cerrando. */
      apply: boolean;
      resolve: (reply: Reply) => void;
      reject: (error: HostFailure) => void;
      timer: ReturnType<typeof setTimeout> | undefined;
      dispose?: () => void;
    }
  >();
  private listeners = new Set<(message: HostToUi) => void>();
  private restores = new Map<string, (drafts: KeptDrafts | null) => void>();
  private constructor(
    private port: MessagePort,
    private cleanup: () => void = () => {},
    private bootstrap?: () => void,
    clock?: CloseClock,
    private review: (ticket: string) => Promise<LauncherReviewResult> = async (
      ticket,
    ) => (await window.vantare?.reviewTrust(ticket)) ?? "unavailable",
  ) {
    this.reportClose = new ReportClosePreparation(clock);
    port.onmessage = ({ data }: MessageEvent<unknown>) => {
      if (isInvalidResponseFailure(data)) {
        this.rejectInvalid(data.id);
        return;
      }
      if (isDraftsMessage(data)) {
        if (data.kind === "drafts.restored") {
          this.restores.get(data.person)?.(data.drafts);
          this.restores.delete(data.person);
        }
        return;
      }
      if (!isHostMessage(data)) {
        const envelope = readReplyEnvelope(data);
        if (envelope) this.rejectInvalid(envelope.id);
        else this.logInvalid("unreadable");
        return;
      }
      if (
        data.kind === "reviewContent" ||
        data.kind === "reviewFailure" ||
        !bounded(data)
      )
        return;
      if (data.kind === "closeRequested") {
        this.beginClose(data.reason);
        for (const receive of this.listeners) receive(data);
        return;
      }
      if (data.kind === "response" || data.kind === "failure") {
        const request = this.pending.get(data.id);
        if (request) {
          clearTimeout(request.timer);
          request.dispose?.();
          this.pending.delete(data.id);
          this.observed({
            id: data.id,
            method: request.method,
            phase: "done",
            ...(data.kind === "response"
              ? { reply: data.result }
              : { error: data.error }),
          });
          if (data.kind === "response") request.resolve(data.result);
          else request.reject(new HostFailure(data.error));
        }
      }
      this.answerWhenIdle();
      for (const receive of this.listeners) receive(data);
    };
    port.start();
  }
  // Fails only the own pending request that the id selects; nothing else.
  private rejectInvalid(id: number) {
    const request = this.pending.get(id);
    if (!request) {
      this.logInvalid("no pending request");
      return;
    }
    this.logInvalid(`${request.method} id=${id}`);
    clearTimeout(request.timer);
    request.dispose?.();
    this.pending.delete(id);
    this.observed({
      id,
      method: request.method,
      phase: "done",
      error: { kind: "io" },
    });
    request.reject(new InvalidHostResponse(request.method, id));
    this.answerWhenIdle();
  }
  static async connect(): Promise<Client> {
    if (__VANTARE_RENDERER_MOCK__ && !window.vantare) {
      const { createMockHost, helloForScene } = await import("../../mock/host");
      const { port1, port2 } = new MessageChannel();
      const mockReply = createMockHost(
        new URLSearchParams(window.location.search).get("escena") ?? undefined,
        (message) => port2.postMessage(message),
      );
      port2.onmessage = ({ data }) => {
        // sin proceso principal no hay borradores en disco
        if (isDraftsMessage(data)) return;
        const response = mockReply(data);
        if (response) port2.postMessage(response);
        if (
          response?.kind === "response" &&
          response.result.method === "updates.restart" &&
          response.result.accepted
        )
          port2.postMessage({
            kind: "closeRequested",
            reason: "restart",
          } satisfies HostToUi);
      };
      port2.start();
      return new Client(
        port1,
        () => port2.close(),
        () =>
          port2.postMessage(
            helloForScene(
              new URLSearchParams(window.location.search).get("escena") ??
                undefined,
            ),
          ),
        undefined,
        mockReply.reviewTrust,
      );
    }
    if (!window.vantare) throw new Error("Host preload unavailable");
    const port = await new Promise<MessagePort>((resolve, reject) => {
      const timeout = setTimeout(() => {
        window.removeEventListener("message", receive);
        reject(new Error("Host port timeout"));
      }, 15000);
      const receive = (event: MessageEvent) => {
        if (
          event.source !== window ||
          event.data !== "vantare:port" ||
          !event.ports[0]
        )
          return;
        clearTimeout(timeout);
        window.removeEventListener("message", receive);
        resolve(event.ports[0]);
      };
      window.addEventListener("message", receive);
      void window.vantare?.connect().catch((error) => {
        clearTimeout(timeout);
        window.removeEventListener("message", receive);
        reject(error);
      });
    });
    return new Client(port);
  }
  send(value: UiToHost) {
    this.port.postMessage(value);
  }
  /** Para el proceso principal de Electron, que los guarda en disco. */
  keepDrafts(person: string, drafts: KeptDrafts) {
    this.port.postMessage({ kind: "drafts.keep", person, drafts });
  }
  restoreDrafts(person: string): Promise<KeptDrafts | null> {
    return new Promise((resolve) => {
      this.restores.set(person, resolve);
      this.port.postMessage({ kind: "drafts.restore", person });
    });
  }
  async reviewTrust(ticket: string): Promise<LauncherReviewResult> {
    if (this.disposed || this.closing) return "unavailable";
    return this.review(ticket);
  }
  listen(receive: (message: HostToUi) => void) {
    this.listeners.add(receive);
    return () => this.listeners.delete(receive);
  }
  onCloseVeto(receive: (reason: CloseReason) => void) {
    this.vetoListeners.add(receive);
    return () => {
      this.vetoListeners.delete(receive);
    };
  }
  onCloseSettled(receive: (reason: CloseReason, allow: boolean) => void) {
    this.closeListeners.add(receive);
    return () => {
      this.closeListeners.delete(receive);
    };
  }
  setCloseGuard(guard: (reason: CloseReason) => boolean | Promise<boolean>) {
    this.closeGuard = guard;
  }
  addCloseGuard(guard: (reason: CloseReason) => boolean | Promise<boolean>) {
    this.extraGuards.add(guard);
    return () => {
      this.extraGuards.delete(guard);
    };
  }
  /**
   * Lo que quedaba por hacer y se aplica al cerrar, cuando ya nadie se opone.
   * La tarea no devuelve nada si no tiene nada pendiente; `false` si el núcleo
   * ha contestado que no. Con `vetoable`, ese «no» impide cerrar y se puede dar
   * en cuanto llega; sin él, la tarea acaba todo lo que tenga.
   */
  addCloseTask(task: CloseTask) {
    this.closeTasks.add(task);
    return () => {
      this.closeTasks.delete(task);
    };
  }
  /**
   * Lo que tarde más que `limit` se queda sin hacer: el cierre nunca se retiene
   * por falta de respuesta, y lo que no se borró vuelve a verse al abrir.
   */
  private closeWork(limit: number, vetoable: boolean) {
    const work = [...this.closeTasks].flatMap((task) => task(vetoable) ?? []);
    if (!work.length) return;
    return new Promise<boolean>((resolve) => {
      const done = (ok: boolean) => {
        clearTimeout(timer);
        if (this.skipWork === skip) this.skipWork = undefined;
        resolve(ok);
      };
      const skip = () => done(true);
      const timer = setTimeout(skip, limit);
      this.skipWork = skip;
      // Si el cierre se puede negar, el primer «no» ya cuenta; si no, un «no»
      // no corta lo demás.
      if (vetoable)
        for (const task of work)
          void task.then(
            (ok) => ok || done(false),
            () => done(false),
          );
      void Promise.allSettled(work).then(skip);
    });
  }
  /** Lo que hay que guardar si el Hub se cierra porque se sale a pista. */
  addLiveSave(save: () => Savable | undefined) {
    this.liveSaves.add(save);
    return () => {
      this.liveSaves.delete(save);
    };
  }
  setReportClosePreparation(handler: ReportCloseHandler) {
    return this.reportClose.register(handler);
  }
  private beginClose(reason: CloseReason) {
    const rank = (reason: CloseReason) =>
      reason === "window" ? 0 : reason === "restart" ? 1 : 2;
    if (this.closing && rank(reason) <= rank(this.closeReason)) return;
    this.closing = true;
    this.closeAnswered = true;
    this.closeReason = reason;
    const sequence = ++this.closeSequence;
    this.reportClose.cancel();
    if (reason === "live" || reason === "controlEof") {
      for (const [id, pending] of this.pending) {
        if (pending.apply) continue;
        clearTimeout(pending.timer);
        pending.dispose?.();
        this.pending.delete(id);
        this.observed({
          id,
          method: pending.method,
          phase: "done",
          error: { kind: "busy" },
        });
        pending.reject(new HostFailure({ kind: "busy" }));
      }
      // Sale antes que la respuesta de cierre; nadie espera la suya.
      if (reason === "live")
        for (const save of this.liveSaves) {
          const request = save();
          if (request) void this.issue(request).catch(() => {});
        }
      const work = this.closeWork(
        reason === "live" ? closeWorkMs : ownerGoneWorkMs,
        false,
      );
      // Ni salir a pista ni la bandeja se vetan.
      if (!work) this.finishClose(true, sequence, reason);
      else void work.then(() => this.finishClose(true, sequence, reason));
      return;
    }
    if (reason === "restart") {
      this.closeAnswered = false;
      this.answerWhenIdle();
      return;
    }
    const started = this.reportClose.start(
      async (fields, expectedRevision, signal) => {
        const reply = await this.issue(
          { method: reportCloseMethods[0], fields, expectedRevision },
          undefined,
          signal,
        );
        if (reply.method !== "draft.save")
          throw new HostFailure({ kind: "rejected" });
        return reply;
      },
      (allow) => {
        if (sequence !== this.closeSequence) return;
        if (!allow) this.finishClose(false, sequence, reason);
        else {
          if (allow === "discard") {
            for (const [id, pending] of this.pending) {
              if (
                !pending.apply &&
                ["draft.", "report.", "testing.", "triage."].some((prefix) =>
                  pending.method.startsWith(prefix),
                )
              ) {
                clearTimeout(pending.timer);
                pending.dispose?.();
                this.pending.delete(id);
                this.observed({
                  id,
                  method: pending.method,
                  phase: "done",
                  error: { kind: "busy" },
                });
                pending.reject(new ReportCloseDiscarded());
              }
            }
          }
          this.closeAnswered = false;
          this.answerWhenIdle();
        }
      },
    );
    if (!started) {
      this.closeAnswered = false;
      this.answerWhenIdle();
    }
  }
  private finishClose(allow: boolean, sequence: number, reason: CloseReason) {
    if (sequence !== this.closeSequence) return;
    if (!allow) {
      this.closeSequence++;
      this.closing = false;
      this.closeAnswered = false;
    }
    try {
      this.send({ kind: "closeAnswer", allow });
    } finally {
      for (const receive of this.closeListeners) receive(reason, allow);
    }
    if (!allow) for (const receive of this.vetoListeners) receive(reason);
  }
  private answerWhenIdle() {
    if (!this.closing || this.closeAnswered) return;
    // Lo que se está aplicando tiene su plazo aparte, más abajo.
    for (const { apply } of this.pending.values()) if (!apply) return;
    this.closeAnswered = true;
    const sequence = this.closeSequence;
    const reason = this.closeReason;
    void Promise.resolve()
      .then(async () => {
        if (reason === "controlEof") return true;
        const guards = [
          ...(this.closeGuard ? [this.closeGuard] : []),
          ...this.extraGuards,
        ];
        const answers = await Promise.all(guards.map((guard) => guard(reason)));
        if (reason === "live") return true;
        if (!answers.every(Boolean)) return false;
        return (await this.closeWork(closeWorkMs, true)) ?? true;
      })
      .catch(() => reason === "live")
      .then((allow) => this.finishClose(allow, sequence, reason));
  }

  /**
   * `apply`: es de algo que se aplica aunque el Hub se esté cerrando; el cierre
   * ni lo rechaza ni lo espera más allá de su plazo.
   */
  request(
    request: Exclude<Request, { method: "window.close" }>,
    onSent?: () => void,
    signal?: AbortSignal,
    apply = false,
  ): Promise<Reply> {
    if (this.closing && !apply)
      return Promise.reject(new HostFailure({ kind: "busy" }));
    return this.issue(request, onSent, signal, apply);
  }
  private issue(
    request: Exclude<Request, { method: "window.close" }>,
    onSent?: () => void,
    signal?: AbortSignal,
    apply = false,
  ): Promise<Reply> {
    if (signal?.aborted)
      return Promise.reject(new HostFailure({ kind: "coreUnavailable" }));
    const id = ++this.sequence;
    return new Promise((resolve, reject) => {
      const deadline = requestDeadline(request.method);
      const timer =
        deadline === undefined
          ? undefined
          : setTimeout(() => {
              this.pending.get(id)?.dispose?.();
              this.pending.delete(id);
              this.observed({
                id,
                method: request.method,
                phase: "done",
                error: { kind: "coreUnavailable" },
              });
              this.answerWhenIdle();
              reject(new HostFailure({ kind: "coreUnavailable" }));
            }, deadline);
      const abort = () => {
        const entry = this.pending.get(id);
        if (!entry) return;
        clearTimeout(timer);
        entry.dispose?.();
        this.pending.delete(id);
        this.observed({
          id,
          method: request.method,
          phase: "done",
          error: { kind: "coreUnavailable" },
        });
        reject(new HostFailure({ kind: "coreUnavailable" }));
        this.answerWhenIdle();
      };
      const dispose = () => signal?.removeEventListener("abort", abort);
      this.pending.set(id, {
        resolve,
        reject,
        timer,
        dispose,
        method: request.method,
        apply,
      });
      signal?.addEventListener("abort", abort, { once: true });
      this.observed({ id, method: request.method, phase: "start" });
      try {
        this.send({ kind: "request", id, request });
        onSent?.();
      } catch {
        clearTimeout(timer);
        dispose();
        this.pending.delete(id);
        this.observed({
          id,
          method: request.method,
          phase: "done",
          error: { kind: "coreUnavailable" },
        });
        reject(new HostFailure({ kind: "coreUnavailable" }));
      }
    });
  }
  closeWindow() {
    // Con un cierre en marcha, otra X solo deja de esperar a lo pendiente: el
    // anfitrión no debe recibir dos y contestarle «no» a uno y «sí» al otro.
    if (this.closing) return this.skipWork?.();
    this.send({ kind: "request", id: 0, request: { method: "window.close" } });
  }
  subscribe(topic: Topic) {
    if (this.disposed) return () => {};
    const count = this.subscriptions.get(topic) ?? 0;
    this.subscriptions.set(topic, count + 1);
    if (count === 0) this.send({ kind: "subscribe", topic });
    let active = true;
    return () => {
      if (!active || this.disposed) return;
      active = false;
      const remaining = (this.subscriptions.get(topic) ?? 1) - 1;
      if (remaining > 0) this.subscriptions.set(topic, remaining);
      else {
        this.subscriptions.delete(topic);
        this.send({ kind: "unsubscribe", topic });
      }
    };
  }
  start() {
    this.bootstrap?.();
    this.bootstrap = undefined;
  }
  close() {
    if (this.disposed) return;
    this.disposed = true;
    this.closeSequence++;
    this.closing = true;
    this.closeAnswered = true;
    this.reportClose.cancel();
    for (const value of this.pending.values()) {
      clearTimeout(value.timer);
      value.dispose?.();
      value.reject(new HostFailure({ kind: "coreUnavailable" }));
    }
    this.pending.clear();
    this.listeners.clear();
    this.requestListeners.clear();
    this.subscriptions.clear();
    this.extraGuards.clear();
    this.liveSaves.clear();
    this.vetoListeners.clear();
    this.closeListeners.clear();
    this.port.close();
    this.cleanup();
  }
}
