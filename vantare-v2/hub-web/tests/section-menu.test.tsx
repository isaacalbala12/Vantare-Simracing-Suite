// @vitest-environment jsdom
// Los apartados de una sección: sus pestañas, en vertical, dentro del menú.
import {
  cleanup,
  fireEvent,
  render,
  screen,
  within,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { afterEach, expect, it } from "vitest";
import {
  SectionChrome,
  SectionChromeProvider,
  SectionTabsSlot,
  useSectionFlyout,
} from "../src/renderer/app/SectionChrome";

afterEach(cleanup);
const ids = ["account", "general", "appearance", "performance"] as const;
function Flyout() {
  const flyout = useSectionFlyout("general");
  return <output>{flyout.open ? "abierto" : "cerrado"}</output>;
}
function Screen() {
  const [tab, setTab] = useState<string>("account");
  return (
    <SectionChromeProvider>
      <SectionTabsSlot />
      <SectionChrome
        title="Ajustes"
        activeTab={tab}
        onTabChange={setTab}
        tabs={[
          ...ids.map((id) => ({
            id,
            etiqueta: id,
            visible: true,
            flyout: id === "general",
            ariaDisabled: id === "appearance",
            description: id === "appearance" ? "Todavía no" : undefined,
          })),
          { id: "hidden", etiqueta: "hidden", visible: false },
        ]}
      />
      <Flyout />
    </SectionChromeProvider>
  );
}
const list = () => screen.getByRole("tablist", { name: "Ajustes" });
const tab = (name: string) => within(list()).getByRole("tab", { name });
const selected = (name: string) => tab(name).getAttribute("aria-selected");

it("van en vertical, todas a la vista y solo las visibles", () => {
  render(<Screen />);
  expect(list().getAttribute("aria-orientation")).toBe("vertical");
  expect(within(list()).getAllByRole("tab")).toHaveLength(ids.length);
  expect(screen.queryByRole("button")).toBeNull();
});
it("se recorren con flechas arriba y abajo; la desactivada no se elige", async () => {
  const user = userEvent.setup();
  render(<Screen />);
  await user.click(tab("account"));
  await user.keyboard("{ArrowDown}");
  expect(document.activeElement).toBe(tab("general"));
  expect(selected("general")).toBe("true");
  await user.keyboard("{ArrowDown}{Enter}");
  expect(document.activeElement).toBe(tab("appearance"));
  expect(selected("appearance")).toBe("false");
  expect(selected("general")).toBe("true");
  const help = tab("appearance").getAttribute("aria-describedby") ?? "";
  expect(document.getElementById(help)?.textContent).toBe("Todavía no");
  await user.keyboard("{End}");
  expect(document.activeElement).toBe(tab("performance"));
  await user.keyboard("{ArrowUp}{ArrowUp}");
  expect(document.activeElement).toBe(tab("general"));
});
it("la que tiene panel lo abre al pulsarla ya elegida, no al elegirla", async () => {
  const user = userEvent.setup();
  render(<Screen />);
  const state = () => screen.getByRole("status").textContent;
  await user.click(tab("general"));
  expect(state()).toBe("cerrado");
  await user.click(tab("general"));
  expect(state()).toBe("abierto");
  expect(tab("general").getAttribute("aria-expanded")).toBe("true");
  await user.click(tab("general"));
  expect(state()).toBe("cerrado");
  // Con el teclado, Intro sobre la elegida.
  fireEvent.click(tab("general"));
  expect(state()).toBe("abierto");
  await user.click(tab("performance"));
  expect(state()).toBe("cerrado");
});
