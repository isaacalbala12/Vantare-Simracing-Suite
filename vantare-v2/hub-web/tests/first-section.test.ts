// @vitest-environment jsdom
import { afterEach, expect, it } from "vitest";
import { createUi } from "../src/renderer/app/UiState";

afterEach(() => window.history.replaceState(null, "", "/"));

it("opens on Home; only the test scenes start in Settings", () => {
  expect(createUi().getState().section).toBe("home");
  window.history.replaceState(null, "", "/?escena=ajustes-base");
  expect(createUi().getState().section).toBe("settings");
});
