import { useMutation } from "@tanstack/react-query";
import { useCallback, useEffect, useRef, useState } from "react";
import type {
  EngineerPreviewResult,
  EngineerView,
} from "../../../contract/generated/contract";
import { useHost } from "../../app/Host";
import type { useEngineer } from "./data";

/** La única frase que se pide para probar la voz. */
export const testPhrase = (view: EngineerView) =>
  view.phrases.find((phrase) => phrase.family === "spotter");

// Lo que contesta un proceso que se está yendo o que aún no ha llegado.
const notYet: EngineerPreviewResult[] = [
  "disabled",
  "notRunning",
  "noAnswer",
  "old",
];
const retryMs = 1500;
// Lo que vive el saludo desde «Encender», con todo: más tarde sería un aviso falso.
const helloMs = 10_000;

/** El saludo pendiente: es este objeto o ya no vale. */
type Hello = {
  end?: ReturnType<typeof setTimeout>;
  retry?: ReturnType<typeof setTimeout>;
};

type Request = {
  intent: string;
  /** Si devuelve `false`, la respuesta no se enseña. */
  judge?: (answer: EngineerPreviewResult) => boolean;
};

/**
 * La prueba de voz: la del botón, la de «Oír» y la de recién encendido. Vive en
 * la pantalla, no en una pestaña, para que cambiar de pestaña no la pierda.
 */
export function useVoiceTest(state: ReturnType<typeof useEngineer>) {
  const { client } = useHost();
  const [sounding, setSounding] = useState(false);
  const [result, setResult] = useState<EngineerPreviewResult>();
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined);
  // Sube al olvidar: lo que se pidió antes ya no se enseña.
  const asked = useRef(0);
  const reset = useCallback(() => {
    asked.current += 1;
    clearTimeout(timer.current);
    setSounding(false);
    setResult(undefined);
  }, []);
  useEffect(() => () => clearTimeout(timer.current), []);

  const answered = (
    answer: EngineerPreviewResult,
    request: Request,
    ticket: number | undefined,
  ) => {
    const show = request.judge?.(answer) ?? true;
    if (!show || ticket !== asked.current) return;
    if (answer !== "played") return setResult(answer);
    // El núcleo elige la variante y no dice cuál: no se escribe ninguna frase.
    setSounding(true);
    timer.current = setTimeout(() => setSounding(false), 1800);
  };
  const mutation = useMutation({
    mutationFn: async ({ intent }: Request) => {
      const reply = await client?.request({
        method: "engineer.preview",
        intent,
      });
      if (reply?.method !== "engineer.preview")
        throw new Error("Engineer unavailable");
      return reply.result;
    },
    onMutate: () => {
      reset();
      return asked.current;
    },
    onSuccess: answered,
    onError: (_, request, ticket) => answered("failed", request, ticket),
  });

  const view = state.view;
  const settings = view?.settings;
  // Con otro volumen u otro idioma, callado o vuelto a arrancar, ya no vale.
  // biome-ignore lint/correctness/useExhaustiveDependencies: son lo que la invalida.
  useEffect(reset, [
    settings?.enabled,
    settings?.volume,
    settings?.locale,
    view?.muted,
    view?.running,
  ]);

  // Lo mira el reloj del saludo, que se puso antes de saberlo.
  const running = useRef(false);
  running.current = !!view?.running;
  // El de recién encendido. Vive aquí: al salir de la pantalla se olvida.
  const hello = useRef<Hello>(undefined);
  // Toca pedirlo.
  const [due, setDue] = useState(false);
  const drop = useCallback(() => {
    clearTimeout(hello.current?.end);
    clearTimeout(hello.current?.retry);
    hello.current = undefined;
    setDue(false);
  }, []);
  useEffect(() => drop, [drop]);
  const { mutate, isPending } = mutation;
  useEffect(() => {
    const mine = hello.current;
    // Mientras se guarda, el núcleo aún no sabe que se ha encendido.
    if (!due || !mine || !view || state.saving) return;
    if (!view.settings.enabled) return drop();
    if (!view.running || isPending) return;
    const phrase = testPhrase(view);
    const { locale, volume } = view.settings;
    if (!phrase || !volume || view.missingVoices.includes(locale))
      return drop();
    setDue(false);
    mutate({
      intent: phrase.intent,
      judge: (answer) => {
        // Caducado o sustituido: lo que llegue no se enseña ni se repite.
        if (hello.current !== mine) return false;
        if (!notYet.includes(answer)) {
          drop();
          return true;
        }
        mine.retry = setTimeout(() => setDue(true), retryMs);
        return false;
      },
    });
  }, [due, view, state.saving, isPending, mutate, drop]);

  return {
    sounding,
    result,
    pending: isPending,
    /** La del botón y la de «Oír»: sustituyen al saludo. */
    play(intent: string) {
      drop();
      mutate({ intent });
    },
    /** Encender o apagar desde la pantalla. */
    turn(enabled: boolean) {
      drop();
      reset();
      if (enabled) {
        const mine: Hello = {};
        mine.end = setTimeout(() => {
          drop();
          // Sin marcha, la pantalla ya dice lo que pasa.
          if (running.current) setResult("noAnswer");
        }, helloMs);
        hello.current = mine;
        setDue(true);
      }
      state.change({ enabled });
    },
  };
}
