// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { FloatingPanel } from "../src/renderer/ui/kit/Floating";

afterEach(cleanup);

it("Escape lo cierra aunque el foco siga en quien lo abrió", () => {
  const close = vi.fn();
  render(
    <>
      <button type="button" data-flyout-trigger="uno">
        Abrir
      </button>
      <FloatingPanel open onClose={close} trigger="uno" title="Panel" count={0}>
        {null}
      </FloatingPanel>
    </>,
  );
  fireEvent.keyDown(screen.getByRole("button", { name: "Abrir" }), {
    key: "Escape",
  });
  expect(close).toHaveBeenCalled();
});
