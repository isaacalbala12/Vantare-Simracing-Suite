// @vitest-environment jsdom

import { CSPProvider } from "@base-ui/react/csp-provider";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { Reply, Request } from "../src/contract/generated/contract";
import { AccountProvider } from "../src/renderer/app/AccountState";
import { HostProvider, useHost } from "../src/renderer/app/Host";
import { PilotProvider, usePilot } from "../src/renderer/app/PilotState";
import { SectionChromeProvider } from "../src/renderer/app/SectionChrome";
import { Client, HostFailure } from "../src/renderer/bridge/client";
import { accessText } from "../src/renderer/i18n/access.es";
import {
  accountText,
  cuentaText as text,
} from "../src/renderer/i18n/account.es";
import { undoText } from "../src/renderer/i18n/undo.es";
import { AccountScreen } from "../src/renderer/screens/account/AccountScreen";
import { holdMs } from "../src/renderer/ui/HoldButton";
import {
  ToastProvider,
  ToastViewport,
  TooltipProvider,
} from "../src/renderer/ui/Layers";
import { drafts, GrabDrafts } from "./drafts-grab";

const mail = "marco@ejemplo.com";

beforeEach(() => {
  vi.stubGlobal("matchMedia", () => ({
    matches: false,
    addEventListener() {},
    removeEventListener() {},
  }));
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  window.history.replaceState(null, "", "/");
});

let grabbed: ReturnType<typeof usePilot>;
function GrabPilot() {
  grabbed = usePilot();
  return null;
}
function Content({ children }: { children?: ReactNode }) {
  return useHost().hello ? (
    <AccountProvider>
      <PilotProvider>
        <SectionChromeProvider>
          <AccountScreen />
        </SectionChromeProvider>
        {children}
      </PilotProvider>
    </AccountProvider>
  ) : null;
}
function mount(scene = "cuenta-tester") {
  window.history.replaceState(null, "", `/?escena=${scene}`);
  const calls = vi.spyOn(Client.prototype, "request");
  const view = render(
    <QueryClientProvider client={new QueryClient()}>
      <HostProvider>
        <CSPProvider disableStyleElements>
          <TooltipProvider>
            <ToastProvider>
              <Content />
            </ToastProvider>
          </TooltipProvider>
        </CSPProvider>
      </HostProvider>
    </QueryClientProvider>,
  );
  const sent = (method: string) =>
    calls.mock.calls
      .map(([request]) => request)
      .filter((request) => request.method === method);
  return { user: userEvent.setup(), calls, sent, view };
}
const button = (name: string) => screen.findByRole("button", { name });
const gone = (name: string) =>
  expect(screen.queryByRole("button", { name })).toBeNull();
/** Mantener pulsado, con el reloj de la prueba. */
function hold(target: HTMLElement, ms: number) {
  vi.useFakeTimers({ shouldAdvanceTime: false });
  fireEvent.pointerDown(target, { button: 0 });
  act(() => void vi.advanceTimersByTime(ms));
  fireEvent.pointerUp(target);
  vi.useRealTimers();
}

it("keeps the email covered until it is asked for, and covers it again after leaving", async () => {
  const { user, view } = mount();
  await button(text.showEmail);
  expect(document.body.textContent).not.toContain(mail);
  await user.click(screen.getByRole("button", { name: text.showEmail }));
  expect(screen.getByText(mail)).toBeTruthy();
  view.unmount();
  mount();
  await button(text.showEmail);
  expect(screen.queryByText(mail)).toBeNull();
});

it("says nothing it does not know when the server does not offer the account", async () => {
  const { sent, user } = mount("cuenta-servidor-sin");
  await button(text.openWeb);
  gone(text.showEmail);
  gone(text.deleteAction);
  expect(screen.getByText(text.signInOnWeb)).toBeTruthy();
  await user.click(await button(text.changeEmail));
  expect(sent("account.portal")).toContainEqual({
    method: "account.portal",
    page: "profile",
  });
});

it("never offers to reset the device; only to use it here when it is elsewhere", async () => {
  mount();
  await button(accountText.logout);
  expect(screen.queryByText(/Restablecer/)).toBeNull();
  expect(screen.queryByRole("button", { name: text.useHere })).toBeNull();
});

