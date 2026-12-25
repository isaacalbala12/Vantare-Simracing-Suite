import type { SectorsWhy } from "../app/analysis-sectors";
import { comma, decimal, analysisText as t } from "./analysis.es";
export const comparisonText = {
  crossSession: (a: string, b: string) => `${a} (A) / ${b} (B)`,
  a: "A",
  b: "B",
  swap: "Intercambiar A y B",
  swapSymbol: "⇅",
  select: (side: string, lap: number) => `Vuelta ${lap} como ${side}`,
  unavailable: "Esta vuelta está incompleta o sin cerrar",
  back: "Volver a la lista",
  reopen: "Reabrir y comparar",
  incomparable: "Estas vueltas no se pueden comparar",
  incomparableHelp: "Elige otras dos vueltas de la lista",
  cancelled: "La comparación se ha cancelado",
  cancelledHelp: "Reabre la grabación para volver a comparar estas vueltas",
  timeout: "La comparación ha tardado demasiado",
  timeoutHelp: "Reabre la grabación para volver a intentarlo",
  loading: "Comparando vueltas…",
  updating: "Actualizando la comparación…",
  distance: "Distancia",
  time: "Tiempo",
  axis: "Eje de las gráficas",
  speed: "Velocidad",
  throttle: "Acelerador",
  brake: "Freno",
  delta: "Diferencia A−B",
  deltaShort: "Diferencia",
  positive: "s, + A pierde",
  timeAxis:
    "«Tiempo» pone las trazas sobre el tiempo de cada vuelta; la diferencia se sigue calculando por distancia.",
  noData: "sin datos",
  gapNotice: (from: number, to: number, side: string) =>
    `Sin datos entre ${metres(from)} y ${metres(to)} en ${side}`,
  noDelta: "Diferencia no disponible",
  gapInA:
    "La vuelta A tiene huecos sin datos. Puedes ver sus trazas, pero no cuánto tiempo pierde.",
  gapInB:
    "La vuelta B tiene huecos sin datos. Puedes ver sus trazas, pero no cuánto tiempo pierde.",
  noCommonRange:
    "Estas vueltas no tienen un tramo común con tiempo. Puedes ver sus trazas.",
  common: "Tramo común",
  honesty: "En los tramos sin datos la línea se corta: no se inventa nada.",
  direction: "Por encima de 0, A pierde tiempo frente a B; por debajo, gana.",
  table: "Ver valores en tabla (cada 1 000 m)",
  tableHelp:
    "Valores de la vuelta entera cada 1 000 m. — significa sin datos; no se extrapola ni se unen segmentos distintos.",
  cursor: "Explorar todos los valores de A y B",
  cursorHelp: "Usa las flechas izquierda y derecha para recorrer las trazas.",
  changes: "Dónde cambia más",
  whole: "Ver entera",
  interval: "Tramos de 250 m. Pulsa uno para verlo de cerca.",
  lapLine: (lap?: number) => `Vuelta ${lap ?? t.dash}`,
  losesAt: (time: string, where: string) => `Pierdes ${time} ${where}`,
  between: (from: string, to: string) => `entre ${from} y ${to} km`,
  noLoss: "No pierdes tiempo en ningún tramo",
  noHeadline: "No se puede saber dónde pierdes",
  totals: (a: number, b: number, best: boolean, diff: string) =>
    `Vuelta ${a} contra ${best ? `tu mejor, la ${b}` : `la ${b}`}: ${diff}.`,
  slowerBy: (time: string) => `${time} más lenta en total`,
  fasterBy: (time: string) => `${time} más rápida en total`,
  sameTime: "igual en total",
  minus: "A−B",
  bySector: "Por sector",
  sectorTable: "Tiempo de A y B en cada sector y diferencia A−B",
  recordingWithoutSectors:
    "Por sector: esta grabación no tiene tiempos por sector.",
  sectorDifference: "Diferencia A−B",
  sectorLoses: "A pierde",
  sectorWins: "A gana",
  sectorTies: "igual",
  sectorsWhy: (side: string, lap: number, why: SectorsWhy) =>
    ({
      approximate: `La vuelta ${lap} (${side}) solo tiene tiempo aproximado. Los sectores solo llegan cuando el juego da el tiempo oficial de la vuelta.`,
      gap: `La vuelta ${lap} (${side}) tiene huecos sin datos, así que no tiene sectores.`,
      unfinished: `La vuelta ${lap} (${side}) no se terminó, así que no tiene sectores.`,
      notGiven: `El juego no dio los tres sectores de la vuelta ${lap} (${side}).`,
    })[why],
  noneHaveSectors: "Ninguna de las dos vueltas tiene sectores.",
  sectorsHelp:
    "Los sectores solo van en números: todavía no sabemos en qué punto de la pista empieza cada uno.",
  line: (side: string, lap?: number) => `${side} · vuelta ${lap ?? t.dash}`,
};
export const metres = (n: number) =>
  `${n.toLocaleString("es-ES", { maximumFractionDigits: 0, useGrouping: "always" }).replaceAll(".", " ")} m`;
export const axisLabel = (n: number, time: boolean) =>
  time ? `${decimal(n)} s` : n >= 1000 ? `${decimal(n / 1000)} km` : metres(n);
export const seconds = (n: number | null | undefined) =>
  n == null ? t.dash : `${n >= 0 ? "+" : ""}${comma(n, 3)} s`;
export const compareValue = (n: number | null | undefined, unit: string) =>
  n == null ? t.dash : `${decimal(n)} ${unit}`;
export const distanceInterval = (from: number, to: number) =>
  `${(from / 1000).toLocaleString("es-ES", { minimumFractionDigits: 2, maximumFractionDigits: 2 })} – ${(to / 1000).toLocaleString("es-ES", { minimumFractionDigits: 2, maximumFractionDigits: 2 })} km`;

export const changeSeconds = (n: number) =>
  `${n < 0 ? "−" : "+"}${comma(Math.abs(n), 2)} s`;
