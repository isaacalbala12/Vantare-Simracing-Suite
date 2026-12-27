// @vitest-environment jsdom
import { cleanup, render } from "@testing-library/react";
import { afterEach, expect, it } from "vitest";
import { WidgetThumb } from "../src/renderer/ui/widgets/WidgetThumb";

afterEach(cleanup);
it("preserves the default fit used by Studio and other thumbnail consumers", () => {
  const { container } = render(<WidgetThumb kind="delta" />);
  const thumbnail = container.querySelector(".v-widget-thumbnail");
  if (thumbnail instanceof SVGElement)
    expect(thumbnail.getAttribute("preserveAspectRatio")).toBeNull();
  else expect((thumbnail as HTMLImageElement).style.objectFit).toBe("contain");
});