it("moves the account here only after holding the button", async () => {
  const { sent, user } = mount("cuenta-limite-dispositivos");
  // El host lo dice al comprobar el acceso.
  await waitFor(() => expect(sent("account.refresh")).toHaveLength(1));
  await user.click(await button(text.check));
  const use = await button(text.useHere);
  // Al saberlo, la pantalla vuelve a pedir los datos y se bloquea un momento.
  await waitFor(() => expect(sent("account.refresh")).toHaveLength(2));
  await waitFor(() => expect(use).toHaveProperty("disabled", false));
  // La fila ya lo cuenta: sin aviso suelto ni otra acción principal al lado.
  expect(screen.getAllByText(text.elsewhere)).toHaveLength(1);
  gone(text.check);
  hold(use, holdMs - 100);
  expect(sent("account.deviceReset")).toHaveLength(0);
  hold(use, holdMs);
  await waitFor(() => expect(sent("account.deviceReset")).toHaveLength(1));
  await waitFor(() => expect(sent("account.check")).toHaveLength(2));
});

it("says from when this device can be used after a recent change", async () => {
  mount("cuenta-equipo-espera");
  expect(await screen.findByText(/a partir del/)).toBeTruthy();
  gone(text.useHere);
});

it.each([
  "cuenta-tester",
  "cuenta-tester-caduca",
  "cuenta-tester-gracia",
  "cuenta-tester-nightly",
  "cuenta-largo",
])("never shows a tester something to buy (%s)", async (scene) => {
  mount(scene);
  await button(accountText.logout);
  expect(screen.queryByRole("radio")).toBeNull();
  for (const tariff of Object.values(text.tariffs)) gone(tariff.buy);
  gone(text.upgradeAction);
});

it.each([
  ["proMonthly", text.tariffs.proMonthly],
  ["proAnnual", text.tariffs.proAnnual],
  ["founders", text.tariffs.founders],
] as const)(
  "buys %s with the closed identifier and can stop waiting",
  async (product, tariff) => {
    const { user, sent } = mount("cuenta-gratis");
    await user.click(
      await screen.findByRole("radio", { name: new RegExp(`^${tariff.name}`) }),
    );
    await user.click(await button(tariff.buy));
    expect(sent("account.purchase")).toEqual([
      { method: "account.purchase", product },
    ]);
    expect(await screen.findByText(text.waiting)).toBeTruthy();
    expect(screen.queryByRole("radio")).toBeNull();
    await user.click(await button(text.stopWaiting));
    expect(await screen.findAllByRole("radio")).toHaveLength(3);
  },
);

it("offers Pro the card page and the step to Founders, and Founders only the receipt", async () => {
  const pro = mount("cuenta-pro");
  await pro.user.click(await button(text.card));
  expect(pro.sent("account.portal")).toEqual([
    { method: "account.portal", page: "billing" },
  ]);
  expect(screen.getByText("5,99 € al mes")).toBeTruthy();
  expect(await button(text.upgradeAction)).toBeTruthy();
  cleanup();
  mount("cuenta-founders");
  await button(text.receipt);
  gone(text.upgradeAction);
  expect(screen.queryByRole("radio")).toBeNull();
});

it("saves a new name in the pilot profile and keeps the other fields", async () => {
  const { user, sent } = mount();
  await user.click(await button(text.rename));
  const input = screen.getByRole("textbox", { name: text.nameLabel });
  await user.clear(input);
  await user.click(screen.getByRole("button", { name: text.save }));
  expect(screen.getByRole("alert").textContent).toBe(text.noName);
  expect(sent("pilot.save")).toHaveLength(0);
  await user.type(input, "Nombre Nuevo{Enter}");
  expect(
    await screen.findByRole("heading", { name: "Nombre Nuevo" }),
  ).toBeTruthy();
  expect(sent("pilot.save")).toEqual([
    expect.objectContaining({
      fields: expect.objectContaining({
        publicName: "Nombre Nuevo",
        description: "Perfil privado de pruebas",
        country: "ES",
        simulators: ["LMU"],
      }),
    }),
  ]);
});

it("edits the pilot data in place, says who sees it and can cancel", async () => {
  const { user, sent } = mount();
  await user.click(await button(text.pilotEdit));
  expect(screen.getByText(text.pilotPrivate)).toBeTruthy();
  const car = screen.getByRole("textbox", { name: text.car });
  await user.type(car, "Un LMGT3");
  await user.click(screen.getByRole("button", { name: text.cancel }));
  expect(screen.queryByRole("textbox", { name: text.car })).toBeNull();
  expect(sent("pilot.save")).toHaveLength(0);
  await user.click(await button(text.pilotEdit));
  await user.type(screen.getByRole("textbox", { name: text.car }), "Un LMP2");
  await user.click(
    screen.getByRole("button", { name: "iRacing", pressed: false }),
  );
  await user.click(screen.getByRole("button", { name: text.pilotSave }));
  await waitFor(() =>
    expect(screen.queryByRole("textbox", { name: text.car })).toBeNull(),
  );
  expect(sent("pilot.save")).toEqual([
    expect.objectContaining({
      fields: expect.objectContaining({
        favoriteCar: "Un LMP2",
        // Un simulador guardado que no está en la lista no se pierde.
        simulators: ["LMU", "iracing"],
      }),
    }),
  ]);
});

