export const reportText = {
  send: "Enviar informe",
  consent: "He revisado y acepto enviar los datos de esta vista previa",
  pending: "Revisar envío pendiente",
  retryOriginal: "Reintento con contenido original",
  kindLimit:
    "No cabe el tipo de informe en el contexto. Reduce el texto antes de cambiarlo.",
  tooShort: "Hacen falta al menos tres caracteres.",
  tooLong: "El texto es demasiado largo.",
  invalidText: "El texto contiene caracteres no permitidos.",
} as const;

export const draftConflictText =
  "Otro Hub cambió este borrador. Tu texto sigue aquí; si guardas, sustituirás el suyo.";
