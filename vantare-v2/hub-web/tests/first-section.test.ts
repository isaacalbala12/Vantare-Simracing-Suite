// @vitest-environment jsdom
import { expect, it } from "vitest";
import { createUi } from "../src/renderer/app/UiState";

it("opens on Home", () => {
  expect(createUi().getState().section).toBe("home");
});
