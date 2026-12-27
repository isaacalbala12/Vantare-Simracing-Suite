// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Request } from "../src/contract/generated/contract";
import { createMockHost } from "../src/mock/host";
import {
  SectionChromeProvider,
  SectionTabsSlot,
} from "../src/renderer/app/SectionChrome";
import { HostFailure } from "../src/renderer/bridge/client";
import { StrategyScreen } from "../src/renderer/ui/strategy/StrategyScreen";

afterEach(cleanup);

// Comparar el plan con el de una parada menos o una más. El anfitrión de mentira
// parte del caso de Fuji (236 vueltas, 5 paradas).

function mount(scene: string) {
  const host = createMockHost(`strategy-${scene}`);
  const request = vi.fn(async (request: Request) => {
    const reply = host({ kind: "request", id: 1, request });
    if (reply?.kind === "failure") throw new HostFailure(reply.error);
    if (reply?.kind === "response") return reply.result;
    throw Error("Missing strategy response");
  });
  render(
    <SectionChromeProvider>
      <SectionTabsSlot />
      <StrategyScreen client={{ request }} />
    </SectionChromeProvider>,
  );
  return request;
}
const button = (name: string) => screen.getByRole("button", { name });
const heading = (name: string | RegExp) =>
  screen.findByRole("heading", { name });
const radio = (name: string) =>
  screen.getByRole("radio", { name }) as HTMLInputElement;
const status = () => screen.getByRole("status").textContent;

async function compare(scene: string, title: string | RegExp) {
  const request = mount(scene);
  fireEvent.click(
    await screen.findByRole("button", { name: "Comparar planes" }),
  );
  const found = await heading(title);
  return { request, found };
}

describe("comparar dos planes", () => {
  it("dice primero quién gana, con el botón imposible apagado y su motivo", async () => {
    const { found } = await compare(
      "plannedFuji",
      "Tu plan es 0:23 más rápido",
    );
    expect(radio("4 paradas").disabled).toBe(true);
    expect(radio("6 paradas").checked).toBe(true);
    screen.getByText("4 paradas: no llega con esa carga");
    screen.getByRole("table", { name: "Los dos planes, tramo a tramo" });
    expect(document.activeElement).toBe(found);
    // el anuncio va justo después de pintar el titular
    await vi.waitFor(() => expect(status()).toBe("Tu plan es 0:23 más rápido"));
  });

  it("elige el más rápido y deja ver el otro", async () => {
    await compare("plannedFujiCompareFaster", "Con 4 paradas ganas 0:12");
    expect(radio("4 paradas").checked).toBe(true);
    // el burdeos, solo cuando se gana
    expect(button("Cambiar a 4 paradas").className).toContain("primary");
    fireEvent.click(radio("6 paradas"));
    await heading("Tu plan es 0:41 más rápido");
    expect(button("Cambiar a 6 paradas").className).not.toContain("primary");
  });

  it("dice cuándo tardan lo mismo y cuándo no hay garantía", async () => {
    await compare("plannedFujiCompareSame", "Con 6 paradas tardas lo mismo");
    cleanup();
    await compare("plannedFujiCompareUnproven", /Tu plan es/);
    screen.getByText("Sin garantía de ser el más rápido");
  });

  it("sin ningún otro plan posible no ofrece usar nada", async () => {
    await compare(
      "plannedFujiCompareRules",
      "No hay otro plan con el que comparar",
    );
    screen.getByText("6 paradas: las reglas de la carrera no lo permiten");
    expect(screen.queryByRole("button", { name: /^Cambiar a/ })).toBeNull();
  });

  it("calculando se cancela y el foco vuelve a «Comparar»", async () => {
    await compare("plannedFujiCompareHold", "Comparando…");
    fireEvent.click(button("Cancelar cálculo"));
    await heading("Cinco paradas y 236 vueltas.");
    await vi.waitFor(() =>
      expect(document.activeElement).toBe(button("Comparar planes")),
    );
  });

  it("un fallo lo dice y «Volver» deja el plan como estaba", async () => {
    await compare("plannedFujiCompareFail", "No se pudo comparar");
    screen.getByText("Tu plan no ha cambiado.");
    fireEvent.click(button("Volver a mi plan"));
    await heading("Cinco paradas y 236 vueltas.");
  });

  it("usar el otro plan y restablecer vuelve al de antes", async () => {
    const { request } = await compare("plannedFuji", /Tu plan es/);
    fireEvent.click(button("Cambiar a 6 paradas"));
    await heading("Seis paradas y 236 vueltas.");
    expect(request.mock.calls.map(([r]) => r)).toContainEqual(
      expect.objectContaining({ method: "strategy.useComparison", stops: 6 }),
    );
    fireEvent.click(button("Restablecer plan"));
    await heading("Cinco paradas y 236 vueltas.");
  });

  it("con un plan aceptado, usar el otro no lo sustituye hasta aceptar", async () => {
    await compare("acceptedFujiNew", /Tu plan es|ganas/);
    fireEvent.click(button("Cambiar a 6 paradas"));
    await heading("Seis paradas y 236 vueltas.");
    fireEvent.click(button("Aceptar propuesta"));
    await screen.findByText("¿Sustituir tu plan aceptado por esta propuesta?");
  });
});
