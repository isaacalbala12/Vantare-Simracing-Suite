/** Shared by the actual registrations and partial-window modality. */
export const hubKeys = {
  commands: "k",
  sidebar: "b",
  notifications: "n",
  launch: "l",
  save: "s",
  zoomIn: ["+", "="],
  zoomOut: "-",
  zoomReset: "0",
  undo: "z",
  redo: "y",
  duplicate: "d",
} as const;
export const zoomKeys: readonly string[] = [
  ...hubKeys.zoomIn,
  hubKeys.zoomOut,
  hubKeys.zoomReset,
];
type Binding = {
  key: string;
  ctrl: boolean;
  alt: boolean;
  meta: boolean;
  shift?: boolean;
};
type Action =
  | "commands"
  | "sidebar"
  | "context"
  | "notifications"
  | "launch"
  | "zoomIn"
  | "zoomOut"
  | "zoomReset";
const control = { ctrl: true, alt: false, meta: false, shift: false };

/** Las teclas que se pueden cambiar en Ajustes. */
export const rebindable = [
  "launch",
  "commands",
  "sidebar",
  "context",
  "notifications",
] as const;
export type Rebindable = (typeof rebindable)[number];
export interface Chord {
  key: string;
  ctrl: boolean;
  alt: boolean;
  shift: boolean;
}
const chord = (key: string, alt = false, shift = false): Chord => ({
  key,
  ctrl: true,
  alt,
  shift,
});
export const defaultChords: Record<Rebindable, Chord> = {
  launch: chord(hubKeys.launch),
  commands: chord(hubKeys.commands),
  sidebar: chord(hubKeys.sidebar),
  context: chord(hubKeys.sidebar, true),
  notifications: chord(hubKeys.notifications, false, true),
};
const storage = "vantare.hubKeys";
function stored(): Partial<Record<Rebindable, Chord>> {
  try {
    const value: unknown = JSON.parse(localStorage.getItem(storage) ?? "{}");
    const result: Partial<Record<Rebindable, Chord>> = {};
    for (const action of rebindable) {
      const item = (value as Record<string, unknown> | null)?.[action] as
        | Chord
        | undefined;
      if (
        item &&
        typeof item.key === "string" &&
        /^[a-z0-9]$/.test(item.key) &&
        (item.ctrl === true || item.alt === true)
      )
        result[action] = {
          key: item.key,
          ctrl: item.ctrl === true,
          alt: item.alt === true,
          shift: item.shift === true,
        };
    }
    return result;
  } catch {
    return {};
  }
}
let current: Record<Rebindable, Chord> | undefined;
const listeners = new Set<() => void>();
export function chords(): Record<Rebindable, Chord> {
  current ??= { ...defaultChords, ...stored() };
  return current;
}
/** Guarda una tecla nueva, o la de fábrica si no se da. Falso si no se pudo. */
export function setChord(action: Rebindable, value?: Chord) {
  const next = stored();
  if (value) next[action] = value;
  else delete next[action];
  try {
    localStorage.setItem(storage, JSON.stringify(next));
  } catch {
    return false;
  }
  current = undefined;
  for (const listener of listeners) listener();
  return true;
}
export function watchChords(listener: () => void) {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}
export function chordText(value: Chord) {
  return [
    value.ctrl && "Ctrl",
    value.alt && "Alt",
    value.shift && "Mayús",
    value.key.toUpperCase(),
  ]
    .filter(Boolean)
    .join(" ");
}
export function sameChord(a: Chord, b: Chord) {
  return (
    a.key === b.key &&
    a.ctrl === b.ctrl &&
    a.alt === b.alt &&
    a.shift === b.shift
  );
}
/** Ctrl 0 vuelve al tamaño normal, con Mayús o sin ella. */
export const resetsZoom = (value: Chord) =>
  value.ctrl && !value.alt && value.key === hubKeys.zoomReset;
const zoomBindings = zoomKeys.flatMap((key) =>
  [false, true].map((shift) => ({
    ...control,
    key,
    shift,
    repeat: true,
    action: (key === hubKeys.zoomReset
      ? "zoomReset"
      : key === hubKeys.zoomOut
        ? "zoomOut"
        : "zoomIn") as Action,
  })),
);
export function hubBindings(): readonly (Binding & {
  action: Action;
  repeat?: boolean;
})[] {
  const set = chords();
  return [
    ...rebindable.map((action) => ({ ...set[action], meta: false, action })),
    ...zoomBindings,
  ];
}
/** El número de la tecla: con Mayús, `event.key` da otro carácter. */
export const digitOf = (event: KeyboardEvent) =>
  /^(?:Digit|Numpad)(\d)$/.exec(event.code)?.[1];
function matches(binding: Binding, event: KeyboardEvent) {
  const pressed =
    (/^\d$/.test(binding.key) ? digitOf(event) : undefined) ??
    event.key.toLowerCase();
  return (
    binding.key === pressed &&
    binding.ctrl === event.ctrlKey &&
    binding.alt === event.altKey &&
    binding.meta === event.metaKey &&
    (binding.shift === undefined || binding.shift === event.shiftKey)
  );
}
export function hubShortcut(event: KeyboardEvent): Action | undefined {
  if (event.isComposing || event.getModifierState("AltGraph")) return;
  return hubBindings().find(
    (binding) => matches(binding, event) && (!event.repeat || binding.repeat),
  )?.action;
}
export function isZoomAction(action: Action | undefined) {
  return action === "zoomIn" || action === "zoomOut" || action === "zoomReset";
}
// Chromium's print/reload/save/undo must not act on the document behind a dialog.
const browserKeys = [
  "p",
  "r",
  "s",
  hubKeys.undo,
  hubKeys.redo,
  hubKeys.duplicate,
];
const keys = new Set<string>([
  ...Object.values(defaultChords).map((binding) => binding.key),
  ...zoomKeys,
  ...browserKeys,
]);
// Windows may report Spanish AltGr as Control+Alt without AltGraph. Match
// exact modifier chords and logical keys instead of exempting all Control+Alt.
export const dialogBindings = [...keys].flatMap((key) => [
  { key, ctrl: true, alt: false, meta: false },
  { key, ctrl: true, alt: true, meta: false },
  { key, ctrl: false, alt: false, meta: true },
  { key, ctrl: false, alt: true, meta: true },
]);
export function dialogShortcut(event: KeyboardEvent) {
  if (isZoomAction(hubShortcut(event))) return false;
  if (
    (event.key.toLowerCase() === hubKeys.undo ||
      event.key.toLowerCase() === hubKeys.redo) &&
    event.target instanceof Element &&
    event.target.closest('input,textarea,[contenteditable="true"]')
  )
    return false;
  return (
    hubShortcut(event) !== undefined ||
    dialogBindings.some((binding) => matches(binding, event))
  );
}
