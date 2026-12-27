export const testingQuestionnairesText = {
  noteTooLong: (limit: number) =>
    `Acorta el comentario a ${limit} caracteres como máximo.`,
  rejected: "El núcleo no ha aceptado la solicitud del cuestionario.",
  rejectedHelp:
    "Recarga los cuestionarios y revisa la respuesta antes de volver a guardar. El comentario que has escrito se conserva.",
  unsavedTitle: "Respuesta de cuestionario sin guardar",
  unsavedDescription:
    "Guarda la respuesta desde Cuestionarios antes de cerrar, o confirma «Cerrar sin guardar». No se ha enviado automáticamente.",
  keepEditing: "Seguir editando",
  count: (n: number) =>
    `${n} ${n === 1 ? "cuestionario cargado" : "cuestionarios cargados"} (últimos 10)`,
  scores: [1, 2, 3, 4, 5],
} as const;
