// @vitest-environment jsdom
import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { UpcomingLayout } from "../src/renderer/ui/UpcomingLayout";

afterEach(cleanup);
it("shows only the Strategy teaser and opens Roadmap by keyboard", async () => {
  const onRoadmap = vi.fn();
  const user = userEvent.setup();
  render(<UpcomingLayout module="strategy" onRoadmap={onRoadmap} />);
  expect(
    screen.getByRole("heading", { name: "Estrategia", level: 1 }),
  ).toBeTruthy();
  for (const name of [
    "Plan de paradas",
    "Combustible y desgaste",
    "Ajustes en carrera",
  ])
    expect(screen.getByRole("heading", { name })).toBeTruthy();
  expect(screen.queryByRole("spinbutton")).toBeNull();
  expect(screen.queryByRole("textbox")).toBeNull();
  expect(screen.getAllByRole("button")).toHaveLength(1);
  expect(screen.getAllByText("Próximamente")).toHaveLength(2);
  await user.tab();
  await user.keyboard("{Enter}");
  expect(onRoadmap).toHaveBeenCalledOnce();
});
