import type {
  AccountView,
  CloudPlanKind,
  CloudView,
} from "../../contract/generated/account";
import { type Policy, SCENE_NOW_MS } from "./account-license";

/** Lo que el servidor de la cuenta diría en cada escena. Datos de ejemplo. */
export const noCloud = (): CloudView => ({
  status: "unknown",
  account: null,
  deletion: "idle",
});
const longName = "Maximiliano Fernández de Córdoba y Rodríguez-Villanueva";

export function cloudScene(
  scene: string,
  view: AccountView,
  policy: Policy,
): CloudView {
  if (view.session !== "signedIn") return noCloud();
  if (scene === "cuenta-servidor-sin")
    return { ...noCloud(), status: "notOffered" };
  if (scene === "cuenta-nube-falla") return { ...noCloud(), status: "failed" };
  const kind: CloudPlanKind = policy.grant.tester
    ? "tester"
    : policy.grant.founders
      ? "founders"
      : scene === "cuenta-gratis" || scene.startsWith("cuenta-compra")
        ? "free"
        : "pro";
  const paid = kind === "pro";
  return {
    status: scene === "cuenta-a-medias" ? "incomplete" : "ready",
    deletion: "idle",
    account:
      scene === "cuenta-a-medias"
        ? null
        : {
            email:
              scene === "cuenta-largo"
                ? "maximiliano.fernandezdecordoba.rodriguezvillanueva@equipo-de-resistencia.ejemplo.com"
                : "marco@ejemplo.com",
            name: scene === "cuenta-largo" ? longName : null,
            google: true,
            discord: false,
            password: true,
            plan: {
              kind,
              interval: paid ? "month" : null,
              paidUntilMs: paid ? SCENE_NOW_MS + 30 * 86_400_000 : null,
              renews: paid,
              amountCents: paid ? 599 : null,
              currency: paid ? "eur" : null,
            },
          },
  };
}
