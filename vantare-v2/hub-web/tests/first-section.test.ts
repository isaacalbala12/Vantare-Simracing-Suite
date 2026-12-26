// @vitest-environment jsdom
import { expect, it } from "vitest";
import { createUi } from "../src/renderer/app/UiState";

it("opens on Home", () => {
  expect(createUi().getState().section).toBe("home");
});
it("va atrás y adelante por las secciones visitadas", () => {
  const ui = createUi();
  const { navigate, back, forward } = ui.getState();
  back();
  expect(ui.getState().section).toBe("home");
  navigate("studio");
  navigate("studio");
  navigate("settings");
  back();
  expect(ui.getState().section).toBe("studio");
  forward();
  expect(ui.getState().section).toBe("settings");
  back();
  back();
  navigate("calendar");
  forward();
  expect(ui.getState().section).toBe("calendar");
  expect(ui.getState().history).toEqual(["home", "calendar"]);
});
