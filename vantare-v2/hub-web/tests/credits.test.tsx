// @vitest-environment jsdom
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, it } from "vitest";
import { Creditos } from "../src/renderer/ui/ajustes/Creditos";

afterEach(cleanup);

// Licencia de Drama 3 (Fish Audio Community License 1.0), sección IV(a): la
// frase a la vista. El aviso acompaña a copias del modelo, que no repartimos.
it("shows the attribution of the voice model and nothing more", () => {
  render(<Creditos />);
  expect(screen.getByText("Built with Fish Audio")).toBeTruthy();
  expect(document.body.textContent).not.toContain("licensed");
});
