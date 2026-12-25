// El dibujo de un circuito a partir del nombre que le da el calendario o el juego.
import { circuits, viewBox } from "./generated/circuitos";

/** Letras y cifras: ni tildes, ni signos, ni mayúsculas. */
const clean = (name: string) =>
  name
    .normalize("NFD")
    .toLowerCase()
    .replace(/[^a-z0-9]/g, "");

/** Cómo llama el calendario a lo que el juego llama de otra forma. */
const aliases: Record<string, string> = {
  lemans: "circuit-de-la-sarthe",
  spa: "circuit-de-spa-francorchamps",
  spafrancorchamps: "circuit-de-spa-francorchamps",
  portimao: "algarve-international-circuit",
  imola: "autodromo-enzo-e-dino-ferrari",
  interlagos: "autodromo-jose-carlos-pace",
  monza: "autodromo-nazionale-monza",
  bahrain: "bahrain-international-circuit",
  barcelona: "circuit-de-barcelona",
  cota: "circuit-of-the-americas",
  daytona: "daytona-international-speedway-road-course",
  fuji: "fuji-speedway",
  lagunaseca: "weathertech-raceway-laguna-seca",
  paulricard: "paul-ricard-1a-v2",
  qatarshort: "lusail-short-circuit",
  sebring: "sebring-international-raceway",
};

const files = new Map<string, string>();
for (const circuit of circuits)
  for (const name of circuit.names)
    if (!files.has(clean(name))) files.set(clean(name), circuit.file);

export function trazado(name: string | undefined) {
  if (!name) return undefined;
  // Primero entero; si no, sin el paréntesis del campeonato: «Spa (WEC)».
  for (const candidate of [name, name.replace(/\s*\(.*\)\s*$/, "")]) {
    const key = clean(candidate);
    const file = files.get(key) ?? aliases[key];
    const circuit = circuits.find((item) => item.file === file);
    if (circuit) return { viewBox, path: circuit.path };
  }
  return undefined;
}
