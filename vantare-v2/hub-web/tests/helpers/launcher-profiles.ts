// Dentro de un perfil ya no hay lista lateral: se salta por el panel «Perfiles»
// y las acciones del que está a la vista salen de su «…».
import { fireEvent, screen, within } from "@testing-library/react";
import { frameText } from "../../src/renderer/i18n/frame";
import { launcherText } from "../../src/renderer/i18n/launcher";

/** La ficha del perfil que está a la vista, por su frase. */
export const profileShown = (name: RegExp) =>
  screen.findByRole("heading", { level: 1, name });

export async function profilesPanel() {
  await screen.findByRole("heading", { level: 1 });
  fireEvent.click(screen.getByRole("tab", { name: /^Perfiles$/ }));
  return within(
    await screen.findByRole("dialog", { name: frameText.profiles }),
  );
}

export async function openMore(name: string) {
  fireEvent.click(
    await screen.findByRole("button", { name: launcherText.more(name) }),
  );
}
