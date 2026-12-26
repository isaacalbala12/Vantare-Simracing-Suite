import Base from "@axe-core/playwright";
import type { Page } from "playwright-core";
import { still } from "./wait-for.ts";

// A mitad del fundido de un panel el contraste no es el que se ve una vez
// abierto: se mide siempre con las animaciones acabadas.
export default class AxeBuilder extends Base {
  readonly #page: Page;
  constructor(options: ConstructorParameters<typeof Base>[0]) {
    super(options);
    this.#page = options.page as Page;
  }
  override async analyze() {
    await still(this.#page);
    return super.analyze();
  }
}
