import "./generated/profile-color.css";

const games = new Set(["lmu", "acc"]);
/** Las aplicaciones con color propio en su icono; OBS es gris y no cuenta. */
const colored = new Set([
  ...games,
  "crewchief",
  "simhub",
  "spotify",
  "discord",
  "custom:vantare",
]);

/**
 * Qué aplicación da el color al perfil: la primera que no sea el juego. Si su
 * icono es gris o no se conoce, la siguiente con color; si no hay, el juego.
 */
export function colorApp(apps: readonly string[]): string | undefined {
  return (
    apps.find((id) => !games.has(id) && colored.has(id)) ??
    apps.find((id) => games.has(id))
  );
}
/** Para `data-tint`; sin color propio, el perfil se queda neutro. */
export function profileTint(apps: readonly string[]): string | undefined {
  return colorApp(apps);
}
