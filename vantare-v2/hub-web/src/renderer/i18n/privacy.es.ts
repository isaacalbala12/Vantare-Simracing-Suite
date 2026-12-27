import { reportSendingAvailable } from "../screens/testing/report-sending";

export const privacyText = {
  shared: "Lo que compartes",
  note: "Estos datos no se vinculan a tu cuenta y se procesan en la Unión Europea. Puedes cambiar estas opciones cuando quieras.",
  notConfigured:
    "Esta versión aún no tiene configurado el envío. Tus preferencias quedan guardadas.",
  signIn: "Inicia sesión para consultar y cambiar el permiso de correos.",
  optional:
    "Novedades y ofertas para tu correo principal verificado. Es opcional.",
  saving: "Guardando permiso de correos…",
  enable: "Activar novedades y ofertas",
  disable: "Desactivar novedades y ofertas",
  retry: "Reintentar guardar el permiso de correos",
  refresh: "Consultar permiso de correos",
  what: "Qué sale de tu equipo",
  whatHelp: reportSendingAvailable
    ? "El envío de fallos y uso anónimo depende de tu consentimiento. Los informes de Testing Center, con lo que escribas, solo se envían al confirmarlos. Las respuestas a los cuestionarios se envían al guardarlas, ligadas a tu cuenta."
    : "El envío de fallos y uso anónimo depende de tu consentimiento. Los informes de Testing Center todavía no se pueden enviar. Las respuestas a los cuestionarios sí se envían al guardarlas, ligadas a tu cuenta.",
  never: "Lo que nunca sale",
  neverHelp:
    "Tus contraseñas y claves de acceso no se incluyen en los informes de diagnóstico.",
} as const;
