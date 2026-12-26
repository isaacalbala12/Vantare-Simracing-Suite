import { useEffect, useRef, useState } from "react";
import { keys as text } from "../../i18n/ajustes.es";
import { Button } from "../Button";
import { type Chord, digitOf } from "../hub-shortcuts";

/** Ctrl + letra que Windows y los campos de texto ya usan. */
const editing = "cvxazysdprw";

export type Pressed = Chord & { meta: boolean };

/** El formato que entienden el Lanzador y el Ingeniero: «ctrl+alt+1». */
export const hotkey = (chord: Chord) =>
  [chord.ctrl && "ctrl", chord.alt && "alt", chord.shift && "shift", chord.key]
    .filter(Boolean)
    .join("+");
export const shown = (value: string) =>
  value
    .split("+")
    .map((part) =>
      part === "shift"
        ? "Mayús"
        : part.length === 1
          ? part.toUpperCase()
          : part[0]?.toUpperCase() + part.slice(1),
    )
    .join(" ");

export function reserved(chord: Pressed) {
  return (
    chord.meta || (chord.ctrl && !chord.alt && editing.includes(chord.key))
  );
}

/**
 * Tecla que se escucha a sí misma. `taken` dice por qué no vale una
 * combinación; vacío si vale. Esc la deja igual; Supr la quita si se puede.
 */
export function Tecla({
  name,
  value,
  disabled = false,
  busy = false,
  taken,
  onChange,
  onRemove,
  onProblem,
  functionKeys,
  onListening,
}: {
  name: string;
  value?: string;
  disabled?: boolean;
  busy?: boolean;
  taken: (chord: Pressed) => string | undefined;
  onChange: (chord: Chord) => void;
  onRemove?: () => void;
  onProblem: (problem?: string) => void;
  /** También F1 a F11 y F13 a F24 solas; `help` dice qué vale. */
  functionKeys?: { help: string; f12: string };
  onListening?: (listening: boolean) => void;
}) {
  const [listening, setListening] = useState(false);
  const latest = useRef({
    taken,
    onChange,
    onRemove,
    onProblem,
    functionKeys,
  });
  latest.current = { taken, onChange, onRemove, onProblem, functionKeys };
  const heard = useRef(onListening);
  heard.current = onListening;
  useEffect(() => heard.current?.(listening), [listening]);
  useEffect(() => {
    if (!listening) return;
    const stop = () => {
      setListening(false);
      latest.current.onProblem(undefined);
    };
    function press(event: KeyboardEvent) {
      if (event.key === "Tab") {
        stop();
        return;
      }
      event.preventDefault();
      event.stopImmediatePropagation();
      if (event.repeat) return;
      if (event.key === "Escape") return stop();
      if (event.key === "Delete" && latest.current.onRemove) {
        stop();
        latest.current.onRemove();
        return;
      }
      if (["Control", "Alt", "Shift", "Meta", "AltGraph"].includes(event.key))
        return;
      const digit = digitOf(event);
      const letter = /^[a-z]$/i.test(event.key)
        ? event.key.toLowerCase()
        : undefined;
      const functions = latest.current.functionKeys;
      const bare = !event.ctrlKey && !event.altKey && !event.metaKey;
      const fn =
        functions && /^F([1-9]|1\d|2[0-4])$/.test(event.key)
          ? event.key.toLowerCase()
          : undefined;
      if (fn === "f12") return latest.current.onProblem(functions?.f12);
      const pressed = fn ?? digit ?? letter;
      if (!pressed || event.getModifierState("AltGraph"))
        return latest.current.onProblem(functions?.help ?? text.needsKey);
      // Una F va sola; lo demás, con Ctrl o Alt.
      if (fn ? !bare || event.shiftKey : bare)
        return latest.current.onProblem(functions?.help ?? text.needsModifier);
      const chord = {
        key: pressed,
        ctrl: event.ctrlKey,
        alt: event.altKey,
        shift: event.shiftKey,
        meta: event.metaKey,
      };
      const problem = latest.current.taken(chord);
      if (problem) return latest.current.onProblem(problem);
      stop();
      latest.current.onChange({
        key: chord.key,
        ctrl: chord.ctrl,
        alt: chord.alt,
        shift: chord.shift,
      });
    }
    window.addEventListener("keydown", press, true);
    window.addEventListener("pointerdown", stop);
    return () => {
      window.removeEventListener("keydown", press, true);
      window.removeEventListener("pointerdown", stop);
    };
  }, [listening]);
  return (
    <Button
      className="v-tecla"
      data-listening={listening || undefined}
      data-empty={!value || undefined}
      aria-label={
        listening
          ? text.listening(name)
          : value
            ? text.change(name, value)
            : text.add(name)
      }
      disabled={disabled}
      busy={busy}
      onClick={() => setListening(true)}
    >
      {listening ? text.press : (value ?? text.set)}
    </Button>
  );
}
