// @vitest-environment jsdom

import { act, fireEvent, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import {
  type CoreStatus,
  type Reply,
  reportFieldLimits,
} from "../src/contract/generated/contract";
import { coreKey } from "../src/renderer/app/Host";
import { Client, HostFailure } from "../src/renderer/bridge/client";
import { reportText as text } from "../src/renderer/i18n/testing-report";
import { testingTriageText } from "../src/renderer/i18n/testing-triage";
import { undoText } from "../src/renderer/i18n/undo.es";
import { testingText } from "../src/renderer/screens/testing/es";
import { pruebasText as ui } from "../src/renderer/screens/testing/pruebas.es";
import { undoMs } from "../src/renderer/ui/undo";
import { drafts, GrabDrafts } from "./drafts-grab";
import {
  box,
  button,
  cache,
  mount,
  reports,
  setup,
  teardown,
  tree,
} from "./pruebas-harness";

// El envío está apagado (#3024); aquí se prueba la pantalla con él encendido.
vi.mock("../src/renderer/screens/testing/report-sending", () => ({
  reportSendingAvailable: true,
}));

beforeEach(() => setup("testing-tester-reports"));
afterEach(teardown);

/** Escribe y elige sitio; el título y «qué esperabas» salen solos. */
function edit() {
  fireEvent.change(box(ui.field), { target: { value: "Se quedó vacío" } });
  act(() => reports.edit({ module: "hub" }));
}
const review = () => fireEvent.click(button(ui.review));
/** Estas pruebas envían sin registro. */
const consentLabel = `${text.consent}. ${testingTriageText.retention}`;
const consent = () => screen.findByRole("checkbox", { name: consentLabel });
const noConsent = () =>
  expect(screen.queryByRole("checkbox", { name: consentLabel })).toBeNull();
async function reviewed() {
  review();
  fireEvent.click(await consent());
}

it("fills what the server asks for from the single box", async () => {
  await mount();
  edit();
  expect(reports.fields).toMatchObject({
    actionText: "Se quedó vacío",
    observedText: "Se quedó vacío",
    expectedText: ui.unsaid,
  });
  expect(screen.queryByRole("textbox", { name: ui.oldTitle })).toBeNull();
  expect(screen.queryByRole("textbox", { name: ui.oldExpected })).toBeNull();
});
it("shows and keeps everything an older draft had written", async () => {
  const fields = {
    module: "hub",
    actionText: "Abrí el Lanzador",
    expectedText: "Ver SimHub",
    observedText: "No salía",
    contextText: "Tipo: Sugerencia\nDisco D",
  };
  const original = Client.prototype.request;
  vi.spyOn(Client.prototype, "request").mockImplementation(async function (
    this: Client,
    request,
  ): Promise<Reply> {
    if (request.method !== "draft.load") return original.call(this, request);
    return {
      method: "draft.load",
      value: {
        legacy: "none",
        fields,
        exists: true,
        revision: "a".repeat(32),
        screenshots: [],
        message: "",
      },
    };
  });
  await mount();
  expect(box(ui.field).value).toBe("No salía");
  expect(box(ui.oldTitle).value).toBe("Abrí el Lanzador");
  expect(box(ui.oldExpected).value).toBe("Ver SimHub");
  expect(box(ui.oldContext).value).toBe("Disco D");
  fireEvent.change(box(ui.field), { target: { value: "Sigue sin salir" } });
  expect(reports.fields).toEqual({
    ...fields,
    observedText: "Sigue sin salir",
  });
});
it("asks for a sentence and a place before reviewing", async () => {
  await mount();
  const calls = vi.spyOn(Client.prototype, "request");
  fireEvent.click(button(ui.send));
  expect(screen.getByText(ui.writeFirst)).toBeTruthy();
  fireEvent.change(box(ui.field), { target: { value: "Se quedó vacío" } });
  fireEvent.click(button(ui.send));
  expect(screen.getByText(ui.whereFirst)).toBeTruthy();
  expect(
    calls.mock.calls.some(([request]) => request.method === "report.prepare"),
  ).toBe(false);
});
it("keeps local edits available when the service disconnects", async () => {
  await mount();
  const calls = vi.spyOn(Client.prototype, "request");
  act(() =>
    cache.setQueryData(coreKey, {
      ...cache.getQueryData<CoreStatus>(coreKey),
      services: "unavailable",
    }),
  );
  fireEvent.change(box(ui.field), { target: { value: "Nota conservada" } });
  fireEvent.click(screen.getByRole("button", { name: ui.idea }));
  expect(box(ui.field).value).toBe("Nota conservada");
  expect(reports.fields.contextText).toBe("Tipo: Sugerencia\n");
  expect(button(ui.saveDraft).disabled).toBe(true);
  expect(button(ui.send).disabled).toBe(true);
  expect(screen.getByText(ui.offline)).toBeTruthy();
  expect(calls).not.toHaveBeenCalled();
});
it("reviews the host preview, revokes consent on edits and sends only its id once", async () => {
  const calls = vi.spyOn(Client.prototype, "request");
  await mount();
  edit();
  await reviewed();
  expect(screen.getByRole("region", { name: ui.all }).textContent).toContain(
    "Se quedó vacío",
  );
  fireEvent.change(box(ui.field), { target: { value: "Cambio posterior" } });
  noConsent();
  expect(screen.queryByRole("button", { name: text.send })).toBeNull();
  await waitFor(() => expect(button(ui.review).disabled).toBe(false));
  await reviewed();
  // Invoke the same closure twice before React can remove consent or disable the button.
  const send = reports.send;
  await act(async () => {
    await Promise.all([send(), send()]);
  });
  expect(await screen.findByRole("heading", { name: ui.sent })).toBeTruthy();
  const sends = calls.mock.calls.filter(
    ([request]) => request.method === "report.send",
  );
  expect(sends).toHaveLength(1);
  expect(sends[0][0]).toEqual({
    method: "report.send",
    previewId: expect.any(String),
    consent: true,
  });
  fireEvent.click(button(ui.another));
  expect(box(ui.field).value).toBe("");
});
it("reviews a pending attempt without sending", async () => {
  await mount();
  edit();
  await act(async () => reports.save());
  const calls = vi.spyOn(Client.prototype, "request");
  fireEvent.click(button(text.pending));
  expect(await screen.findByText(text.retryOriginal)).toBeTruthy();
  expect(button(text.send).disabled).toBe(true);
  expect(calls.mock.calls.map(([request]) => request.method)).not.toContain(
    "report.send",
  );
});
it("keeps the final action away after a failed preparation", async () => {
  await mount();
  edit();
  const original = Client.prototype.request;
  vi.spyOn(Client.prototype, "request").mockImplementation(function (
    this: Client,
    request,
  ): Promise<Reply> {
    if (request.method === "report.prepare")
      return Promise.reject(new HostFailure({ kind: "rejected" }));
    return original.call(this, request);
  });
  review();
  expect(await screen.findByText(testingText.failed)).toBeTruthy();
  noConsent();
  expect(screen.queryByRole("button", { name: text.send })).toBeNull();
});

it("keeps actions blocked while the initial host draft is pending", async () => {
  const original = Client.prototype.request;
  let resolveDraft!: (reply: Reply) => void;
  const pending = new Promise<Reply>((resolve) => {
    resolveDraft = resolve;
  });
  const calls = vi
    .spyOn(Client.prototype, "request")
    .mockImplementation(function (this: Client, request) {
      return request.method === "draft.load"
        ? pending
        : original.call(this, request);
    });
  const { render } = await import("@testing-library/react");
  render(tree());
  await waitFor(() =>
    expect(
      calls.mock.calls.some(([request]) => request.method === "draft.load"),
    ).toBe(true),
  );
  expect(box(ui.field).readOnly).toBe(true);
  expect(button(ui.send).disabled).toBe(true);
  await act(async () =>
    resolveDraft({
      method: "draft.load",
      value: {
        legacy: "none",
        fields: {
          module: "unknown",
          actionText: "",
          expectedText: "",
          observedText: "",
          contextText: "",
        },
        exists: false,
        revision: null,
        screenshots: [],
        message: "",
      },
    }),
  );
  await waitFor(() => expect(box(ui.field).readOnly).toBe(false));
});
// Quitar la captura la esconde al momento; se borra al pasar «Deshacer».
async function removeShotForReal(meanwhile: () => void) {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  try {
    fireEvent.click(button(ui.removeShot(1)));
    expect(screen.queryByRole("img", { name: ui.oldShot(1) })).toBeNull();
    await act(() => vi.advanceTimersByTimeAsync(undoMs - 500));
    meanwhile();
    await act(() => vi.advanceTimersByTimeAsync(1000));
  } finally {
    vi.useRealTimers();
  }
}
it("keeps a legacy image on failure, then removes it once with the current local fields", async () => {
  const original = Client.prototype.request;
  const fields = {
    module: "hub",
    actionText: "Nota privada",
    expectedText: "Ver panel",
    observedText: "Panel vacío",
    contextText: "Contexto local",
  };
  // The same bounded JPEG header metadata used by the Rust contract tests.
  const image = {
    id: "c".repeat(64),
    jpeg: "/9j/",
    width: 1,
    height: 1,
    byteSize: 3,
  };
  let attempts = 0;
  const calls = vi
    .spyOn(Client.prototype, "request")
    .mockImplementation(async function (this: Client, request): Promise<Reply> {
      if (request.method === "draft.load")
        return {
          method: "draft.load",
          value: {
            legacy: "none",
            fields,
            exists: true,
            revision: "a".repeat(32),
            screenshots: [image],
            message: "",
          },
        };
      if (request.method === "report.removeScreenshot") {
        attempts++;
        if (attempts === 1) throw new HostFailure({ kind: "rejected" });
        expect(request.id).toBe(image.id);
        return {
          method: "report.removeScreenshot",
          value: {
            legacy: "none",
            fields: request.fields,
            exists: true,
            revision: "a".repeat(32),
            screenshots: [],
            message: "",
          },
        };
      }
      return original.call(this, request);
    });
  await mount();
  expect(screen.getByRole("img", { name: ui.oldShot(1) })).toBeTruthy();
  expect(
    screen.getByRole("img", { name: ui.oldShot(1) }).getAttribute("src"),
  ).toBe("data:image/jpeg;base64,/9j/");
  button(ui.removeShot(1)).focus();
  await removeShotForReal(() => expect(attempts).toBe(0));
  expect(await screen.findByText(testingText.failed)).toBeTruthy();
  expect(screen.getByRole("img", { name: ui.oldShot(1) })).toBeTruthy();
  const remove = button(testingText.retry);
  remove.focus();
  fireEvent.click(remove);
  fireEvent.click(remove);
  await waitFor(() => expect(screen.queryByRole("img")).toBeNull());
  const removals = calls.mock.calls.filter(
    ([request]) => request.method === "report.removeScreenshot",
  );
  expect(removals).toHaveLength(2);
  expect(removals[1][0]).toEqual({
    method: "report.removeScreenshot",
    id: image.id,
    fields,
  });
  expect(document.activeElement).not.toBe(document.body);
  expect(
    calls.mock.calls.some(
      ([request]) =>
        request.method === "report.capture" || request.method === "report.send",
    ),
  ).toBe(false);
});

it("can review a pending host attempt after draft loading failed and still recover the editor", async () => {
  const original = Client.prototype.request;
  vi.spyOn(Client.prototype, "request").mockImplementation(async function (
    this: Client,
    request,
  ): Promise<Reply> {
    if (request.method === "draft.load")
      throw new HostFailure({ kind: "rejected" });
    if (request.method === "report.retryPrepare")
      return {
        method: "report.retryPrepare",
        value: {
          id: "a".repeat(64),
          digest: "b".repeat(64),
          fields: {
            module: "hub",
            actionText: "Informe estructurado",
            expectedText: "Revisión humana pendiente",
            observedText: "Revisión humana pendiente",
            contextText: "",
          },
          appVersion: "QA",
          osVersion: "Windows",
          channel: "nightly",
          retry: true,
          screenshots: [],
          kind: "bug",
          log: null,
        },
      };
    return original.call(this, request);
  });
  const { render } = await import("@testing-library/react");
  render(tree());
  expect(await screen.findByText(testingText.failed)).toBeTruthy();
  fireEvent.click(button(text.pending));
  expect(await screen.findByText(text.retryOriginal)).toBeTruthy();
  fireEvent.click(await screen.findByRole("checkbox", { name: consentLabel }));
  expect(button(text.send).disabled).toBe(false);
  fireEvent.change(box(ui.field), { target: { value: "Nota nueva" } });
  await act(async () => reports.load());
  expect(reports.fields.observedText).toBe("Nota nueva");
  noConsent();
  expect(screen.queryByRole("button", { name: text.send })).toBeNull();
});

it("keeps draft images separate from an original pending preview and revokes it before removal", async () => {
  const original = Client.prototype.request;
  const fields = {
    module: "hub" as const,
    actionText: "Nota local",
    expectedText: "Panel",
    observedText: "Vacío",
    contextText: "",
  };
  const image = {
    id: "c".repeat(64),
    jpeg: "/9j/",
    width: 1,
    height: 1,
    byteSize: 3,
  };
  let completeRemoval!: (reply: Reply) => void;
  const calls = vi
    .spyOn(Client.prototype, "request")
    .mockImplementation(async function (this: Client, request): Promise<Reply> {
      if (request.method === "draft.load" || request.method === "draft.save")
        return {
          method: request.method,
          value: {
            legacy: "none",
            fields,
            exists: true,
            revision: "a".repeat(32),
            screenshots: [image],
            message: "",
          },
        };
      if (request.method === "report.retryPrepare")
        return {
          method: "report.retryPrepare",
          value: {
            id: "a".repeat(64),
            digest: "b".repeat(64),
            fields,
            appVersion: "QA",
            osVersion: "Windows",
            channel: "nightly",
            retry: true,
            screenshots: [],
            kind: "",
            log: null,
          },
        };
      if (request.method === "report.removeScreenshot")
        return new Promise((resolve) => {
          completeRemoval = resolve;
        });
      return original.call(this, request);
    });
  await mount();
  fireEvent.click(button(text.pending));
  expect(await screen.findByText(text.retryOriginal)).toBeTruthy();
  expect(screen.getByRole("img", { name: ui.oldShot(1) })).toBeTruthy();
  fireEvent.click(screen.getByRole("checkbox", { name: consentLabel }));
  await removeShotForReal(() => expect(completeRemoval).toBeUndefined());
  await waitFor(() => expect(completeRemoval).toBeTypeOf("function"));

  expect(screen.queryByRole("checkbox", { name: consentLabel })).toBeNull();
  expect(screen.queryByRole("img", { name: ui.oldShot(1) })).toBeNull();
  expect(screen.queryByRole("button", { name: text.send })).toBeNull();
  expect(
    calls.mock.calls.some(([request]) => request.method === "report.send"),
  ).toBe(false);
  await act(async () =>
    completeRemoval({
      method: "report.removeScreenshot",
      value: {
        legacy: "none",
        fields,
        exists: true,
        revision: "a".repeat(32),
        screenshots: [],
        message: "",
      },
    }),
  );
  await waitFor(() => expect(screen.queryByRole("img")).toBeNull());
});

it("ignores a delayed send response after the session loses access", async () => {
  await mount();
  edit();
  await reviewed();
  const original = Client.prototype.request;
  let finish!: () => Promise<void>;
  vi.spyOn(Client.prototype, "request").mockImplementation(function (
    this: Client,
    request,
  ): Promise<Reply> {
    if (request.method !== "report.send") return original.call(this, request);
    return new Promise((resolve) => {
      finish = async () => resolve(await original.call(this, request));
    });
  });
  let pending!: Promise<void>;
  act(() => {
    pending = reports.send();
  });
  await waitFor(() => expect(finish).toBeTypeOf("function"));
  const core = cache.getQueryData<CoreStatus>(coreKey);
  if (!core) throw new Error("missing session");
  act(() =>
    cache.setQueryData(coreKey, {
      ...core,
      access: {
        ...core.access,
        verified: false,
      },
    }),
  );
  await waitFor(() => expect(reports.access.verified).toBe(false));
  await act(async () => {
    await finish();
    await expect(pending).rejects.toBeDefined();
  });
  expect(reports.receipt).toBeUndefined();
  expect(reports.sessionReceipts).toEqual([]);
  expect(reports.consent).toBe(false);
  expect(reports.preview).toBeUndefined();
});

it("loading replaces every field and revokes the previous host review and consent", async () => {
  await mount();
  edit();
  await reviewed();
  await act(async () => reports.save());
  const fields = {
    module: "launcher",
    actionText: "Otro título",
    expectedText: "Otro resultado",
    observedText: "Otra nota",
    contextText: "Tipo: Sugerencia\nOtro contexto",
  };
  vi.spyOn(Client.prototype, "request").mockResolvedValueOnce({
    method: "draft.load",
    value: {
      fields,
      screenshots: [],
      exists: true,
      revision: "a".repeat(32),
      legacy: "none",
      message: "",
    },
  } as Reply);
  await act(async () => reports.load());
  expect(reports.fields).toEqual(fields);
  expect(reports.preview).toBeUndefined();
  expect(reports.consent).toBe(false);
  noConsent();
  expect(reports.dirty).toBe(false);
});

it("never loads over unsaved changes", async () => {
  await mount();
  edit();
  const calls = vi.spyOn(Client.prototype, "request");
  await act(async () => reports.load());
  expect(calls).not.toHaveBeenCalled();
  expect(reports.fields.observedText).toBe("Se quedó vacío");
});

it("persists the default kind without clicking it and restores it on a round trip", async () => {
  await mount();
  edit();
  const calls = vi.spyOn(Client.prototype, "request");
  fireEvent.click(button(ui.saveDraft));
  await waitFor(() =>
    expect(reports.fields.contextText).toBe("Tipo: Algo falla\n"),
  );
  expect(
    calls.mock.calls.find(([r]) => r.method === "draft.save")?.[0],
  ).toMatchObject({ fields: { contextText: "Tipo: Algo falla\n" } });
  await act(async () => reports.load());
  expect(reports.fields.contextText).toBe("Tipo: Algo falla\n");
  expect(reports.dirty).toBe(false);
});

it("changing kind revokes consent and a new review takes the focus", async () => {
  await mount();
  edit();
  await reviewed();
  expect(document.activeElement).toBe(
    screen.getByRole("region", { name: ui.all }),
  );
  fireEvent.click(screen.getByRole("button", { name: ui.idea }));
  expect(reports.consent).toBe(false);
  expect(reports.preview).toBeUndefined();
  noConsent();
});

it("describes text that is too long", async () => {
  await mount();
  fireEvent.change(box(ui.field), {
    target: { value: "a".repeat(reportFieldLimits[2] + 1) },
  });
  expect(screen.getByText(text.tooLong)).toBeTruthy();
  expect(button(ui.send).disabled).toBe(true);
});

it("does not create an untouched draft when the window blurs", async () => {
  await mount();
  const calls = vi.spyOn(Client.prototype, "request");
  await act(async () => {
    window.dispatchEvent(new Event("blur"));
  });
  expect(
    calls.mock.calls.some(([request]) => request.method === "draft.save"),
  ).toBe(false);
  expect(reports.fields.contextText).toBe("");
});

it.each([
  "draftConflict",
  "denied",
  "coreUnavailable",
  "evidencePending",
  "io",
] as const)("shows the approved conflict warning only for %s", async (kind) => {
  const approved =
    "Otro Hub cambió este borrador. Tu texto sigue aquí; si guardas, sustituirás el suyo.";
  await mount();
  edit();
  const original = Client.prototype.request;
  vi.spyOn(Client.prototype, "request").mockImplementation(function (
    this: Client,
    request,
  ): Promise<Reply> {
    if (request.method !== "draft.save") return original.call(this, request);
    const detail =
      kind === "draftConflict"
        ? {
            kind,
            current: {
              legacy: "none" as const,
              exists: false,
              revision: null,
              fields: {
                module: "unknown",
                actionText: "",
                expectedText: "",
                observedText: "",
                contextText: "",
              },
              screenshots: [],
              message: "",
            },
          }
        : { kind };
    return Promise.reject(new HostFailure(detail));
  });
  fireEvent.click(button(ui.saveDraft));
  const expected =
    kind === "draftConflict"
      ? approved
      : kind === "denied"
        ? testingText.denied
        : kind === "coreUnavailable"
          ? testingText.offline
          : kind === "evidencePending"
            ? testingText.evidencePending
            : testingText.failed;
  await waitFor(() =>
    expect(screen.getAllByText(expected).length).toBeGreaterThan(0),
  );
  if (kind !== "draftConflict")
    expect(screen.queryAllByText(approved)).toHaveLength(0);
});

// Una captura quitada, con «Deshacer» aún a la vista.
const shot = {
  id: "c".repeat(64),
  jpeg: "/9j/",
  width: 1,
  height: 1,
  byteSize: 3,
};
async function removedShot(failing = false, beforeClick?: () => void) {
  const original = Client.prototype.request;
  const sent: string[] = [];
  vi.spyOn(Client.prototype, "request").mockImplementation(async function (
    this: Client,
    request,
  ): Promise<Reply> {
    sent.push(request.method);
    if (request.method === "draft.load")
      return {
        method: "draft.load",
        value: {
          legacy: "none",
          fields: {
            module: "hub",
            actionText: "Nota",
            expectedText: "Panel",
            observedText: "Vacío",
            contextText: "",
          },
          exists: true,
          revision: "a".repeat(32),
          screenshots: [shot],
          message: "",
        },
      };
    if (request.method === "report.removeScreenshot") {
      if (failing) throw new HostFailure({ kind: "rejected" });
      return {
        method: "report.removeScreenshot",
        value: {
          legacy: "none",
          fields: request.fields,
          exists: true,
          revision: "a".repeat(32),
          screenshots: [],
          message: "",
        },
      };
    }
    if (request.method === "draft.discard")
      return {
        method: "draft.discard",
        value: {
          legacy: "none",
          fields: {
            module: "unknown",
            actionText: "",
            expectedText: "",
            observedText: "",
            contextText: "",
          },
          exists: false,
          revision: "c".repeat(32),
          screenshots: [],
          message: "",
        },
      };
    if (request.method === "report.prepare")
      return {
        method: "report.prepare",
        value: {
          id: "a".repeat(64),
          digest: "b".repeat(64),
          fields: {
            module: "hub",
            actionText: "Nota",
            expectedText: "Panel",
            observedText: "Vacío",
            contextText: "",
          },
          appVersion: "QA",
          osVersion: "Windows",
          channel: "nightly",
          retry: false,
          screenshots: [],
          kind: "",
          log: null,
        },
      };
    return original.call(this, request);
  });
  const view = await mount(<GrabDrafts />);
  beforeClick?.();
  fireEvent.click(button(ui.removeShot(1)));
  const after = () =>
    sent.filter(
      (m) => m === "report.removeScreenshot" || m === "report.prepare",
    );
  const show = (screen: boolean) => view.rerender(tree(<GrabDrafts />, screen));
  return {
    after,
    accountChanged: () => act(() => drafts.clear()),
    leave: () => show(false),
    back: () => show(true),
  };
}

it("removes a pending screenshot for good before preparing the report", async () => {
  const { after } = await removedShot();
  await act(() => reports.prepare());
  expect(after()).toEqual(["report.removeScreenshot", "report.prepare"]);
  expect(screen.queryByText(undoText.undo)).toBeNull();
});

it("prepares nothing and says so when the screenshot cannot be removed", async () => {
  const { after } = await removedShot(true);
  await act(() => reports.prepare().catch(() => {}));
  expect(after()).toEqual(["report.removeScreenshot"]);
  expect(reports.failure).toBe("rejected");
  expect(screen.getByText(testingText.failed)).toBeTruthy();
  expect(screen.getByRole("img", { name: ui.oldShot(1) })).toBeTruthy();
});

it("discarding the report cancels the pending screenshot removal", async () => {
  const { after } = await removedShot(false, () =>
    vi.useFakeTimers({ shouldAdvanceTime: true }),
  );
  try {
    await act(() => reports.discard());
    await act(() => vi.advanceTimersByTimeAsync(undoMs + 1000));
  } finally {
    vi.useRealTimers();
  }
  expect(after()).toEqual([]);
  expect(screen.queryByText(undoText.undo)).toBeNull();
});

it("closing without saving cancels the pending screenshot removal", async () => {
  const { after } = await removedShot(false, () =>
    vi.useFakeTimers({ shouldAdvanceTime: true }),
  );
  try {
    edit();
    await act(async () => reports.confirmCloseWithoutSave());
    await act(() => vi.advanceTimersByTimeAsync(undoMs + 1000));
  } finally {
    vi.useRealTimers();
  }
  expect(after()).toEqual([]);
});

it("does not remove anything once the account is another one", async () => {
  // El plazo del aviso, con el reloj de la prueba.
  const { after, accountChanged } = await removedShot(false, () =>
    vi.useFakeTimers({ shouldAdvanceTime: true }),
  );
  try {
    accountChanged();
    await act(() => vi.advanceTimersByTimeAsync(undoMs + 1000));
  } finally {
    vi.useRealTimers();
  }
  expect(after()).toEqual([]);
  expect(screen.queryByText(undoText.undo)).toBeNull();
});

it.each([false, true])(
  "a removed screenshot stays away after leaving and coming back, unless removing it fails (%s)",
  async (failing) => {
    const shown = () => screen.queryByRole("img", { name: ui.oldShot(1) });
    const { after, leave, back } = await removedShot(failing, () =>
      vi.useFakeTimers({ shouldAdvanceTime: true }),
    );
    try {
      leave();
      back();
      expect(shown()).toBeNull();
      leave();
      await act(() => vi.advanceTimersByTimeAsync(undoMs + 1000));
    } finally {
      vi.useRealTimers();
    }
    back();
    expect(after()).toEqual(["report.removeScreenshot"]);
    await waitFor(() => expect(!!shown()).toBe(failing));
  },
);
