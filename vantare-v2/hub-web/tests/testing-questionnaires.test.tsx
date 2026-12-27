// @vitest-environment jsdom

import { act, fireEvent, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import {
  type CoreStatus,
  testingAnswerNoteMaxChars,
} from "../src/contract/generated/contract";
import { coreKey } from "../src/renderer/app/Host";
import { Client } from "../src/renderer/bridge/client";
import { testingQuestionnairesText as text } from "../src/renderer/i18n/testing-questionnaires";
import { pruebasText as ui } from "../src/renderer/screens/testing/pruebas.es";
import {
  box,
  button,
  cache,
  mount as screenMount,
  setup,
  teardown,
} from "./pruebas-harness";

afterEach(teardown);
beforeEach(() => setup("testing-tester-reports"));

async function mount(scene?: string) {
  if (scene) window.history.replaceState(null, "", `/?escena=${scene}`);
  await screenMount();
}
/** Elige una nota: con eso aparecen el comentario y «Guardar nota». */
async function select(score = 3) {
  fireEvent.click(await screen.findByRole("button", { name: String(score) }));
}
const note = () => box(ui.note);
const save = () => button(ui.saveScore);
const answered = (calls: { mock: { calls: unknown[][] } }) =>
  calls.mock.calls
    .map((call) => call[0] as { method: string })
    .filter((request) => request.method === "testing.answer");

it("sends the selected score and edited note only after explicit save and prevents double submission", async () => {
  await mount();
  const calls = vi.spyOn(Client.prototype, "request");
  await select(5);
  fireEvent.change(note(), { target: { value: "Comentario editado" } });
  expect(answered(calls)).toHaveLength(0);
  const button = save();
  fireEvent.click(button);
  fireEvent.click(button);
  await waitFor(() => expect(answered(calls)).toHaveLength(1));
  expect(answered(calls)[0]).toEqual({
    method: "testing.answer",
    id: "15350000-0000-0000-0000-000000000001",
    score: 5,
    note: "Comentario editado",
  });
  await waitFor(() => expect(save().disabled).toBe(false));
  expect(note().value).toBe("Comentario editado");
});
it("explains a rejected answer and preserves its explicit note without resending", async () => {
  await mount("testing-tester-questionnaire-note-rejected");
  const calls = vi.spyOn(Client.prototype, "request");
  await select();
  fireEvent.change(note(), { target: { value: "Comentario que conservo" } });
  fireEvent.click(save());
  const alert = await screen.findByRole("alert");
  expect(alert.textContent).toContain(text.rejected);
  expect(alert.textContent).toContain(text.rejectedHelp);
  expect(note().value).toBe("Comentario que conservo");
  expect(answered(calls)).toHaveLength(1);
  expect(answered(calls)[0]).toMatchObject({ note: "Comentario que conservo" });
});
it("preloads the prior score and note and sends an intentional empty note", async () => {
  await mount("testing-tester-questionnaire-note");
  await select(4);
  expect(note().value).toBe("Comentario guardado anteriormente.");
  expect(
    screen.getByRole("button", { name: "4" }).getAttribute("aria-pressed"),
  ).toBe("true");
  const calls = vi.spyOn(Client.prototype, "request");
  fireEvent.change(note(), { target: { value: "" } });
  fireEvent.click(save());
  await waitFor(() => expect(answered(calls)).toHaveLength(1));
  expect(answered(calls)[0]).toEqual({
    method: "testing.answer",
    id: "15350000-0000-0000-0000-000000000001",
    score: 4,
    note: "",
  });
});
it("validates the scalar character limit after saving is attempted and keeps the text", async () => {
  await mount();
  await select();
  const calls = vi.spyOn(Client.prototype, "request");
  const long = "😀".repeat(testingAnswerNoteMaxChars + 1);
  const tooLong = text.noteTooLong(testingAnswerNoteMaxChars);
  fireEvent.change(note(), { target: { value: long } });
  expect(screen.queryByText(tooLong)).toBeNull();
  fireEvent.click(save());
  expect(await screen.findByText(tooLong)).toBeTruthy();
  expect(note().value).toBe(long);
  expect(answered(calls)).toHaveLength(0);
  fireEvent.change(note(), {
    target: { value: "😀".repeat(testingAnswerNoteMaxChars) },
  });
  expect(screen.queryByText(tooLong)).toBeNull();
  fireEvent.click(save());
  await waitFor(() => expect(answered(calls)).toHaveLength(1));
});
it("keeps a local note but disables saving when the core disconnects", async () => {
  await mount();
  await select();
  fireEvent.change(note(), { target: { value: "LOCAL_ONLY" } });
  const calls = vi.spyOn(Client.prototype, "request");
  act(() =>
    cache.setQueryData(coreKey, {
      ...cache.getQueryData<CoreStatus>(coreKey),
      services: "unavailable",
    }),
  );
  await waitFor(() => expect(save().disabled).toBe(true));
  expect(note().value).toBe("LOCAL_ONLY");
  fireEvent.click(save());
  expect(calls).not.toHaveBeenCalled();
});
