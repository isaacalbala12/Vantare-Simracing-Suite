// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { SectionChromeProvider } from "../src/renderer/app/SectionChrome";
import { Sidebar } from "../src/renderer/ui/Frame";

afterEach(cleanup);
function mount(collapsed: boolean, floating = false) {
  const select = vi.fn(),
    search = vi.fn(),
    float = vi.fn(),
    entry = vi.fn(),
    locked = vi.fn();
  render(
    <SectionChromeProvider>
      <Sidebar
        label="Navegación"
        active="launcher"
        current="launcher"
        collapsed={collapsed}
        floating={floating}
        onFloating={float}
        items={[
          { id: "home", label: "Inicio", glyph: "house", count: 2 },
          { id: "launcher", label: "Lanzador", glyph: "rocket" },
          {
            id: "studio",
            label: "Studio",
            glyph: "layers",
            locked: "Acceso sin verificar",
          },
        ]}
        footer={[
          { id: "settings", label: "Ajustes", glyph: "sliders-horizontal" },
        ]}
        onSelect={select}
        search={{ label: "Buscar", shortcut: "Ctrl K", run: search }}
        title="Lanzador"
        entries={[
          { id: "a", label: "Resumen", glyph: "layers", run: entry },
          {
            id: "b",
            label: "Novedades",
            glyph: "flag",
            locked: "Acceso sin verificar",
            run: locked,
          },
        ]}
        account={{
          label: "MV, cuenta",
          name: "Marco Vidal",
          plan: "Tester",
          avatar: <i />,
        }}
      />
    </SectionChromeProvider>,
  );
  return { select, search, float, entry, locked };
}
const button = (name: string | RegExp) => screen.getByRole("button", { name });

it("la tira se recorre con las flechas con un solo salto de tabulador", () => {
  const { select } = mount(false);
  const launcher = button("Lanzador");
  expect(launcher.getAttribute("aria-current")).toBe("page");
  expect(launcher.tabIndex).toBe(0);
  expect(launcher.title).toBe("Lanzador");
  const home = button(/^Inicio/u);
  expect(home.tabIndex).toBe(-1);
  launcher.focus();
  fireEvent.keyDown(launcher, { key: "ArrowUp" });
  expect(document.activeElement).toBe(home);
  expect(home.tabIndex).toBe(0);
  fireEvent.keyDown(home, { key: "End" });
  expect(document.activeElement).toBe(button("Studio"));
  fireEvent.click(home);
  expect(select).toHaveBeenCalledWith("home");
});
it("una sección o un apartado bloqueado dice por qué y no se abre", () => {
  const { select, locked } = mount(false);
  for (const name of ["Studio", /^Novedades/u]) {
    const item = button(name);
    expect(item.getAttribute("aria-disabled")).toBe("true");
    expect(item.title).toBe("Acceso sin verificar");
    fireEvent.click(item);
  }
  expect(select).not.toHaveBeenCalled();
  expect(locked).not.toHaveBeenCalled();
});
it("abre el buscador y un apartado, y la cuenta lleva nombre y plan", () => {
  const { search, entry, select } = mount(false);
  fireEvent.click(button(/^Buscar/u));
  fireEvent.click(button("Resumen"));
  fireEvent.click(button(/^Marco Vidal/u));
  expect(search).toHaveBeenCalledOnce();
  expect(entry).toHaveBeenCalledOnce();
  expect(select).toHaveBeenCalledWith("account");
});
it("plegado conserva los nombres y el icono activo abre el menú flotando", () => {
  const { float, select } = mount(true);
  for (const name of [
    "Inicio 2",
    "Lanzador",
    "Buscar",
    "Ajustes",
    "MV, cuenta",
  ])
    expect(button(name)).toBeTruthy();
  expect(button("Lanzador").getAttribute("aria-expanded")).toBe("false");
  fireEvent.click(button("Lanzador"));
  expect(float).toHaveBeenCalledWith(true);
  expect(select).not.toHaveBeenCalled();
});
it("si la sección abierta no está en la tira, el tabulador entra por la primera", () => {
  render(
    <SectionChromeProvider>
      <Sidebar
        label="Secciones"
        active=""
        current="account"
        collapsed={false}
        floating={false}
        onFloating={() => {}}
        items={[
          { id: "a", label: "Uno", glyph: "house" },
          { id: "b", label: "Dos", glyph: "house" },
        ]}
        footer={[]}
        onSelect={() => {}}
        search={{ label: "Buscar", shortcut: "Ctrl K", run: () => {} }}
        title="Cuenta"
        account={{ label: "Cuenta", name: "", plan: "", avatar: null }}
      />
    </SectionChromeProvider>,
  );
  expect(button("Uno").tabIndex).toBe(0);
  expect(button("Dos").tabIndex).toBe(-1);
});