async function openDelete(scene = "cuenta-tester") {
  const mounted = mount(scene);
  await mounted.user.click(
    await button(
      scene === "cuenta-a-medias" ? text.finishDelete : text.deleteAction,
    ),
  );
  const dialog = await screen.findByRole("alertdialog");
  return {
    ...mounted,
    dialog,
    field: within(dialog).getByRole("textbox"),
    confirm: within(dialog).getByRole("button", { name: text.deleteHold }),
  };
}

it("says that the pilot data on this PC is deleted too", async () => {
  const { user } = mount();
  await user.click(await button(text.deleteAction));
  expect(
    within(await screen.findByRole("alertdialog")).getByText(/datos de piloto/),
  ).toBeTruthy();
});

it("asks for the email and a held button before deleting", async () => {
  const { user, field, confirm, dialog, sent } = await openDelete();
  expect(within(dialog).getByText(text.deleteKept)).toBeTruthy();
  expect(within(dialog).queryByText(text.deleteBilling)).toBeNull();
  expect(confirm).toHaveProperty("disabled", true);
  await user.type(field, "otro@ejemplo.com");
  expect(confirm).toHaveProperty("disabled", true);
  await user.clear(field);
  await user.type(field, "Marco@Ejemplo.com");
  expect(confirm).toHaveProperty("disabled", false);
  hold(confirm, holdMs - 100);
  expect(sent("account.delete")).toHaveLength(0);
  hold(confirm, holdMs);
  await waitFor(() =>
    expect(sent("account.delete")).toEqual([
      { method: "account.delete", confirmEmail: "Marco@Ejemplo.com" },
    ]),
  );
  // La sesión se cierra: ya no queda nada de la cuenta en la pantalla.
  expect(await screen.findByText(text.enter)).toBeTruthy();
  expect(screen.queryByRole("alertdialog")).toBeNull();
});

it("warns a payer that the plan is cancelled and nothing is refunded", async () => {
  const { dialog } = await openDelete("cuenta-pro");
  expect(within(dialog).getByText(text.deleteBilling)).toBeTruthy();
  expect(within(dialog).getByText(text.deleteLostPro)).toBeTruthy();
});

it.each(["cuenta-borrado-cortado", "rejected"])(
  "never says deleted when the deletion is not confirmed (%s)",
  async (how) => {
    const { user, field, confirm, dialog, calls } = await openDelete(
      how === "rejected" ? "cuenta-tester" : how,
    );
    if (how === "rejected") {
      const original = calls.getMockImplementation();
      calls.mockImplementation(function (
        this: Client,
        request: Exclude<Request, { method: "window.close" }>,
        onSent?: () => void,
      ) {
        if (request.method === "account.delete")
          return Promise.reject(new HostFailure({ kind: "coreUnavailable" }));
        return original
          ? original.call(this, request, onSent)
          : (Client.prototype.request.call(
              this,
              request,
              onSent,
            ) as Promise<Reply>);
      });
    }
    await user.type(field, mail);
    hold(confirm, holdMs);
    if (how !== "rejected")
      expect(
        await within(dialog).findByText(text.deletion.unconfirmed),
      ).toBeTruthy();
    expect(document.body.textContent).not.toContain(text.deleted);
    expect(screen.queryByText(text.enter)).toBeNull();
    // Sigue pudiendo reintentar.
    await waitFor(() => expect(confirm).toHaveProperty("disabled", false));
  },
);

it("offers to finish a deletion that was left half way", async () => {
  const { user, field, confirm } = await openDelete("cuenta-a-medias");
  await user.type(field, mail);
  expect(confirm).toHaveProperty("disabled", false);
});

it("shows a warning from the license and renews with one button", async () => {
  const { user, sent } = mount("cuenta-tester-caduca");
  expect(await screen.findByText(/^Tu acceso caduca el 27/)).toBeTruthy();
  await user.click(await button(text.renewNow));
  expect(sent("account.check")).toHaveLength(1);
});

