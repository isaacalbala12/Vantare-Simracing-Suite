import type { ResidentControlController } from "./resident-control";

/** Lo que se está abriendo ahora, si el residente dice de qué perfil es. */
export function runningRun(control: ResidentControlController) {
  const { results } = control;
  return results.kind === "known" && !results.value.outcome
    ? results.value
    : undefined;
}
