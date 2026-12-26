import { recordingGroup } from "../app/analysis-dates";
import {
  analysisText as a,
  date,
  decimal,
  recordingDate,
  size,
} from "./analysis.es";

export const gigabytes = (bytes: number) => decimal(bytes / 1_000_000_000);
export const recordingStatusText = {
  idle: a.enabled,
  recording: a.recording,
  degraded: "Grabando con pérdidas",
  stopped: "Detenida por un error",
  folderUnusable: "Carpeta de grabaciones no válida",
  limit: "Grabando al límite de espacio",
  quotaUnmet: "No se pudo cumplir el límite de espacio",
  disabled: a.disabled,
  pendingOff: "Se apagará al reiniciar",
  pendingOn: a.pendingOn,
  unavailable: "Estado de grabación no disponible",
  idleHelp: a.idle,
  recordingHelp: "Podrás abrirla cuando termines la sesión.",
  started: (ms: number, now: number, timeZone: string) =>
    recordingGroup(ms, now, timeZone) === "today"
      ? `Empezó a las ${recordingDate(ms, now, timeZone)}.`
      : `Empezó el ${date(ms, timeZone)}.`,
  quotaUnmetHelp:
    "No se pudo liberar suficiente espacio. La grabación sigue activa.",
  degradedHelp: "La grabación sigue activa, pero falta un tramo.",
  pruneIncompleteHelp:
    "No se pudieron borrar todas las grabaciones antiguas. La grabación sigue activa.",
  stoppedHelp:
    "La grabación se ha detenido. Se volverá a intentar la próxima vez que arranque Vantare.",
  // Issue 2916: copy approved word for word.
  lastSessionStopped:
    "La grabación de la última sesión se paró antes de terminar. Lo guardado hasta ahora se conserva.",
  folderUnusableHelp:
    "La carpeta de grabaciones es un enlace, una unión o un archivo, y Vantare no la usa. Las grabaciones están desactivadas. Para activarlas, deja «recordings» como una carpeta normal dentro de la instalación y vuelve a abrir Vantare.",
  limitHelp:
    "Para seguir grabando, Vantare borra las grabaciones más antiguas.",
  disabledHelp:
    "No se guardan vueltas nuevas. Tus grabaciones anteriores siguen aquí.",
  pendingOffHelp:
    "Has apagado la grabación. Se aplica la próxima vez que arranque Vantare; hasta entonces se sigue grabando.",
  pendingOnHelp: a.restart,
  unavailableHelp: "Las grabaciones guardadas siguen disponibles.",
  space: "Espacio",
  count: (count: number, max: number) => `${count} de ${max}`,
  bytes: (bytes: number, max: number) =>
    `${gigabytes(bytes)} de ${gigabytes(max)} GB`,
  usage: (count: number, max: number, bytes: number) =>
    `${count} de ${max}, ${gigabytes(bytes)} GB`,
  quota: (count: number, bytes: number) =>
    `Al llegar a ${count} grabaciones o ${gigabytes(bytes)} GB, se borran solas las más antiguas.`,
  catalogUsage: (count: number, bytes: number) =>
    `${count === 1 ? "1 grabación" : `${count} grabaciones`}, ${gigabytes(bytes)} GB`,
  prune: "Borradas automáticamente",
  pruneTitle: (count: number) =>
    count === 1
      ? "Se ha borrado una grabación antigua para dejar sitio"
      : `Se han borrado ${count} grabaciones antiguas para dejar sitio`,
  pruneSummary: (when: string, bytes: number) =>
    `${when}: ${size(bytes)} liberados.`,
  pruneList: (when: string, count: number) =>
    `${when}: ${count === 1 ? "1 grabación" : `${count} grabaciones`} para dejar sitio`,
  seePrune: "Ver grabaciones borradas",
  acknowledge: "Cerrar aviso",
  notification: "Análisis · espacio",
  notice: (count: number) =>
    count === 1
      ? "Se borró una grabación antigua para seguir grabando."
      : `Se borraron ${count} grabaciones antiguas para seguir grabando.`,
};
