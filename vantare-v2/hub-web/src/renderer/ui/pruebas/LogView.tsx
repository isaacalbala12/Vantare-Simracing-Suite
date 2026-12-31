import { pruebasText as text } from "../../screens/testing/pruebas.es";

type Entry = { level: string; relative_ms: number };

/** Sin líneas, []; recortadas para caber en el envío y ya ilegibles, nada. */
function entriesOf(content = "[]"): Entry[] | undefined {
  try {
    return JSON.parse(content);
  } catch {
    return undefined;
  }
}

/** El registro sin los dos campos del texto, que se enseña aparte. */
function read(payload: string) {
  const { p_title, p_body, ...log } = JSON.parse(payload);
  // Cada línea dice hace cuánto pasó respecto a cuando se aceptó recogerla.
  const taken = Date.parse(log.p_context?.consent?.accepted_at);
  const attached = log.p_attachments?.find(
    (item: { kind: string }) => item.kind === "app_log",
  );
  return {
    raw: JSON.stringify(log, null, 2),
    rows: entriesOf(attached?.content)?.map((entry) => ({
      at: new Date(taken - entry.relative_ms),
      failed: entry.level === "ERROR",
    })),
  };
}

/** El registro leído; debajo, plegado, tal cual saldría del PC. */
export function LogView({ payload }: { payload: string }) {
  const { raw, rows } = read(payload);
  return (
    <div className="h-pruebas-events">
      {!rows ? (
        <p>{text.logCut}</p>
      ) : rows.length ? (
        <ul aria-label={text.logList}>
          {rows.map((row, index) => (
            // biome-ignore lint/suspicious/noArrayIndexKey: la lista no se reordena y dos líneas pueden ser iguales.
            <li key={index} data-failed={row.failed || undefined}>
              <time dateTime={row.at.toISOString()}>
                {row.at.toLocaleTimeString("es-ES")}
              </time>
              <span>{row.failed ? text.logFailed : text.logDone}</span>
              <strong>{row.failed ? text.logError : text.logInfo}</strong>
            </li>
          ))}
        </ul>
      ) : (
        <p>{text.logEmpty}</p>
      )}
      <details>
        <summary>{text.logDetail}</summary>
        <pre className="h-pruebas-log">{raw}</pre>
      </details>
    </div>
  );
}
