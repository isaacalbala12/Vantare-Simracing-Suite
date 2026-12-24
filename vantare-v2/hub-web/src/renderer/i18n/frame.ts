import type { Closed } from "../app/navigation";

/** Textos del armazón de la maqueta A. */
export const frameText = {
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
  tests: "Pruebas y novedades",
  settings: "Ajustes",
  search: "Buscar",
  searchKey: "Ctrl K",
  back: "Atrás",
  forward: "Adelante",
  fold: "Plegar el menú (Ctrl B)",
  unfold: "Desplegar el menú (Ctrl B)",
  rail: "Mostrar u ocultar la columna de ayuda",
  offline: "Sin conexión",
  onTrack: "En pista",
  offTrack: "Fuera de pista",
  profiles: "Perfiles",
  newProfile: "Nuevo perfil",
  openProfile: (name: string) => `Abrir el perfil ${name}`,
  favorite: "Favorito",
  within: (name: string) => `Apartados de ${name}`,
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
    tester: {
      calendar: [
        "Calendario está en pruebas.",
        "De momento lo abre el acceso de tester. En Cuenta ves el tuyo.",
      ],
      strategy: ["Estrategia llegará pronto.", ""],
      analysis: [
        "Análisis está en pruebas.",
        "De momento lo abre el acceso de tester. En Cuenta ves el tuyo.",
      ],
    },
    blocked: {
      calendar: [
        "Calendario está bloqueado.",
        "Tu licencia no se ha podido comprobar. Míralo en Cuenta.",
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
