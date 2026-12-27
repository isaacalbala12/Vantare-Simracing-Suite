// «Publicar en OBS»: el diálogo pregunta al proceso principal si la ventana que
// captura OBS está abierta. Fuera del contrato generado: no sale del equipo.

export const obsChannel = "vantare:obs";

export type ObsStatus = {
  /** La ventana «Vantare OBS» existe. */
  running: boolean;
  /** El motor de overlays no está apagado. */
  engine: boolean;
};
