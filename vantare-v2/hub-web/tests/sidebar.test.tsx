// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { Sidebar, SidebarProfiles } from "../src/renderer/ui/Frame";
import { TooltipProvider } from "../src/renderer/ui/Layers";

afterEach(cleanup);
function mount(collapsed: boolean) {
  const select = vi.fn(),
    search = vi.fn(),
    open = vi.fn(),
    add = vi.fn();
  render(
    <TooltipProvider>
      <Sidebar
        label="Navegación"
        active="launcher"
        collapsed={collapsed}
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
        profiles={
          <SidebarProfiles
            label="Perfiles"
            add={{ label: "Nuevo perfil", run: add }}
            profiles={[
              {
                id: "a",
                name: "Carrera LMU",
                label: "Abrir el perfil Carrera LMU",
                favorite: "Favorito",
                open,
              },
            ]}
          />
        }
        account={{
          label: "MV, cuenta",
          name: "Marco Vidal",
          plan: "Tester",
          avatar: <i />,
        }}
      />
    </TooltipProvider>,
  );
  return { select, search, open, add };
}
it("se recorre con las flechas con un solo salto de tabulador", () => {
  const { select } = mount(false);
  const launcher = screen.getByRole("button", { name: "Lanzador" });
  expect(launcher.getAttribute("aria-current")).toBe("page");
  expect(launcher.tabIndex).toBe(0);
  const home = screen.getByRole("button", { name: /^Inicio/u });
  expect(home.tabIndex).toBe(-1);
  fireEvent.keyDown(launcher, { key: "ArrowUp" });
  expect(document.activeElement).toBe(home);
  fireEvent.click(home);
  expect(select).toHaveBeenCalledWith("home");
});
it("una sección bloqueada dice por qué y no se abre", () => {
  const { select } = mount(false);
  const studio = screen.getByRole("button", { name: "Studio" });
  expect(studio.getAttribute("aria-disabled")).toBe("true");
  expect(studio.title).toBe("Acceso sin verificar");
  fireEvent.click(studio);
  expect(select).not.toHaveBeenCalled();
});
it("abre el buscador, un perfil y uno nuevo", () => {
  const { search, open, add } = mount(false);
  fireEvent.click(screen.getByRole("button", { name: /^Buscar/u }));
  fireEvent.click(
    screen.getByRole("button", { name: "Abrir el perfil Carrera LMU" }),
  );
  fireEvent.click(screen.getByRole("button", { name: "Nuevo perfil" }));
  for (const run of [search, open, add]) expect(run).toHaveBeenCalledOnce();
});
it("plegado conserva los nombres para el lector y esconde los perfiles", () => {
  mount(true);
  for (const name of [
    "Inicio 2",
    "Lanzador",
    "Buscar",
    "Ajustes",
    "MV, cuenta",
  ])
    expect(screen.getByRole("button", { name })).toBeTruthy();
  expect(screen.queryByRole("region", { name: "Perfiles" })).toBeNull();
});
it("si la sección abierta no está en la lista, el tabulador entra por la primera", () => {
  const item = (id: string, label: string) => ({
    id,
    label,
    glyph: "house" as const,
  });
  render(
    <Sidebar
      label="Secciones"
      active="oculta"
      collapsed={false}
      items={[item("a", "Uno"), item("b", "Dos")]}
      footer={[]}
      onSelect={() => {}}
      search={{ label: "Buscar", shortcut: "Ctrl K", run: () => {} }}
      account={{ label: "Cuenta", name: "", plan: "", avatar: null }}
    />,
  );
  const first = screen.getByRole("button", { name: "Uno" });
  const last = screen.getByRole("button", { name: "Dos" });
  expect(first.tabIndex).toBe(0);
  first.focus();
  for (const [key, target] of [
    ["ArrowDown", last],
    ["Home", first],
    ["End", last],
    ["ArrowUp", first],
  ] as const) {
    fireEvent.keyDown(document.activeElement as Element, { key });
    expect(document.activeElement).toBe(target);
    expect(target.tabIndex).toBe(0);
  }
  expect(last.tabIndex).toBe(-1);
});
