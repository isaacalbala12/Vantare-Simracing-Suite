import pilotFixture from "../../../fixtures/pilot-base.json";
import photoFixture from "../../../fixtures/cuenta-foto.json";
import visualPilot from "../../../fixtures/pilot-visual.json";
import type { HostToUi, UiToHost } from "../../contract/generated/contract";
import accountCorpus from "../../contract/generated/corpus/account.json";
import { isAccount } from "../../contract/modules/account";
import type { MockContext, MockHandler } from "../context";
export function create(context: MockContext): MockHandler {
  const { sceneName, core } = context;
  let pilot = structuredClone(
    pilotFixture,
  ) as import("../../contract/generated/contract").PilotView;
  if (context.visual) pilot.fields = structuredClone(visualPilot);
  // Las escenas de Cuenta que repiten la maqueta.
  const mockup =
    /^cuenta-(tester|gratis|pro|founders|tester-caduca|limite-dispositivos|equipo-espera|sin-foto|largo|piloto-vacio|servidor-sin|nube-falla|a-medias|borrado-cortado)$/.test(
      sceneName,
    ) && context.visual;
  if (mockup) {
    const empty = sceneName === "cuenta-piloto-vacio";
    pilot.fields = {
      publicName: sceneName === "cuenta-largo" ? "" : "Marco Vidal",
      description: empty ? "" : "Resistencia, sobre todo de noche.",
      country: empty ? null : "ES",
      simulators: empty ? [] : ["lmu", "iracing"],
      favoriteCar: empty ? "" : "Un LMGT3",
      favoriteTeam: "",
      photo: sceneName === "cuenta-sin-foto" ? null : photoFixture.photo,
    };
  }
  let pilotConflicted = false;
  if (sceneName.startsWith("cuenta-") && sceneName !== "cuenta-desconectada")
    core.services = "connected";
  return (value: UiToHost): HostToUi | null | undefined => {
    if (value.kind !== "request") return undefined;
    const { id, request } = value;
    switch (request.method) {
      case "pilot.load":
        if (sceneName === "cuenta-desconectada")
          return { kind: "failure", id, error: { kind: "coreUnavailable" } };
        return {
          kind: "response",
          id,
          result: { method: request.method, value: structuredClone(pilot) },
        };
      case "pilot.save":
        if (sceneName === "cuenta-cambio-sesion") {
          const account = accountCorpus.host.find(
            (m) =>
              m.kind === "response" &&
              "result" in m &&
              m.result?.method === "account.get",
          );
          if (
            !account ||
            !("result" in account) ||
            !account.result ||
            !("value" in account.result) ||
            !isAccount(account.result.value)
          )
            throw Error("missing QA account");
          context.emit?.({
            kind: "event",
            event: {
              topic: "account",
              value: {
                ...account.result.value,
                session: "signedIn",
                gate: "none",
                blocked: false,
              },
            },
          });
          return { kind: "failure", id, error: { kind: "busy" } };
        }
        if (sceneName === "cuenta-error")
          return { kind: "failure", id, error: { kind: "io" } };
        if (sceneName === "cuenta-ocupada")
          return { kind: "failure", id, error: { kind: "busy" } };
        if (sceneName === "cuenta-conflicto" && !pilotConflicted) {
          pilotConflicted = true;
          pilot = {
            ...pilot,
            revision: "2",
            fields: { ...pilot.fields, favoriteTeam: "Cambio concurrente QA" },
          };
          return { kind: "failure", id, error: { kind: "denied" } };
        }
        if (request.baseRevision !== pilot.revision)
          return { kind: "failure", id, error: { kind: "denied" } };
        pilot = {
          fields: structuredClone(request.fields),
          revision: String(BigInt(pilot.revision) + 1n),
          pending: false,
        };
        return {
          kind: "response",
          id,
          result: { method: request.method, value: structuredClone(pilot) },
        };

      default:
        return undefined;
    }
  };
}
