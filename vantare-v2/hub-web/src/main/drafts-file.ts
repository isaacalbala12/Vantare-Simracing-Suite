import * as fs from "node:fs";
import { join } from "node:path";
import {
  type DraftsMessage,
  draftsLimits,
  isDraftsMessage,
  isPersonPrint,
  type KeptDrafts,
} from "../contract/drafts-bridge";
import { exact, record } from "../contract/validation-common";

type Files = Pick<
  typeof fs,
  | "mkdirSync"
  | "readFileSync"
  | "renameSync"
  | "rmSync"
  | "statSync"
  | "writeFileSync"
>;

// Un solo archivo en la carpeta de datos del Hub. Nada de aquí puede impedir que
// el Hub abra o se cierre: cualquier fallo se registra y se sigue.
export function draftsFile(
  directory: string,
  files: Files = fs,
  now: () => number = Date.now,
) {
  const path = join(directory, "drafts.json");
  const temporary = `${path}.tmp`;
  function remove(target = path) {
    try {
      files.rmSync(target, { force: true });
    } catch (error) {
      console.error("Hub drafts not removed:", code(error));
    }
  }
  /** Lo guardado si sigue valiendo; lo que no sirve se borra. */
  function read(): { person: string; drafts: KeptDrafts } | undefined {
    try {
      if (files.statSync(path).size > draftsLimits.bytes) throw new Error();
      const value: unknown = JSON.parse(files.readFileSync(path, "utf8"));
      const age =
        record(value) && typeof value.savedAtMs === "number"
          ? now() - value.savedAtMs
          : Number.NaN;
      if (
        !record(value) ||
        !exact(value, ["version", "person", "savedAtMs", "drafts"]) ||
        value.version !== draftsLimits.version ||
        !isPersonPrint(value.person) ||
        !record(value.drafts) ||
        !(age < draftsLimits.days * 24 * 60 * 60 * 1000)
      )
        throw new Error();
      return { person: value.person, drafts: value.drafts };
    } catch (error) {
      if (code(error) !== "ENOENT") remove();
    }
  }
  function keep(person: string, drafts: KeptDrafts) {
    try {
      const text = JSON.stringify({
        version: draftsLimits.version,
        person,
        savedAtMs: now(),
        drafts,
      });
      if (Buffer.byteLength(text) > draftsLimits.bytes)
        throw new Error("too large");
      files.mkdirSync(directory, { recursive: true });
      files.writeFileSync(temporary, text, { encoding: "utf8", flush: true });
      files.renameSync(temporary, path);
    } catch (error) {
      console.error("Hub drafts not kept:", code(error));
      remove(temporary);
    }
  }
  /** Se devuelve una vez y solo a su persona; si es de otra, se borra. */
  function take(person: string): KeptDrafts | null {
    const kept = read();
    if (!kept) return null;
    remove();
    return kept.person === person ? kept.drafts : null;
  }
  return {
    /** Al arrancar: fuera lo caducado, lo dañado y lo que quedó a medio escribir. */
    purge() {
      read();
      remove(temporary);
    },
    keep,
    take,
    /** Atiende los mensajes de borradores de la interfaz; el resto no es suyo. */
    receive(message: unknown, reply: (answer: DraftsMessage) => void) {
      if (!isDraftsMessage(message)) return false;
      if (message.kind === "drafts.keep") keep(message.person, message.drafts);
      else if (message.kind === "drafts.restore")
        reply({
          kind: "drafts.restored",
          person: message.person,
          drafts: take(message.person),
        });
      return true;
    },
  };
}
// Solo la clase del fallo: nada de rutas ni de texto del usuario en el registro.
function code(error: unknown): string {
  return record(error) && typeof error.code === "string"
    ? error.code
    : "invalid";
}
