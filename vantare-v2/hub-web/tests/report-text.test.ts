import { expect, it } from "vitest";
import { sentText } from "../src/renderer/screens/testing/report-kind";

const text = (
  actionText: string,
  expectedText: string,
  observedText: string,
  contextText: string,
) =>
  sentText({
    module: "hub",
    actionText,
    expectedText,
    observedText,
    contextText,
  });
const long = "palabra ".repeat(20);

// Los mismos casos que report/text_test.go: la pantalla enseña lo que sale.
it.each([
  [
    "una caja",
    text("No arranca", "No indicado", "No arranca", "Tipo: Algo falla\n"),
    "No arranca",
    "No arranca",
  ],
  [
    "tal cual",
    text(
      "<b>a</b> https://x.invalid",
      "No indicado",
      " <b>a</b>\n\nhttps://x.invalid ",
      "",
    ),
    "<b>a</b> https://x.invalid",
    " <b>a</b>\n\nhttps://x.invalid ",
  ],
  [
    "título recortado",
    text(long.slice(0, 80).trim(), "No indicado", long, ""),
    long.slice(0, 80).trim(),
    long,
  ],
  [
    "borrador antiguo",
    text("Abrí", "Ver", "No sale", "Tipo: Sugerencia\nDisco D"),
    "No sale",
    "No sale\n\nQué hiciste: Abrí\n\nQué esperabas: Ver\n\nContexto: Disco D",
  ],
])("lo que se envía es lo escrito: %s", (_name, sent, title, body) => {
  expect(sent).toEqual({ title, body, fits: true });
});

it("avisa de lo que el servidor no admite", () => {
  expect(text("", "", "ñ".repeat(1000), "").fits).toBe(true);
  expect(text("", "", "a".repeat(1001), "").fits).toBe(false);
  expect(text("", "", "🏁".repeat(513), "").fits).toBe(false);
});
