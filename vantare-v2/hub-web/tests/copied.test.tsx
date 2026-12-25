// @vitest-environment jsdom
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
} from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { CopyLabel, copiedMs, useCopied } from "../src/renderer/ui/Copied";

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

function CopyButton() {
  const { copied, flash } = useCopied();
  return (
    <button type="button" onClick={flash}>
      <CopyLabel copied={copied}>Copiar informe</CopyLabel>
    </button>
  );
}

test("«Copiar» pasa a «Copiado» unos segundos y vuelve", () => {
  vi.useFakeTimers();
  render(<CopyButton />);
  const button = screen.getByRole("button", { name: "Copiar informe" });
  fireEvent.click(button);
  expect(button.textContent).toBe("Copiado");
  expect(button.querySelector("svg")).not.toBeNull();
  // Otro toque vuelve a contar desde el principio.
  act(() => vi.advanceTimersByTime(copiedMs - 100));
  fireEvent.click(button);
  act(() => vi.advanceTimersByTime(copiedMs - 100));
  expect(button.textContent).toBe("Copiado");
  act(() => vi.advanceTimersByTime(100));
  expect(button.textContent).toBe("Copiar informe");
});
