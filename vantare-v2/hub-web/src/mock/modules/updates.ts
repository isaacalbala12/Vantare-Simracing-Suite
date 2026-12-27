import updatesBase from "../../../fixtures/updates-base.json";
import updatesReady from "../../../fixtures/updates-ready.json";
import type {
  HostToUi,
  UiToHost,
  UpdatesView,
} from "../../contract/generated/contract";
import type { MockContext, MockHandler } from "../context";
export function create(context: MockContext): MockHandler {
  const { sceneName } = context;
  const fixture = (
    ["actualizacion-lista", "inicio-pendientes"].includes(sceneName)
      ? updatesReady
      : updatesBase
  ) as UpdatesView;
  // «strategy-menu»: Estrategia opened from the menu by a tester, off nightly
  const channel =
    sceneName === "strategy-menu"
      ? "testers"
      : sceneName.startsWith("analysis-qa-")
        ? "nightly"
        : /^privacidad-beta-(nightly|testers|master)$/.exec(sceneName)?.[1];
  // Las capturas de Ajustes enseñan una copia instalada con sus novedades.
  const installed = {
    ...(updatesReady as UpdatesView),
    version: "0.1.0.7-testers.2",
    registrationWarning: null,
    restartAvailable: false,
    beta: null,
  };
  // Novedades: varias versiones; según la escena, una lista para instalar.
  const news = {
    ...installed,
    beta:
      sceneName === "roadmap-lista"
        ? {
            schema: 1,
            state: "ready",
            message: "",
            version: "0.1.0.8-testers.1",
            notes: "",
            rejectedVersion: null,
          }
        : null,
    restartAvailable: sceneName === "roadmap-lista",
    news: ["roadmap-vacia", "roadmap-caido"].includes(sceneName)
      ? []
      : ([
          [
            "testers.2",
            "Nuevo",
            "Inicio nuevo",
            "Cuánto falta y qué te falta.",
          ],
          [
            "testers.2",
            "Arreglo",
            "El Lanzador busca SimHub en todos los discos",
            "Antes solo miraba en el disco C.",
          ],
          [
            "testers.2",
            "Mejora",
            "Los botones se ven como teclas",
            "Salen, bajan al pulsar y lo elegido se hunde.",
          ],
          [
            "testers.1",
            "Arreglo",
            "El Delta ya no se queda en cero al salir de boxes",
            "",
          ],
          ["testers.1", "Mejora", "El Calendario abre antes", ""],
        ].map(([tag, kind, title, summary]) => ({
          schemaVersion: 1,
          tag: `v0.1.0.7-${tag}`,
          channel: "testers",
          kind,
          title,
          summary,
        })) as UpdatesView["news"]),
  };
  const view =
    sceneName === "ajustes-con-diseno"
      ? installed
      : sceneName.startsWith("roadmap-") && sceneName !== "roadmap-base"
        ? news
        : channel
          ? { ...fixture, channel }
          : fixture;
  return (value: UiToHost): HostToUi | null | undefined => {
    if (value.kind === "subscribe" && value.topic === "updates")
      return {
        kind: "event",
        event: {
          topic: "updates",
          value: view,
        },
      };
    if (value.kind !== "request") return undefined;
    const { id, request } = value;
    switch (request.method) {
      case "updates.get":
        if (sceneName === "actualizacion-error")
          return { kind: "failure", id, error: { kind: "io" } };
        return {
          kind: "response",
          id,
          result: {
            method: "updates.get",
            value: view,
          },
        };
      case "updates.restart":
        return {
          kind: "response",
          id,
          result: {
            method: "updates.restart",
            accepted: sceneName === "actualizacion-lista",
          },
        };

      default:
        return undefined;
    }
  };
}
