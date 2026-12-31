// @vitest-environment jsdom
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { useState } from "react";
import { afterEach, expect, it } from "vitest";
import { frameText } from "../src/renderer/i18n/frame";
import { Callout } from "../src/renderer/ui/Data";
import { TitleBar } from "../src/renderer/ui/Frame";
import { TooltipProvider } from "../src/renderer/ui/Layers";

afterEach(cleanup);

let second: (value: boolean) => void;
// Como los avisos de verdad: cada uno aparece por su cuenta.
function Second() {
  const [on, setOn] = useState(false);
  second = setOn;
  return on ? <Callout tone="warn" title="Segundo" /> : null;
}
const shown = () =>
  [...document.querySelectorAll(".v-callout[data-shown]")].map(
    (notice) => notice.textContent,
  );

it("anuncia el segundo aviso y deja llegar a él", async () => {
  render(
    <TooltipProvider>
      <TitleBar
        notice={
          <>
            <Callout tone="err" title="Primero" />
            <Second />
          </>
        }
      />
    </TooltipProvider>,
  );
  expect(shown()).toEqual(["Primero"]);
  expect(screen.queryByRole("button", { name: /siguiente/ })).toBeNull();
  act(() => second(true));
  const more = await screen.findByRole("button", {
    name: frameText.nextNotice("Segundo"),
  });
  expect(more.textContent).toBe("+1");
  expect(shown()).toEqual(["Primero"]);
  expect(screen.getByText(frameText.otherNotices(["Segundo"]))).toBeTruthy();
  fireEvent.click(more);
  expect(shown()).toEqual(["Segundo"]);
  expect(more.getAttribute("aria-label")).toBe(frameText.nextNotice("Primero"));
  act(() => second(false));
  await waitFor(() => expect(shown()).toEqual(["Primero"]));
  expect(screen.queryByRole("button", { name: /siguiente/ })).toBeNull();
});
