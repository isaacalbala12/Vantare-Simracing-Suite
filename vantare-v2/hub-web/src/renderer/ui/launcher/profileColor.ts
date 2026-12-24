import "./profile-color.css";

const game = "lmu";
/** Las aplicaciones con color propio en su icono; OBS es gris y no cuenta. */
const colored = new Set([
  game,
  "crewchief",
  "simhub",
  "spotify",
  "discord",
  "custom:vantare",
]);

/**
 * Qué aplicación da el color al perfil. Regla PROVISIONAL, pendiente de decidir:
 * la primera que no sea el juego; si solo está el juego, el juego.
 */
export function colorApp(apps: readonly string[]): string | undefined {
  return apps.find((id) => id !== game) ?? apps[0];
}
/** Para `data-tint`; sin color propio, el perfil se queda neutro. */
export function profileTint(apps: readonly string[]): string | undefined {
  const app = colorApp(apps);
  return app && colored.has(app) ? app : undefined;
}
