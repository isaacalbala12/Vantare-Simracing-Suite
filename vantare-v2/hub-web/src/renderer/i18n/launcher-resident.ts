import type {
  RegistrationState,
  ResidentQuestionKind,
} from "../../contract/generated/contract";
import type { AnswerRejection } from "../screens/launcher/resident-answer-model";
export const residentText = {
  title: "Decisión de lanzamiento",
  close: "Cerrar",
  closeSymbol: "×",
  pending: "Hay una decisión de lanzamiento pendiente.",
  open: "Ver decisión",
  readOnly: "Esta versión de Vantare no permite responder desde aquí.",
  answerStatusLabel: "Estado de la respuesta",
  answerHelp:
    "Elige una respuesta para la pregunta actual. Cerrar este panel no responde ni cancela el lanzamiento.",
  trustUnavailable:
    "La autorización de aplicaciones requiere revisar el perfil en el editor. No se puede conceder desde esta pregunta.",
  answerUnavailable:
    "Esta pregunta no está disponible para responder con tu cuenta ahora.",
  rejection: {
    "wrong-instance": "Vantare se ha reiniciado. Revisa la pregunta actual.",
    "account-changed": "La cuenta ha cambiado. Revisa la pregunta actual.",
    "authority-unavailable": "No se pueden comprobar los permisos actuales.",
    denied: "Los permisos actuales no permiten esta respuesta.",
    "revision-mismatch": "El perfil ha cambiado. Revisa la pregunta actual.",
    "unscoped-run": "Este lanzamiento no admite respuestas comprobadas.",
    "wrong-run": "La pregunta pertenece a otro lanzamiento.",
    "stale-question":
      "La pregunta ha cambiado o ha caducado. Revisa la pregunta actual.",
    "invalid-action": "Esta acción no está ofrecida en la pregunta actual.",
    "trust-requires-editor":
      "La autorización requiere revisar el perfil en el editor.",
    unavailable: "Vantare no está disponible para recibir esta respuesta.",
    busy: "Hay otra orden pendiente. Espera antes de volver a responder.",
    unsupported: "Esta versión de Vantare no lo permite.",
    rejected: "No se ha aceptado la respuesta. Revisa la pregunta actual.",
  } satisfies Record<AnswerRejection, string>,
  answerState: {
    sending: "Enviando la respuesta…",
    queued: "Respuesta enviada. Esperando la confirmación…",
    accepted: "Respuesta aceptada. Todavía no ha terminado.",
    rejected: "Respuesta rechazada. No se ha aplicado.",
    unknown:
      "Resultado desconocido: no se ha podido confirmar la respuesta. No se repetirá automáticamente.",
    finished: "Ha terminado.",
    failed: "Ha terminado con un fallo.",
    cancelled: "Se ha cancelado.",
  },
  failed: "Vantare ha tenido un error al lanzar.",
  question: {
    authorization:
      "Vantare pide tu autorización antes de lanzar una aplicación.",
    alreadyRunning: "Una aplicación de este perfil ya está abierta.",
    failure: "Un paso del lanzamiento necesita una decisión.",
    closing: "Vantare necesita saber qué hacer con las aplicaciones iniciadas.",
    generic: "Vantare está esperando una decisión.",
  } satisfies Record<ResidentQuestionKind, string>,
  registration: {
    registered: "Registrado en Windows",
    inactive: "Sin registro activo",
    error: "No se pudo registrar el atajo en Windows.",
    unconfirmed: "Registro no confirmado · abre Vantare desde el instalador",
  } satisfies Record<RegistrationState, string>,
};
