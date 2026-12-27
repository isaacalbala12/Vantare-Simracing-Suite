// @vitest-environment jsdom
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, it } from "vitest";
import { cuentaText } from "../src/renderer/i18n/account.es";
import { PlansArt } from "../src/renderer/ui/onboarding/PlansArt";

afterEach(cleanup);

// Decisión de producto: tres planes a precio normal; aquí caben Gratis y Pro.
it("offers Gratis and Pro at the normal prices, with the texts of Cuenta", () => {
  const { container } = render(<PlansArt onPrices={() => {}} />);
  expect(
    screen.getAllByRole("heading", { level: 2 }).map((h) => h.textContent),
  ).toEqual([cuentaText.planNames.free, cuentaText.planNames.pro]);
  const { proMonthly, proAnnual } = cuentaText.tariffs;
  for (const text of [
    cuentaText.freePlan,
    cuentaText.freeHelp,
    proMonthly.gets,
    `${proMonthly.price} ${proMonthly.per}`,
    `o ${proAnnual.price} ${proAnnual.per}`,
  ])
    expect(screen.getByText(text)).toBeTruthy();
  expect(container.textContent).not.toMatch(
    /Pro Plus|3,99|6,99|(?<!5)9,99|Primer mes|lanzamiento/i,
  );
  expect(screen.getAllByRole("button").map((b) => b.textContent)).toEqual([
    "Elegir Pro",
  ]);
});
