// Lo que «Versión y ayuda» y el proceso principal se dicen sobre la versión
// instalada: desde cuándo está, la última búsqueda y cómo va la descarga.
import { exact, record } from "./validation-common";

export const versionChannel = "vantare:version";

export type VersionRequest = { op: "info" | "search" | "download" };

export const progressStates = [
  "searching",
  "available",
  "downloading",
  "ready",
  "current",
  "failed",
] as const;
export type ProgressState = (typeof progressStates)[number];

/** Milisegundos desde 1970 y bytes. Lo que no se sabe no viene. */
export type VersionInfo = {
  since?: number;
  checkedAt?: number;
  state?: ProgressState;
  version?: string;
  total?: number;
  done?: number;
};

export function isVersionRequest(value: unknown): value is VersionRequest {
  return (
    record(value) &&
    exact(value, ["op"]) &&
    (value.op === "info" || value.op === "search" || value.op === "download")
  );
}
