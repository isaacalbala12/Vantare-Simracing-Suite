import { readFile } from "node:fs/promises";
import { resolve } from "node:path";
import { expect, it } from "vitest";
import { cuentaText, foundersCopy } from "../src/renderer/i18n/account.es";
import { perMonth, perYear } from "../src/renderer/i18n/plan-price";

const source = await readFile(
  resolve(
    import.meta.dirname,
    "../../native/hub/src/services/view/founders.rs",
  ),
  "utf8",
);
it("keeps the Pro prices shown in Cuenta equal to the frozen GPUI source", () => {
  const prices = [...source.matchAll(/"(Pro · [^"]+)"/g)].map(
    (match) => match[1],
  );
  const { proMonthly, proAnnual, founders } = cuentaText.tariffs;
  expect([
    `Pro · ${perMonth(proMonthly.price)}`,
    `Pro · ${perYear(proAnnual.price)}`,
  ]).toEqual(prices);
  expect([proMonthly.per, proAnnual.per]).toEqual(["al mes", "al año"]);
  expect(foundersCopy.ES.button).toContain(` ${founders.price} `);
});
it("keeps every Founders price and language equal to the frozen GPUI source", () => {
  const prices = [...source.matchAll(/button: "([^"]+)"/g)].map(
    (match) => match[1],
  );
  expect(Object.values(foundersCopy).map((copy) => copy.button)).toEqual(
    prices,
  );
});
