import type {
  LauncherView,
  ResidentStepState,
  ResidentView,
} from "../contract/generated/contract";
import type { MockContext } from "./context";

/** Estados de Inicio. La hora la fija quien hace la captura. */
export const homeScenes = [
  "inicio-carrera",
  "inicio-sin-serie",
  "inicio-sin-conexion",
  "inicio-abriendo",
  "inicio-pregunta",
  "inicio-fallo",
  "inicio-abierto",
  "inicio-pista",
  "inicio-primera",
  "inicio-sin-calendario",
  "inicio-falta-programa",
  "inicio-pendientes",
  "inicio-preparar",
  "inicio-dias",
  "inicio-ultimo",
  "inicio-empezado",
  "inicio-sin-horario",
  "inicio-plan-anticuado",
] as const;
export const homeScene = (name: string) =>
  homeScenes.some((scene) => scene === name);
export const homeWithCalendar = (name: string) =>
  homeScene(name) && name !== "inicio-sin-calendario";

/** Lo que cuenta el residente en cada estado, con el perfil de las capturas. */
export function homeResident(
  { sceneName: scene, core }: MockContext,
  view: ResidentView,
  launcher: LauncherView,
) {
  core.accountGeneration = "a".repeat(64);
  core.services = "connected";
  if (scene === "inicio-sin-calendario") core.access.calendar = false;
  if (scene === "inicio-pista") core.live = true;
  const profile = launcher.profiles[0];
  const scope = {
    run: "1",
    revision: launcher.revision,
    accountGeneration: core.accountGeneration,
  };
  view.execution = {
    instance: "b".repeat(64),
    revisionCheckedLaunch: true,
    checkedAnswer: true,
    checkedControl: true,
    results: { kind: "unknown" },
    active: null,
    question: null,
    firstRetainedSeq: "1",
    events: [{ seq: "1", kind: { kind: "started", run: "1" } }],
  };
  const states: ResidentStepState[] | undefined =
    scene === "inicio-abriendo"
      ? ["ready", "ready", "launching", "pending"]
      : scene === "inicio-pregunta"
        ? ["ready", "waiting", "pending", "pending"]
        : scene === "inicio-fallo"
          ? ["failed", "ready", "ready", "ready"]
          : undefined;
  if (!states || !profile) return;
  const failed = scene === "inicio-fallo";
  view.execution.results = {
    kind: "known",
    value: {
      ...scope,
      profile: profile.id,
      mode: "profile",
      outcome: failed ? { kind: "failed", reason: "step-failed" } : null,
      retryFailed: failed,
      steps: profile.apps.map((_, index) => ({
        index,
        state: states[index] ?? "pending",
      })),
    },
  };
  if (failed) {
    view.execution.events.push({
      seq: "2",
      kind: {
        kind: "finished",
        run: "1",
        outcome: { kind: "failed", reason: "step-failed" },
      },
    });
    return;
  }
  view.running = true;
  launcher.running = true;
  view.execution.active = scope;
  if (scene === "inicio-pregunta") {
    view.execution.question = { decision: "2", ...scope };
    view.decision = {
      id: "2",
      kind: "alreadyRunning",
      review: "unavailable",
      actions: [
        { id: "reuse", label: "Reutilizar" },
        { id: "restart", label: "Reiniciar" },
        { id: "cancel", label: "Cancelar" },
      ],
    };
  }
}
