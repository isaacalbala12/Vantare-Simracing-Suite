import { useEffect, useRef, useState } from "react";
import { keys as text } from "../../i18n/ajustes.es";
import { Button } from "../Button";
import type { Chord } from "../hub-shortcuts";

/** Ctrl + letra que Windows y los campos de texto ya usan. */
const editing = "cvxazysdprw";

export type Pressed = Chord & { meta: boolean };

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
}: {
  name: string;
  value?: string;
  disabled?: boolean;
  busy?: boolean;
  taken: (chord: Pressed) => string | undefined;
  onChange: (chord: Chord) => void;
  onRemove?: () => void;
  onProblem: (problem?: string) => void;
}) {
  const [listening, setListening] = useState(false);
  const latest = useRef({ taken, onChange, onRemove, onProblem });
  latest.current = { taken, onChange, onRemove, onProblem };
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
      const digit = /^(?:Digit|Numpad)(\d)$/.exec(event.code)?.[1];
      const letter = /^[a-z]$/i.test(event.key)
        ? event.key.toLowerCase()
        : undefined;
      const pressed = digit ?? letter;
      if (!pressed || event.getModifierState("AltGraph"))
        return latest.current.onProblem(text.needsKey);
      if (!event.ctrlKey && !event.altKey && !event.metaKey)
        return latest.current.onProblem(text.needsModifier);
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
