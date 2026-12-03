// @vitest-environment jsdom
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import { externalPages, windowOpenGate } from "../src/main/external-pages";
import { SupportBlock } from "../src/renderer/ui/SupportBlock";

const invite = "https://discord.gg/wWjD7CPe74";

afterEach(cleanup);

// Issue 3036: «Soporte en Discord» se anuncia como ventaja de Pro.
it("ofrece «Soporte en Discord» como enlace a la invitación oficial, en ventana externa", () => {
  render(<SupportBlock />);
  const link = screen.getByRole("link", { name: "Soporte en Discord" });
  expect(link.getAttribute("href")).toBe(invite);
  expect(link.getAttribute("target")).toBe("_blank");
  expect(link.getAttribute("rel")).toBe("noopener noreferrer");
});

it("manda la invitación al navegador del sistema sin crear ninguna ventana", async () => {
  const open = vi.fn().mockResolvedValue(undefined);
  const handler = windowOpenGate(externalPages(open, () => 0));
  expect(handler({ url: invite })).toEqual({ action: "deny" });
  await vi.waitFor(() => expect(open).toHaveBeenCalledWith(invite));
  expect(open).toHaveBeenCalledOnce();
});

it("no abre ninguna otra dirección pedida como ventana nueva", async () => {
  const page = vi.fn();
  const handler = windowOpenGate(page);
  for (const url of [
    "https://discord.gg/vantare",
    `${invite}/`,
    `${invite}?x=1`,
    "http://discord.gg/wWjD7CPe74",
    "https://discord.gg.evil.test/wWjD7CPe74",
    "https://vantare.app/privacidad",
    "file:///etc/passwd",
  ])
    expect(handler({ url })).toEqual({ action: "deny" });
  expect(page).not.toHaveBeenCalled();
});
