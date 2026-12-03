export const testingSummaryText = {
  description:
    "Tus cuestionarios y tus informes. Las respuestas a los cuestionarios se envían al guardarlas.",
  eyebrow: "CUESTIONARIOS POR VERSIÓN",
  title: "Tu experiencia cuenta",
  help: "Consulta los cuestionarios publicados y comparte una contribución. Tus respuestas son privadas.",
  helpLocal:
    "Consulta los cuestionarios publicados y anota qué falla. Las notas no se envían. Tus respuestas son privadas.",
  loaded: "Datos confirmados por el servicio",
  newReport: "Nuevo informe",
  pending: "Pendiente para ti",
  pendingHelp:
    "Las solicitudes de respuesta y validación estarán disponibles próximamente.",
  thanks: "Gracias a los probadores",
  thanksHelp: "Los agradecimientos estarán disponibles próximamente.",
  participation: "Tu participación",
  reports: (n: number) =>
    `${n} ${n === 1 ? "informe cargado" : "informes cargados"} (últimos 20)`,
  receipts: (n: number) =>
    `${n} ${n === 1 ? "recibo de informe" : "recibos de informes"} en esta sesión`,
  badges: "Insignias",
  badgesHelp: "La primera versión no asigna insignias ni niveles.",
  week: "Esta semana",
  weekHelp: "No hay estadísticas globales publicadas.",
  sessionReports: "Tus informes, paso a paso",
  refreshReports: "Recargar informes",
  receiptHelp:
    "Recibos de esta sesión. Estado al enviar; seguimiento posterior próximamente.",
  detail: "Detalle de",
  separator: " · ",
  missingTitle: "Título no disponible",
  missingModule: "Sin determinar",
  received: "Recibido",
  unknownState: "Estado no disponible",
  privateReceipt:
    "El texto privado no se conserva en esta lista. El recibo confirma el envío; no consulta cambios posteriores.",
  conversation: "Conversación · Próximamente",
  support: "A mí también me pasa · Próximamente",
  supportHelp: "El servicio nativo aún no permite apoyar otro informe.",
  missingDate: "Fecha no disponible",
  today: "Hoy",
  yesterday: "Ayer",
  weekdays: ["dom", "lun", "mar", "mié", "jue", "vie", "sáb"],
  states: {
    received: "Recibido",
    reviewing: "En revisión",
    accepted: "Aceptado",
    fixed: "Arreglado",
    spam: "Spam",
    declined: "No aceptado",
  },
} as const;
