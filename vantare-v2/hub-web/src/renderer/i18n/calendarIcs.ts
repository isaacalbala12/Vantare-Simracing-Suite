import {
  calendarIcsConfirmationMaxAgeMs,
  calendarIcsPreparedMaxAgeMs,
} from "../../contract/generated/calendar";
export const calendarIcsText = {
  title: "Añadir a mi calendario",
  close: "Cerrar (Esc)",
  what: "Qué añadir",
  how: "Cómo",
  scopes: [
    {
      id: "favs",
      label: "Mis favoritas",
      hint: "Los eventos enteros y las diarias con aviso.",
    },
    {
      id: "events",
      label: "Solo eventos semanales y especiales",
      hint: "Todas sus tandas de la semana.",
    },
    {
      id: "all",
      label: "Todas las series",
      hint: "Eventos y las diarias con aviso.",
    },
  ] as const,
  alarm: "Incluir recordatorio del calendario",
  alarmHint: (lead: number) => `${lead} min antes.`,
  file: "Descargar archivo .ics",
  fileHint: "Una sola vez; no se actualiza.",
  preview: (n: number) =>
    `Vista previa: ${n} evento${n === 1 ? "" : "s"} esta semana`,
  previewPending: "Vista previa",
  day: (label: string) => `${label}, `,
  cancel: "Cancelar",
  replaceTitle: "¿Reemplazar?",
  replaceDescription: `Ya existe un archivo con ese nombre. Reemplazarlo sustituirá su contenido por el calendario que has revisado. Si el archivo cambia, volveremos a pedir confirmación. Esta confirmación caduca en ${calendarIcsConfirmationMaxAgeMs / 60_000} min.`,
  replaceConfirm: "Reemplazar",
  download: "Descargar .ics",
  preparing: "Preparando calendario…",
  exporting: "Guardando calendario…",
  saved: "Calendario guardado.",
  retry: "Reintentar",
  cancelled: "Descarga cancelada.",
  conflict:
    "Ya existe un archivo con ese nombre. Elige otro nombre al descargar.",
  error: (kind: string, confirmation = false) =>
    kind === "rejected" && confirmation
      ? "La confirmación ha caducado o ya no es válida. Pulsa Reintentar para preparar de nuevo."
      : kind === "rejected"
        ? `La preparación caduca a los ${calendarIcsPreparedMaxAgeMs / 60_000} min o al terminar el horario. Pulsa Reintentar para prepararla de nuevo.`
        : kind === "calendarExportExtension"
          ? "Elige un nombre sin extensión o terminado en .ics."
          : kind === "calendarExportTooLarge"
            ? "El calendario supera el tamaño permitido. Prueba con tus favoritas o solo con eventos."
            : kind === "calendarScheduleUnavailable"
              ? "Descarga un horario vigente antes de exportar."
              : kind === "protected"
                ? "No se pudieron leer tus preferencias de calendario. Los originales se conservan."
                : kind === "denied"
                  ? "No tienes acceso al Calendario."
                  : kind === "busy"
                    ? "Hay otra operación en curso. Inténtalo de nuevo."
                    : "No se pudo preparar o guardar el calendario. Puedes reintentarlo.",
};
