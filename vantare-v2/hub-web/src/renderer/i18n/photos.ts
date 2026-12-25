export const fotos = {
  title: "Elegir foto",
  auto: "Automática",
  none: "Sin foto",
  otherFolder: "Otra carpeta",
  lmuFolder: "Carpeta de LMU",
  close: "Cerrar",
  loading: "Leyendo las capturas…",
  empty: "No hay capturas en esta carpeta.",
  missing: "No se encuentra la carpeta de capturas.",
  paused: "Las fotos esperan a que salgas de pista.",
  failed: "No se han podido leer las capturas.",
  photo: (number: number) => `Captura ${number}`,
} as const;
