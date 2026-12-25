export const notices = {
  title: "Notificaciones",
  all: "Todas",
  unread: "Sin leer",
  launcher: "Launcher",
  beta: "Beta",
  report: "Informes",
  system: "Sistema",
  readAll: "Marcar todo como leído",
  read: "Marcar leído",
  clear: "Limpiar",
  full: "Ver todas las notificaciones",
  empty: "Todo al día",
  emptyHelp: "Aquí verás tus avisos y lanzamientos.",
  emptyFilter: "No hay notificaciones en este filtro.",
  filters: "Filtrar notificaciones",
  readState: "Leído",
  open: "Abrir",
  openLauncher: "Ver Launcher",
  openSettings: "Ver ajustes",
  openReport: "Ver informes",
  today: "Hoy",
  yesterday: "Ayer",
  week: "Esta semana",
  earlier: "Anteriores",
  undated: "Sin fecha",
  localError: "Error local del Hub",
  test: "Notificación de prueba",
  testSent: "Se envió la notificación de prueba.",
  testFailed: "La notificación de prueba falló.",
  unavailable: "Servicios no disponibles.",
  busy: "Vantare está ocupado.",
  failure: "No se pudo completar la acción.",
  launchFailed: "Error del Launcher",
  launchReady: "Programas listos",
  launchReadyBody: (profile?: string) =>
    profile
      ? `${profile} · Programas listos`
      : "La cadena de lanzamiento ha terminado correctamente.",
  residentFailure:
    "El residente del Launcher comunica un error. Revísalo en Launcher.",
  launchFailure: "No se pudo completar el lanzamiento. Revisa el Launcher.",
  updateReady: "Actualización lista",
  updateReadyBody: (version: string) =>
    `La actualización ${version} está preparada.`,
  reportAccepted: "Informe aceptado",
  reportAcceptedBody:
    "Tu informe ha sido aceptado. Puedes consultar su estado en Testing Center.",
  reportFixed: "Informe resuelto",
  reportFixedBody: (version: string | null) =>
    version
      ? `El informe se ha resuelto en ${version}.`
      : "El informe se ha resuelto.",
  count: (count: number) => `${count} sin leer`,
  history: (limit: number) => `Historial de esta sesión · máximo ${limit}`,
};
