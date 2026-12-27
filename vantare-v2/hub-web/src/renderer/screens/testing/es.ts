export const testingText = {
  sessionDiscarded:
    "La sesión ha cambiado y el informe sin guardar se ha descartado",
  legacy: {
    archived:
      "Se archivó el borrador antiguo y se conservó el borrador actual del núcleo.",
    imported:
      "Se recuperó el borrador antiguo. Se conserva una copia original.",
    importedTrimmed:
      "Se recuperó el borrador antiguo y se limpió o recortó el texto. Se conserva una copia original.",
    preserved: "El borrador antiguo se ha conservado.",
  },
  credit: "Quiero aparecer en los agradecimientos",
  creditHelp:
    "Opcional y revocable. Las notas podrán acreditar tu informe con un identificador de colaborador, sin nombre ni email. Retirarlo no cambia notas ya publicadas.",
  understood: "Entendido",
  fixedNotice: "Tu informe está arreglado. Gracias por avisar.",
  acceptedNotice: "Tu informe ha sido aceptado. Gracias por avisar.",
  failed: "No se pudo completar la operación. Se conserva tu borrador.",
  autosaveFailed: "No se pudo autoguardar; el texto sigue en el editor",
  offline: "Sin conexión con el núcleo. El texto sigue en el editor.",
  denied:
    "Tu cuenta no tiene acceso a esta operación. El borrador se conserva.",
  evidencePending:
    "Las capturas todavía no están disponibles. El borrador se conserva.",
  cleanupPending: "Borrador pendiente de limpiar",
  preserved: "Borrador posterior conservado",
  retry: "Reintentar",
  closeWithoutSave: "Cerrar sin guardar",
  closeUnsaved:
    "Hay cambios sin guardar. Guarda o descarta el borrador antes de cerrar o reiniciar.",
  reviewAgain: "Revisa de nuevo la operación antes de continuar.",
  unknownState: "Estado no disponible",
  states: {
    received: "Recibido",
    reviewing: "En revisión",
    accepted: "Aceptado",
    fixed: "Arreglado",
    declined: "No aceptado",
    spam: "No aceptado",
  },
} as const;
