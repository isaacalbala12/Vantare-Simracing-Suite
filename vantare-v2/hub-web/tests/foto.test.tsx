// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { PhotosRequest } from "../src/contract/photos-bridge";
import { fotos } from "../src/renderer/i18n/photos";
import { Foto } from "../src/renderer/ui/kit/Foto";
import { FotoPicker } from "../src/renderer/ui/kit/FotoPicker";
import { photosChanged } from "../src/renderer/ui/kit/fotos-store";

const photo = "a".repeat(32);
function bridge(answer: (request: PhotosRequest) => unknown) {
  const call = vi.fn(async (request: PhotosRequest) => answer(request));
  window.vantare = { photos: call } as unknown as Window["vantare"];
  return call;
}
afterEach(() => {
  cleanup();
  window.vantare = undefined;
});
const piece = (circuit?: string) => (
  <Foto
    para="serie:a"
    ancho={300}
    alto={160}
    alt="Serie A"
    circuito={circuit}
    nivel="beginner"
  >
    <h2>{"Serie A"}</h2>
  </Foto>
);

describe("Foto", () => {
  it("sin foto dibuja el circuito; sin circuito, solo el color", async () => {
    bridge(() => ({ id: null, choice: "auto" }));
    const view = render(piece("Spa-Francorchamps (WEC)"));
    expect(screen.getByRole("img", { name: "Serie A" })).toBeTruthy();
    expect(view.container.querySelector("svg path")).toBeTruthy();
    expect(screen.getByRole("heading").textContent).toBe("Serie A");
    view.rerender(piece("Circuito inventado"));
    expect(view.container.querySelector("svg")).toBeNull();
  });
  it("pinta la foto y, si falla, vuelve al dibujo", async () => {
    bridge(() => ({ id: photo, choice: "auto" }));
    const view = render(piece("Fuji"));
    const image = await vi.waitFor(() => {
      const found = view.container.querySelector("img");
      expect(found).toBeTruthy();
      return found as HTMLImageElement;
    });
    expect(image.getAttribute("src")).toBe(`app://hub/foto/${photo}?w=320`);
    expect(image.alt).toBe("Serie A");
    fireEvent.error(image);
    expect(view.container.querySelector("img")).toBeNull();
    expect(view.container.querySelector("svg path")).toBeTruthy();
  });
  it("fuera del Hub de escritorio no pide nada", () => {
    const view = render(piece("Fuji"));
    photosChanged();
    expect(view.container.querySelector("img")).toBeNull();
  });
});

describe("elegir foto", () => {
  it("ofrece las capturas, otra carpeta, sin foto y automática", async () => {
    const call = bridge((request) =>
      request.op === "list" || request.op === "pickFolder"
        ? { state: "ready", folder: "lmu", photos: [photo] }
        : { id: null, choice: "auto" },
    );
    const close = vi.fn();
    render(<FotoPicker para="serie:a" open onClose={close} />);
    fireEvent.click(
      await screen.findByRole("button", { name: fotos.photo(1) }),
    );
    await vi.waitFor(() => expect(close).toHaveBeenCalled());
    expect(call).toHaveBeenCalledWith({
      op: "choose",
      key: "serie:a",
      choice: photo,
    });
    for (const [name, choice] of [
      [fotos.none, "none"],
      [fotos.auto, "auto"],
    ]) {
      fireEvent.click(screen.getByRole("button", { name }));
      await vi.waitFor(() =>
        expect(call).toHaveBeenCalledWith({
          op: "choose",
          key: "serie:a",
          choice,
        }),
      );
    }
    fireEvent.click(screen.getByRole("button", { name: fotos.otherFolder }));
    expect(call).toHaveBeenCalledWith({ op: "pickFolder" });
    expect(screen.queryByText(fotos.lmuFolder)).toBeNull();
  });
  it("dice por qué no hay capturas", async () => {
    bridge((request) =>
      request.op === "list"
        ? { state: "missing", folder: "custom", photos: [] }
        : { id: null, choice: "auto" },
    );
    render(<FotoPicker para="perfil:pro" open onClose={() => {}} />);
    expect(await screen.findByText(fotos.missing)).toBeTruthy();
    expect(screen.getByText(fotos.lmuFolder)).toBeTruthy();
  });
});
