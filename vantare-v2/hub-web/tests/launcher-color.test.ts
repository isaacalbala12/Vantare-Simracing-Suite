import { readFileSync } from "node:fs";
import { expect, it } from "vitest";
import {
  colorApp,
  profileTint,
} from "../src/renderer/ui/launcher/profileColor";

it("manda la primera aplicación que no es el juego; si solo hay juego, el juego", () => {
  expect(colorApp(["lmu", "crewchief", "discord"])).toBe("crewchief");
  expect(colorApp(["spotify", "lmu"])).toBe("spotify");
  expect(colorApp(["lmu"])).toBe("lmu");
  expect(colorApp(["acc"])).toBe("acc");
  expect(colorApp(["acc", "crewchief"])).toBe("crewchief");
  expect(colorApp([])).toBeUndefined();
});
it("un icono gris o desconocido cede a la siguiente con color", () => {
  expect(profileTint(["lmu", "crewchief"])).toBe("crewchief");
  expect(profileTint(["lmu", "obs", "spotify"])).toBe("spotify");
  expect(profileTint(["lmu", "motec"])).toBe("lmu");
  expect(profileTint(["motec"])).toBeUndefined();
  expect(profileTint([])).toBeUndefined();
});
it("el color de cada perfil es el del icono que ya se enseña", () => {
  const read = (file: string) =>
    readFileSync(`src/renderer/ui/launcher/${file}`, "utf8");
  const icons = read("generated/apps.css");
  const tints = [
    ...read("generated/profile-color.css").matchAll(
      /\[data-tint="([^"]+)"\] \{\s*--app-color: (#\w+);/g,
    ),
  ];
  expect(tints).toHaveLength(7);
  for (const [, app, color] of tints)
    expect(icons).toContain(
      `[data-app="${app}"] {\n  background: linear-gradient(135deg, ${color},`,
    );
});
