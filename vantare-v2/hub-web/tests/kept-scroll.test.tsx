// @vitest-environment jsdom
// Lo recuperado nunca pelea con quien mueve la pantalla después (#3049).
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, render } from "@testing-library/react";
import { afterEach, expect, it } from "vitest";
import { KeptScroll } from "../src/renderer/app/KeptScroll";
import { UiProvider, useUi } from "../src/renderer/app/UiState";

afterEach(cleanup);

let openRace: (id: string) => void;
function Probe() {
  openRace = useUi((state) => state.openRace);
  return null;
}
/** Una lista cuyo contenido llega tarde: `room` es cuánto deja bajar. */
let room = 0;
function list(node: HTMLDivElement | null) {
  if (!node || Object.getOwnPropertyDescriptor(node, "scrollTop")) return;
  let top = 0;
  Object.defineProperty(node, "scrollTop", {
    get: () => top,
    set: (value: number) => {
      top = Math.min(value, room);
    },
  });
}
function screenWith() {
  const cache = new QueryClient();
  const tree = (open: boolean, rows: number) => (
    <QueryClientProvider client={cache}>
      <UiProvider>
        <Probe />
        <main>
          {open && (
            <>
              <div className="lista" ref={list}>
                {Array.from({ length: rows }, (_, row) => row).map((row) => (
                  <p key={row}>{row}</p>
                ))}
              </div>
              <KeptScroll section="calendar" />
            </>
          )}
        </main>
      </UiProvider>
    </QueryClientProvider>
  );
  const ui = render(tree(true, 1));
  const node = () => document.querySelector(".lista") as HTMLDivElement;
  return {
    node,
    show: (open: boolean, rows = 1) => ui.rerender(tree(open, rows)),
    /** Baja hasta 120, sale, y deja la vuelta sin contenido todavía. */
    async leaveAt120() {
      room = 500;
      node().scrollTop = 120;
      await act(async () => {
        node().dispatchEvent(new Event("scroll"));
      });
      ui.rerender(tree(false, 1));
      room = 0;
    },
  };
}
const settle = () => act(() => new Promise((done) => setTimeout(done, 0)));

it("recupera el sitio cuando llega el contenido", async () => {
  const page = screenWith();
  await page.leaveAt120();
  page.show(true);
  expect(page.node().scrollTop).toBe(0);
  room = 500;
  page.show(true, 5);
  await settle();
  expect(page.node().scrollTop).toBe(120);
});

it("si algo lo mueve antes, por código, ya no lo toca", async () => {
  const page = screenWith();
  await page.leaveAt120();
  page.show(true);
  // Un scrollIntoView o un foco: sin rueda, ratón ni teclado.
  room = 500;
  page.node().scrollTop = 40;
  page.show(true, 5);
  await settle();
  expect(page.node().scrollTop).toBe(40);
});

it("abierta con un destino concreto no recupera el sitio", async () => {
  const page = screenWith();
  await page.leaveAt120();
  act(() => openRace("spa"));
  room = 500;
  page.show(true);
  await settle();
  expect(page.node().scrollTop).toBe(0);
});
