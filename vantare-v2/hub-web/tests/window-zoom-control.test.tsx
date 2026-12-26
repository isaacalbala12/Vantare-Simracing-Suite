// @vitest-environment jsdom

import { CSPProvider } from "@base-ui/react/csp-provider";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
} from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { Tamano, useTamanoVisto } from "../src/renderer/ui/ajustes/Tamano";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});
function size(width: number, height: number) {
  vi.stubGlobal("innerWidth", width);
  vi.stubGlobal("innerHeight", height);
}
function Fila({
  value,
  onChange,
}: {
  value: number;
  onChange: (value: number) => void;
}) {
  return (
    <>
      <Tamano value={value} disabled={false} onChange={onChange} />
      <p>{useTamanoVisto(value)}</p>
    </>
  );
}
function mount(value: number) {
  const onChange = vi.fn();
  render(
    <CSPProvider disableStyleElements>
      <Fila value={value} onChange={onChange} />
    </CSPProvider>,
  );
  return onChange;
}
const level = (name: string) =>
  screen.getByRole("button", { name }) as HTMLButtonElement;
const off = (name: string) =>
  level(name).disabled || level(name).hasAttribute("data-disabled");
it("disables unattainable levels, then enables them on resize without sending a save", () => {
  size(1280, 720);
  const change = mount(100);
  expect(off("110 %")).toBe(true);
  fireEvent.click(level("110 %"));
  expect(change).not.toHaveBeenCalled();
  act(() => {
    size(1920, 1080);
    fireEvent(window, new Event("resize"));
  });
  expect(off("110 %")).toBe(false);
  expect(change).not.toHaveBeenCalled();
  fireEvent.click(level("110 %"));
  expect(change).toHaveBeenCalledExactlyOnceWith(110);
});
it("says the effective ceiling while preserving a larger saved request", () => {
  size(1440, 900);
  const change = mount(125);
  expect(screen.getByText("En esta ventana se ve al 112,5 %.")).toBeTruthy();
  expect(off("125 %")).toBe(true);
  act(() => {
    size(1920, 1080);
    fireEvent(window, new Event("resize"));
  });
  expect(screen.queryByText(/En esta ventana/)).toBeNull();
  expect(off("125 %")).toBe(false);
  expect(change).not.toHaveBeenCalled();
});
it("ignores the invisible Windows frame and Chromium's page zoom when deriving the ceiling", () => {
  size(1280, 720);
  vi.stubGlobal("outerWidth", 1456);
  vi.stubGlobal("outerHeight", 908);
  vi.stubGlobal("vantare", { viewport: () => ({ width: 1440, height: 900 }) });
  mount(125);
  expect(screen.getByText("En esta ventana se ve al 112,5 %.")).toBeTruthy();
});
