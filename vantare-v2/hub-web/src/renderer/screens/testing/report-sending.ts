/**
 * Único interruptor del envío de informes (issue 3024). Está apagado porque no consta
 * desplegado el servidor de `testing.report.v2`: al desplegarlo, ponerlo a true.
 * Solo decide qué ofrece la pantalla; la lógica de envío no cambia.
 */
export const reportSendingAvailable: boolean = false;
