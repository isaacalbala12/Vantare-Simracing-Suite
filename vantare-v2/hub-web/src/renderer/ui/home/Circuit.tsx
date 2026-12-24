import tracks from "../../assets/tracks/tracks.json";

const aliases: [string, keyof typeof tracks][] = [
  ["le mans", "lemans_h"],
  ["sarthe", "lemans_h"],
  ["spa", "spa_h"],
  ["monza", "monza_h"],
  ["bahr", "bahrain"],
  ["imola", "imola"],
  ["portim", "portimao"],
  ["interlagos", "interlagos"],
  ["cota", "cota"],
  ["americas", "cota"],
  ["losail", "losail"],
  ["lusail", "losail"],
  ["qatar", "losail"],
  ["silverstone", "silverstone"],
  ["paul ricard", "paulricard"],
  ["barcelona", "barcelona"],
  ["catalunya", "barcelona"],
];
export function knownCircuit(track: string) {
  const name = track.toLowerCase();
  return aliases.find(([alias]) => name.includes(alias))?.[1];
}
/** Silueta del circuito, de adorno. Sin silueta conocida no pinta nada. */
export function Circuit({ track, height }: { track: string; height: number }) {
  const key = knownCircuit(track);
  if (!key) return null;
  const [viewBox, path] = tracks[key];
  return (
    <svg
      viewBox={viewBox}
      height={height}
      width={height * 2}
      preserveAspectRatio="xMidYMid meet"
      aria-hidden="true"
    >
      <path
        d={path}
        fill="none"
        stroke="currentColor"
        strokeWidth="4"
        strokeLinejoin="round"
        vectorEffect="non-scaling-stroke"
      />
    </svg>
  );
}
