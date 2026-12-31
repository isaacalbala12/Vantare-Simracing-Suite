import { useMutation } from "@tanstack/react-query";
import { useCallback, useEffect, useRef, useState } from "react";
import type {
  EngineerPreviewResult,
  EngineerView,
} from "../../../contract/generated/contract";
import { useDraft, useDrafts } from "../../app/drafts";
import { useHost } from "../../app/Host";
import type { useEngineer } from "./data";

/** La única frase que se pide para probar la voz. */
export const testPhrase = (view: EngineerView) =>
  view.phrases.find((phrase) => phrase.family === "spotter");

// Lo que contesta un proceso que se está yendo o que aún no ha llegado.
const notYet: EngineerPreviewResult[] = ["disabled", "notRunning", "noAnswer"];
// Con tope: si no se entera nunca, se deja de pedir y se dice.
const tries = 5;
const retryMs = 1500;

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
  const drafts = useDrafts();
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
  // Con otro volumen u otro idioma, lo que dijo la prueba ya no vale.
  // biome-ignore lint/correctness/useExhaustiveDependencies: son lo que la invalida.
  useEffect(reset, [settings?.enabled, settings?.volume, settings?.locale]);

  // Intentos que le quedan al saludo de recién encendido; 0, no hay saludo.
  const [hello, setHello] = useDraft("engineer.hello", 0);
  const round = () => drafts.get<number>("engineer.helloRound") ?? 0;
  const { mutate, isPending } = mutation;
  // biome-ignore lint/correctness/useExhaustiveDependencies: `round` lee el almacén.
  useEffect(() => {
    // Mientras se guarda, el núcleo aún no sabe que se ha encendido.
    if (!hello || !view || state.saving) return;
    if (!view.settings.enabled) return setHello(0);
    if (!view.running || isPending) return;
    setHello(0);
    const phrase = testPhrase(view);
    const { locale, volume } = view.settings;
    if (!phrase || !volume || view.missingVoices.includes(locale)) return;
    const from = round();
    mutate({
      intent: phrase.intent,
      judge: (answer) => {
        if (!notYet.includes(answer) || hello <= 1) return true;
        setTimeout(() => {
          // Apagado o vuelto a encender entretanto, este intento sobra.
          if (round() === from) setHello(hello - 1);
        }, retryMs);
        return false;
      },
    });
  }, [hello, view, state.saving, isPending, mutate, setHello]);

  return {
    sounding,
    result,
    pending: isPending,
    play: (intent: string) => mutate({ intent }),
    /** Encender o apagar desde la pantalla. */
    turn(enabled: boolean) {
      drafts.set("engineer.helloRound", round() + 1);
      setHello(enabled ? tries : 0);
      reset();
      state.change({ enabled });
    },
  };
}
