// "Colocar en pantalla": lo que las dos ventanas del Hub dicen al proceso
// principal. La del Hub abre y cierra; la de colocar avisa de que se ha pintado,
// de que sigue viva, y se cierra.

export const placeChannel = "vantare:place";
export const placeStateChannel = "vantare:place-state";
/** La ventana de colocar carga el mismo programa con `?modo=colocar`. */
export const placeMode = "colocar";

export type PlaceCommand = "open" | "close" | "ready" | "beat" | "fail";
export type PlaceOpen = "opened" | "live" | "noMonitor" | "failed";
/** Por qué se cerró; `done` es lo pedido y no se avisa. */
export type PlaceEnd = "done" | "live" | "failed" | "monitor";
export type PlaceState = { open: boolean; reason?: PlaceEnd };
