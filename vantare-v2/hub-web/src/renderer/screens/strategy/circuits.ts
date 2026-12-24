// La única lista de circuitos de Estrategia. `value` es lo que se guarda: el
// nombre que publica LMU (core-go/internal/planreserve/names.go y
// native/compositor/src/widgets/track_map/pistas.rs), para que el plan case
// después con el juego. `aliases` son las otras formas de llamarlo (calendario,
// nombre corto). Lo que puede ser más de un trazado no está a propósito.
export type Circuit = {
  value: string;
  label: string;
  aliases?: readonly string[];
};

export const circuits: readonly Circuit[] = [
  {
    value: "Circuit de Barcelona",
    label: "Barcelona",
    aliases: ["Barcelona (ELMS)"],
  },
  {
    value: "Autodromo Nazionale Monza",
    label: "Monza",
    aliases: ["Monza (WEC)"],
  },
  { value: "Monza Curva Grande Circuit", label: "Monza (Curva Grande)" },
  { value: "Autodromo Enzo e Dino Ferrari", label: "Imola" },
  { value: "Fuji Speedway", label: "Fuji" },
  { value: "Fuji Speedway Classic", label: "Fuji (Classic)" },
  { value: "Circuit of the Americas", label: "COTA" },
  { value: "COTA National Circuit", label: "COTA (National)" },
  {
    value: "Autódromo José Carlos Pace",
    label: "Interlagos",
    aliases: ["Interlagos (WEC)"],
  },
  {
    value: "Circuit de Spa-Francorchamps",
    label: "Spa-Francorchamps",
    aliases: [
      "Spa",
      "Spa (WEC)",
      "Spa (ELMS)",
      "Spa-Francorchamps (WEC)",
      "Circuit de Spa-Francorchamps Endurance",
    ],
  },
  {
    value: "Circuit de la Sarthe",
    label: "Le Mans",
    aliases: ["La Sarthe"],
  },
  { value: "Circuit de la Sarthe Mulsanne", label: "Le Mans (Mulsanne)" },
  {
    value: "Algarve International Circuit",
    label: "Portimao",
    aliases: ["Portimao (WEC)"],
  },
  { value: "WeatherTech Raceway Laguna Seca", label: "Laguna Seca" },
  { value: "Bahrain International Circuit", label: "Bahrain" },
  { value: "Bahrain Outer Circuit", label: "Bahrain (Outer)" },
  {
    value: "Sebring International Raceway",
    label: "Sebring",
    aliases: ["Sebring (WEC)"],
  },
  {
    value: "Daytona International Speedway Road Course",
    label: "Daytona",
    aliases: ["Daytona International Speedway"],
  },
  { value: "Lusail International Circuit", label: "Lusail" },
  { value: "Lusail Short Circuit", label: "Lusail (Short)" },
  {
    value: "Paul Ricard - 1A-V2",
    label: "Paul Ricard (1A)",
    aliases: ["Paul Ricard (Layout 1A)"],
  },
  {
    value: "Silverstone Grand Prix Circuit - ELMS",
    label: "Silverstone (ELMS)",
  },
  {
    value: "Silverstone International Circuit",
    label: "Silverstone (International)",
  },
];

// Sin tildes, signos ni mayúsculas, como casa el núcleo. Nunca por parecido.
const plain = (name: string) =>
  name
    .normalize("NFD")
    .replace(/\p{M}/gu, "")
    .toLowerCase()
    .replace(/[^\p{L}\p{N}]+/gu, " ")
    .trim();

const byName = new Map(
  circuits.flatMap((circuit) =>
    [circuit.value, circuit.label, ...(circuit.aliases ?? [])].map(
      (name) => [plain(name), circuit.value] as const,
    ),
  ),
);

/** El circuito de la lista que se llama así; `null` si no se sabe. */
export const circuitFor = (name: string | null | undefined): string | null =>
  (name && byName.get(plain(name))) || null;
