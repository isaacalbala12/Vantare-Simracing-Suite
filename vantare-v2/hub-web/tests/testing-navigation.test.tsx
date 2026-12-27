// @vitest-environment jsdom

import { act, fireEvent, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import type { CoreStatus, HostToUi } from "../src/contract/generated/contract";
import corpus from "../src/contract/generated/corpus.json";
import { coreKey } from "../src/renderer/app/Host";
import { useUi } from "../src/renderer/app/UiState";
import { Client } from "../src/renderer/bridge/client";
import { pruebasText as ui } from "../src/renderer/screens/testing/pruebas.es";
import {
  box,
  button,
  cache,
  reports,
  mount as screenMount,
  setup,
  teardown,
  tree,
} from "./pruebas-harness";

afterEach(teardown);

function OpenReports() {
  const navigate = useUi((state) => state.navigate);
  return (
    <button type="button" onClick={() => navigate("testing", "reports")}>
      Abrir aviso de informe
    </button>
  );
}
const mount = () => screenMount(<OpenReports />);
const listed = () =>
  screen.getByRole("button", { name: /QA · documentación de una prueba/ });
const notice = () => fireEvent.click(button("Abrir aviso de informe"));

it("shows a report's progress and goes back to writing without losing the text", async () => {
  await setup("testing-tester-community-reference");
  await mount();
  fireEvent.change(box(ui.field), { target: { value: "A medias" } });
  fireEvent.click(listed());
  expect(screen.getByRole("list", { name: ui.stepsLabel })).toBeTruthy();
  expect(screen.queryByRole("textbox", { name: ui.field })).toBeNull();
  fireEvent.click(button(ui.back));
  expect(box(ui.field).value).toBe("A medias");
});

it("returns from a report to the composer when a notice is opened", async () => {
  await setup("testing-tester-community-reference");
  await mount();
  fireEvent.click(listed());
  notice();
  expect(box(ui.field)).toBeTruthy();
  expect(listed()).toBeTruthy();
});

it("asks again for what was sent when a notice is opened", async () => {
  await setup("testing-tester-reports");
  await mount();
  const calls = vi.spyOn(Client.prototype, "request");
  notice();
  await waitFor(() =>
    expect(
      calls.mock.calls.some(
        ([request]) => request.method === "testing.refresh",
      ),
    ).toBe(true),
  );
});

it("keeps loaded reports visible when the service disconnects", async () => {
  await setup("testing-tester-community-reference");
  await mount();
  const calls = vi.spyOn(Client.prototype, "request");
  act(() =>
    cache.setQueryData(coreKey, {
      ...cache.getQueryData<CoreStatus>(coreKey),
      services: "unavailable",
    }),
  );
  notice();
  expect(listed()).toBeTruthy();
  expect(calls).not.toHaveBeenCalled();
});

it("never mentions contributions while reports cannot be sent", async () => {
  await setup("testing-tester-community-reference");
  await mount();
  expect(document.body.textContent).not.toMatch(/contribuci/i);
});

it.each(["edit", "local", "discard", "close"] as const)(
  "keeps the discard notice until the user resumes or closes the report (%s)",
  async (action) => {
    await setup("testing-tester-reports");
    const listeners = new Set<(message: HostToUi) => void>();
    const listen = Client.prototype.listen;
    vi.spyOn(Client.prototype, "listen").mockImplementation(function (
      this: Client,
      fn,
    ) {
      listeners.add(fn);
      const stop = listen.call(this, fn);
      return () => {
        listeners.delete(fn);
        return stop();
      };
    });
    const mounted = await mount();

    act(() => reports.editLocal({ title: "UNSAVED_PRIVATE_NOTE_A" }));
    const sample = (corpus.host as HostToUi[]).find(
      (m) => m.kind === "response" && m.result.method === "account.get",
    );
    if (sample?.kind !== "response" || sample.result.method !== "account.get")
      throw new Error("missing account fixture");
    const event: HostToUi = {
      kind: "event",
      event: {
        topic: "account",
        value: {
          ...sample.result.value,
          // Otra persona: repetir la misma cuenta ya no descarta nada (#3049).
          name: "Otra persona",
          session: "signedIn",
          gate: "none",
          verified: true,
          blocked: false,
        },
      },
    };
    act(() => {
      for (const receive of listeners) receive(event);
    });
    const warning =
      "La sesión ha cambiado y el informe sin guardar se ha descartado";
    expect(await screen.findByText(warning)).toBeTruthy();
    expect(screen.queryByText("UNSAVED_PRIVATE_NOTE_A")).toBeNull();
    await act(async () => {
      await reports.load();
      await reports.refresh();
    });
    act(() => {
      for (const receive of listeners) receive(event);
    });
    expect(screen.getByText(warning)).toBeTruthy();
    expect(reports.sessionDiscarded).toBe(true);
    await act(async () => {
      await reports.load();
    });
    if (action === "edit")
      act(() => reports.edit({ actionText: "Nuevo informe" }));
    else if (action === "local")
      act(() => reports.editLocal({ title: "Nueva nota" }));
    else if (action === "discard")
      await act(async () => {
        await reports.discard();
      });
    else {
      mounted.rerender(tree(<OpenReports />, false));
      mounted.rerender(tree(<OpenReports />));
    }
    expect(reports.sessionDiscarded).toBe(false);
    expect(screen.queryByText(warning)).toBeNull();
  },
);
it("opens a report notice without a lookup the host would deny to a non-tester", async () => {
  await setup("testing-reports");
  const calls = vi.spyOn(Client.prototype, "request");
  await mount();
  notice();
  expect(screen.queryByText(ui.mine)).toBeNull();
  expect(
    calls.mock.calls.filter(
      ([request]) => request.method === "testing.refresh",
    ),
  ).toEqual([]);
});