it("ends the session and offers to sign in again", async () => {
  const { user, sent } = mount();
  await user.click(await button(accountText.logout));
  await user.click(await button(accountText.login));
  expect(sent("account.choose")).toHaveLength(1);
});

it("keeps a failed logout visible without retrying it", async () => {
  const { user, calls, sent } = mount();
  await button(accountText.logout);
  await waitFor(async () =>
    expect(await button(accountText.logout)).toHaveProperty("disabled", false),
  );
  const real = Client.prototype.request;
  calls.mockRestore();
  const failing = vi
    .spyOn(Client.prototype, "request")
    .mockImplementation(function (this: Client, request, onSent) {
      return request.method === "account.logout"
        ? Promise.reject(new HostFailure({ kind: "coreUnavailable" }))
        : real.call(this, request, onSent);
    });
  await user.click(await button(accountText.logout));
  expect(await screen.findByText(accessText.logoutFailed)).toBeTruthy();
  expect(
    failing.mock.calls.filter(([r]) => r.method === "account.logout"),
  ).toHaveLength(1);
  expect(sent).toBeTruthy();
});

it("puts a half deleted account above everything else", async () => {
  mount("cuenta-a-medias");
  const finish = await button(text.finishDelete);
  const plan = screen.getByText(text.planTitle);
  expect(
    finish.compareDocumentPosition(plan) & Node.DOCUMENT_POSITION_FOLLOWING,
  ).toBeTruthy();
});

it("says why access is blocked even when the server reports a plan", async () => {
  mount("cuenta-bloqueada-caducada");
  await button(text.check);
  expect(
    screen.getByText("Hace falta volver a comprobar tu plan."),
  ).toBeTruthy();
});

it("keeps a level-one heading without a session", async () => {
  mount("ajustes-con-diseno");
  await button(accountText.login);
  expect(screen.getByRole("heading", { level: 1 })).toBeTruthy();
});

it("removes the photo at once and Undo saves it again", async () => {
  const photo = "/9j/2Q==";
  const original = Client.prototype.request;
  let saved: string | null = photo;
  const saves: (string | null)[] = [];
  vi.spyOn(Client.prototype, "request").mockImplementation(async function (
    this: Client,
    ...args: Parameters<typeof original>
  ) {
    const [request] = args;
    if (request.method === "pilot.save") {
      saved = request.fields.photo;
      saves.push(saved);
      const reply = await original.apply(this, [
        { ...request, fields: { ...request.fields, photo: null } },
      ]);
      if (reply.method !== "pilot.save") return reply;
      return {
        ...reply,
        value: {
          ...reply.value,
          fields: { ...reply.value.fields, photo: saved },
        },
      };
    }
    const reply = await original.apply(this, args);
    if (reply.method !== "pilot.load") return reply;
    return {
      ...reply,
      value: {
        ...reply.value,
        fields: { ...reply.value.fields, photo: saved },
      },
    };
  });
  window.history.replaceState(null, "", "/?escena=cuenta-tester");
  const user = userEvent.setup();
  render(
    <QueryClientProvider client={new QueryClient()}>
      <HostProvider>
        <CSPProvider disableStyleElements>
          <TooltipProvider>
            <ToastProvider>
              <Content />
              <ToastViewport closeLabel="Cerrar" />
            </ToastProvider>
          </TooltipProvider>
        </CSPProvider>
      </HostProvider>
    </QueryClientProvider>,
  );
  const camera = await button(text.photoChange);
  await waitFor(() =>
    expect((camera as HTMLButtonElement).disabled).toBe(false),
  );
  camera.focus();
  await user.keyboard("{Enter}");
  await user.click(
    await screen.findByRole("menuitem", { name: text.photoRemove }),
  );
  await user.click(await screen.findByText(undoText.undo));
  await waitFor(() => expect(saves).toEqual([null, photo]));
});

