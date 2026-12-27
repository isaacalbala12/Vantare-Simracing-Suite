// @vitest-environment jsdom

import {
  act,
  fireEvent,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { Client } from "../src/renderer/bridge/client";
import { testingDiscardText as dialog } from "../src/renderer/i18n/testing-discard";
import { testingText } from "../src/renderer/screens/testing/es";
import { pruebasText as ui } from "../src/renderer/screens/testing/pruebas.es";
import {
  box,
  button,
  mount,
  reports,
  setup,
  teardown,
} from "./pruebas-harness";

afterEach(teardown);

it.each(["editor", "error"] as const)(
  "confirms discard from %s and preserves the draft when cancelled",
  async (source) => {
    await setup(
      source === "error" ? "testing-save-error" : "testing-tester-reports",
    );
    await mount();
    // Sin acceso de tester, el editor solo aparece si ya hay algo escrito.
    act(() => reports.edit({ observedText: "Conservar hasta confirmar" }));
    const calls = vi.spyOn(Client.prototype, "request");
    const discards = () =>
      calls.mock.calls.filter(
        ([request]) => request.method === "draft.discard",
      );
    fireEvent.click(button(ui.saveDraft));
    if (source === "error") await screen.findByText(testingText.failed);
    else await screen.findByRole("button", { name: ui.saved });
    const open = async () => {
      await waitFor(() =>
        expect(
          screen.getAllByRole("button", { name: ui.discard })[0],
        ).toHaveProperty("disabled", false),
      );
      fireEvent.click(screen.getAllByRole("button", { name: ui.discard })[0]);
      return screen.findByRole("alertdialog", { name: dialog.title });
    };
    let popup = await open();
    expect(discards()).toHaveLength(0);
    fireEvent.click(within(popup).getByRole("button", { name: dialog.cancel }));
    expect(box(ui.field).value).toBe("Conservar hasta confirmar");
    expect(discards()).toHaveLength(0);
    popup = await open();
    fireEvent.click(
      within(popup).getByRole("button", { name: dialog.confirm }),
    );
    await waitFor(() => expect(discards()).toHaveLength(1));
    await waitFor(() => expect(reports.fields.observedText).toBe(""));
  },
);
