import type { Closed } from "../app/navigation";

/** Textos del armazón de la maqueta A. */
export const frameText = {
  nextNotice: (title: string) => `Ver el siguiente aviso: ${title}`,
  otherNotices: (titles: string[]) =>
    `${titles.length === 1 ? "Hay otro aviso" : "Hay otros avisos"}: ${titles.join(". ")}`,
  sections: {
    home: "Inicio",
    calendar: "Calendario",
    launcher: "Lanzador",
    studio: "Studio",
    strategy: "Estrategia",
    analysis: "Análisis",
    engineer: "Ingeniero",
    tests: "Pruebas",
    roadmap: "Novedades",
  },
  summary: "Resumen",
  upcoming: "Próximas",
  notices: "Avisos",
  seeCalendar: "Ver el calendario",
  today: "Hoy",
  nothingUpcoming: "No hay salidas a la vista",
  settings: "Ajustes",
  search: "Buscar",
  back: "Atrás",
  forward: "Adelante",
  fold: "Plegar el menú (Ctrl B)",
  unfold: "Desplegar el menú (Ctrl B)",
  rail: "Mostrar u ocultar la columna de ayuda",
  offline: "Sin conexión",
  onTrack: "En pista",
  offTrack: "Fuera de pista",
  profiles: "Perfiles",
  profilesPanel: "Perfiles, panel",
  newProfile: "Nuevo perfil",
  plan: { tester: "Tester", free: "Beta" },
  closed: {
    beta: {
      calendar: ["", ""],
      strategy: [
        "Estrategia está en pruebas. ¿La activo?",
        "Calcula cuándo parar y cuánto cargar.",
      ],
      analysis: [
        "Análisis está en pruebas. ¿Lo activo?",
        "Te enseña dónde pierdes tiempo con tus propias vueltas.",
      ],
    },
    plan: {
      calendar: ["", ""],
      strategy: ["Estrategia llegará pronto.", ""],
      analysis: [
        "Análisis está en pruebas.",
        "De momento lo abren Founders y los testers. En Cuenta ves tu plan.",
      ],
    },
    blocked: {
      calendar: [
        "Calendario está cerrado.",
        "No se ha podido comprobar tu acceso. Míralo en Cuenta.",
      ],
      strategy: ["", ""],
      analysis: ["", ""],
    },
  } satisfies Record<
    Closed,
    Record<"calendar" | "strategy" | "analysis", [string, string]>
  >,
  activate: "Activar",
  account: "Ver mi cuenta",
};