it("withdraws the photo Undo when a new photo is saved afterwards", async () => {
  const photo = "/9j/2Q==";
  const original = Client.prototype.request;
  let saved: string | null = photo;
  const saves: (string | null)[] = [];
  vi.spyOn(Client.prototype, "request").mockImplementation(async function (
    this: Client,
    ...args: Parameters<typeof original>
  ) {
    const [request] = args;
    if (request.method === "pilot.save") {
      saved = request.fields.photo;
      saves.push(saved);
      const reply = await original.apply(this, [
        { ...request, fields: { ...request.fields, photo: null } },
      ]);
      if (reply.method !== "pilot.save") return reply;
      return {
        ...reply,
        value: {
          ...reply.value,
          fields: { ...reply.value.fields, photo: saved },
        },
      };
    }
    const reply = await original.apply(this, args);
    if (reply.method !== "pilot.load") return reply;
    return {
      ...reply,
      value: {
        ...reply.value,
        fields: { ...reply.value.fields, photo: saved },
      },
    };
  });
  window.history.replaceState(null, "", "/?escena=cuenta-tester");
  const user = userEvent.setup();
  render(
    <QueryClientProvider client={new QueryClient()}>
      <HostProvider>
        <CSPProvider disableStyleElements>
          <TooltipProvider>
            <ToastProvider>
              <Content>
                <GrabPilot />
              </Content>
              <ToastViewport closeLabel="Cerrar" />
            </ToastProvider>
          </TooltipProvider>
        </CSPProvider>
      </HostProvider>
    </QueryClientProvider>,
  );
  const camera = await button(text.photoChange);
  await waitFor(() =>
    expect((camera as HTMLButtonElement).disabled).toBe(false),
  );
  camera.focus();
  await user.keyboard("{Enter}");
  await user.click(
    await screen.findByRole("menuitem", { name: text.photoRemove }),
  );
  await screen.findByText(undoText.undo);
  await act(() => grabbed.save({ photo: "/9j/4AAQ" }));
  await waitFor(() => expect(screen.queryByText(undoText.undo)).toBeNull());
  expect(saves).toEqual([null, "/9j/4AAQ"]);
});

it("does not switch buttons off while it checks the account, and keeps the press", async () => {
  const original = Client.prototype.request;
  let finish: (() => void) | undefined;
  const sent: string[] = [];
  vi.spyOn(Client.prototype, "request").mockImplementation(async function (
    this: Client,
    ...args: Parameters<typeof original>
  ) {
    sent.push(args[0].method);
    if (args[0].method === "account.refresh")
      await new Promise<void>((done) => {
        finish = done;
      });
    return original.apply(this, args);
  });
  window.history.replaceState(null, "", "/?escena=cuenta-tester");
  render(
    <QueryClientProvider client={new QueryClient()}>
      <HostProvider>
        <CSPProvider disableStyleElements>
          <TooltipProvider>
            <ToastProvider>
              <Content />
            </ToastProvider>
          </TooltipProvider>
        </CSPProvider>
      </HostProvider>
    </QueryClientProvider>,
  );
  await waitFor(() => expect(finish).toBeDefined());
  const password = (await button(text.changePassword)) as HTMLButtonElement;
  expect(password.disabled).toBe(false);
  fireEvent.click(password);
  expect(sent).not.toContain("account.portal");
  await act(async () => finish?.());
  await waitFor(() => expect(sent).toContain("account.portal"));
});

it("forgets the removed photo when the account changes, with Undo still in sight", async () => {
  const original = Client.prototype.request;
  const saves: (string | null)[] = [];
  vi.spyOn(Client.prototype, "request").mockImplementation(async function (
    this: Client,
    ...args: Parameters<typeof original>
  ) {
    const [request] = args;
    const reply = await original.apply(
      this,
      request.method === "pilot.save"
        ? [{ ...request, fields: { ...request.fields, photo: null } }]
        : args,
    );
    if (request.method === "pilot.save") saves.push(request.fields.photo);
    if (reply.method !== "pilot.load") return reply;
    return {
      ...reply,
      value: {
        ...reply.value,
        fields: { ...reply.value.fields, photo: "/9j/2Q==" },
      },
    };
  });
  window.history.replaceState(null, "", "/?escena=cuenta-tester");
  const user = userEvent.setup();
  render(
    <QueryClientProvider client={new QueryClient()}>
      <HostProvider>
        <CSPProvider disableStyleElements>
          <TooltipProvider>
            <ToastProvider>
              <GrabDrafts />
              <Content />
              <ToastViewport closeLabel="Cerrar" />
            </ToastProvider>
          </TooltipProvider>
        </CSPProvider>
      </HostProvider>
    </QueryClientProvider>,
  );
  const camera = await button(text.photoChange);
  camera.focus();
  await user.keyboard("{Enter}");
  await user.click(
    await screen.findByRole("menuitem", { name: text.photoRemove }),
  );
  await screen.findByText(undoText.undo);
  act(() => drafts.clear());
  await waitFor(() => expect(screen.queryByText(undoText.undo)).toBeNull());
  expect(saves).toEqual([null]);
});
