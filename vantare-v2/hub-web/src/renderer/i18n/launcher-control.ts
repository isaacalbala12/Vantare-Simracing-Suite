import type { ControlRejection } from "../screens/launcher/resident-control-model";
import { residentText } from "./launcher-resident.ts";
export const controlText = {
  title: "Estado del lanzamiento",
  rehearse: "Prueba sin el juego",
  cancel: "Cancelación",
  retryFailed: "Reintentar lo que falló",
  retryAll: "Abrir todo otra vez",
  resultUnknown: "No se sabe cómo acabó. No se puede repetir.",
  noFailed: "No hay nada que reintentar.",
  cancelAction: "Cancelar lanzamiento",
  rehearseHelp: "Abre todo menos Le Mans Ultimate, sin cambiar el perfil.",
  cancelHelp: "Para el lanzamiento. Puede preguntarte qué cerrar.",
  sending: "Enviando la orden…",
  queued: "Orden enviada. Esperando respuesta…",
  accepted: "Orden aceptada. Todavía no ha terminado.",
  rejected: "Orden rechazada. No se ha aplicado.",
  unknown:
    "Resultado desconocido: no se ha podido confirmar la orden. No se repetirá automáticamente.",
  completed: "Ha terminado.",
  cancelled: "Se ha cancelado.",
  failed: "Ha terminado con un fallo.",
  cleanupFailed: "No se pudieron cerrar todos los programas.",
  unavailable: "No se puede conectar con Vantare.",
  unsupported: "Esta versión de Vantare no permite probar ni cancelar.",
  account: "La ejecución pertenece a otra sesión de cuenta.",
  denied:
    "Necesitas permisos vigentes y estar fuera de pista para probar el perfil.",
  busy: "Hay otro lanzamiento en marcha. Espera antes de volver a probar.",
  changed: "El perfil ha cambiado. Revísalo.",
  scanning: "Espera a que termine la detección de programas.",
  active: "No hay nada que cancelar.",
  rejection: {
    ...residentText.rejection,
    unavailable: "Vantare no está disponible para esta orden.",
    busy: "Hay otra orden pendiente. Espera antes de volver a enviar.",
    rejected: "No se ha aceptado la orden. Revisa el estado actual.",
    "document-unavailable": "No se puede leer el perfil guardado.",
    "no-steps": "Este perfil no tiene pasos que probar sin Le Mans Ultimate.",
    "start-failed": "No se pudo empezar.",
    "unknown-run": "No se sabe qué pasó la última vez. No se ha repetido.",
    "no-failed-steps": "No hay nada que reintentar.",
  } satisfies Record<
    ControlRejection | "unknown-run" | "no-failed-steps",
    string
  >,
};
