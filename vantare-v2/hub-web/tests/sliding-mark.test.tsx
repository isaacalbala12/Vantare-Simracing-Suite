// @vitest-environment jsdom
import { act, cleanup, render } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { SlidingMark } from "../src/renderer/ui/SlidingMark";

// jsdom no maqueta: cada botón dice dónde está con `data-box="x,y,ancho,alto"`.
const read = (index: number) =>
  function (this: HTMLElement) {
    return Number(this.dataset.box?.split(",")[index] ?? 0);
  };
let resized: () => void = () => {};
beforeEach(() => {
  const names = ["offsetLeft", "offsetTop", "offsetWidth", "offsetHeight"];
  for (const [index, name] of names.entries())
    vi.spyOn(
      HTMLElement.prototype,
      name as "offsetWidth",
      "get",
    ).mockImplementation(read(index));
  vi.stubGlobal(
    "ResizeObserver",
    class {
      constructor(callback: () => void) {
        resized = callback;
      }
      observe() {}
      disconnect() {}
    },
  );
});
afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

function Group({ on, motion }: { on: number; motion?: string }) {
  return (
    <div data-motion={motion}>
      <div>
        {["2,3,40,20", "44,3,60,20"].map((box, index) => (
          <button
            type="button"
            key={box}
            data-box={box}
            aria-pressed={on === index}
          >
            {index}
          </button>
        ))}
        <SlidingMark />
      </div>
    </div>
  );
}
const find = (selector: string) => {
  const node = document.querySelector<HTMLElement>(selector);
  if (!node) throw new Error(`no está ${selector}`);
  return node;
};
const mark = () => find(".v-slide-mark");
const geometry = () => [
  mark().style.transform,
  mark().style.width,
  mark().style.height,
];

test("mide lo elegido, sin viaje al aparecer, y se desliza al cambiar", async () => {
  const view = render(<Group on={0} />);
  expect(geometry()).toEqual(["translate(2px, 3px)", "40px", "20px"]);
  expect(mark().dataset.ready).toBe("");
  await act(async () => view.rerender(<Group on={1} />));
  expect(geometry()).toEqual(["translate(44px, 3px)", "60px", "20px"]);
});
test("sigue el cambio de tamaño de la opción elegida", () => {
  render(<Group on={0} />);
  find("button").dataset.box = "2,5,48,30";
  act(() => resized());
  expect(geometry()).toEqual(["translate(2px, 5px)", "48px", "30px"]);
});
test("con «reducir movimiento» se coloca pero no se desliza", async () => {
  const view = render(<Group on={0} motion="reduced" />);
  await act(async () => view.rerender(<Group on={1} motion="reduced" />));
  expect(geometry()).toEqual(["translate(44px, 3px)", "60px", "20px"]);
  expect(mark().dataset.ready).toBeUndefined();
});
test("sin nada elegido la marca no se ve", async () => {
  const view = render(<Group on={0} />);
  await act(async () => view.rerender(<Group on={-1} />));
  expect(mark().dataset.on).toBeUndefined();
});
