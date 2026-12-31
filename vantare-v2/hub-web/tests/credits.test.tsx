// @vitest-environment jsdom
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, it } from "vitest";
import { Creditos } from "../src/renderer/ui/ajustes/Creditos";

afterEach(cleanup);

// Licencia de Drama 3 (Fish Audio Community License 1.0), sección IV(a).
it("shows the attribution and the notice of the voice model", () => {
  render(<Creditos />);
  expect(screen.getByText("Built with Fish Audio")).toBeTruthy();
  const notice = document.body.textContent;
  expect(notice).toContain(
    "These Fish Audio Materials are licensed under the Fish Audio Community License, Version 1.0.",
  );
  expect(notice).toContain("Copyright © 39 AI, INC. All Rights Reserved.");
});
