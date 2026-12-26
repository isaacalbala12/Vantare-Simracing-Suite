import { useMutation } from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";
import {
  type EngineerFamily,
  type EngineerKeyRejection,
  type EngineerPreviewResult,
  type EngineerView,
  engineerFamilies,
  engineerLocales,
} from "../../../contract/generated/contract";
import { useHost } from "../../app/Host";
import { Glyph } from "../../assets/icons/Glyph";
import { keys as keysText } from "../../i18n/ajustes.es";
import { engineer as text } from "../../i18n/engineer.es";
import { hotkey, reserved, shown, Tecla } from "../ajustes/Tecla";
import { Button } from "../Button";
import { Segmented, Slider, Switch } from "../Forms";
import {
  chords,
  chordText,
  rebindable,
  resetsZoom,
  sameChord,
} from "../hub-shortcuts";
import { Apartado, Fila } from "../kit/Apartado";
import { shake } from "../kit/motion";
import { mmss, type useEngineer, useRace, useRaces } from "./data";

type State = ReturnType<typeof useEngineer> & { view: EngineerView };

const levels: Record<"danger" | "normal" | "all", EngineerFamily[]> = {
  danger: ["spotter", "flags"],
  normal: ["spotter", "flags", "fuel", "pitstops"],
  all: [...engineerFamilies],
};
// Tantos como tipos de aviso: las dos tarjetas acaban a la vez.
const latest = engineerFamilies.length;

/** La frase que se acaba de probar, mientras suena, y lo que contestó. */
function usePreview() {
  const { client } = useHost();
  const [sounding, setSounding] = useState<string>();
  const [result, setResult] = useState<EngineerPreviewResult>();
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined);
  useEffect(() => () => clearTimeout(timer.current), []);
  const mutation = useMutation({
    mutationFn: async (phrase: { intent: string; text: string }) => {
      const reply = await client?.request({
        method: "engineer.preview",
        intent: phrase.intent,
      });
      if (reply?.method !== "engineer.preview")
        throw new Error("Engineer unavailable");
      return reply.result;
    },
    onMutate: () => {
      clearTimeout(timer.current);
      setSounding(undefined);
      setResult(undefined);
    },
    onSuccess: (answer, phrase) => {
      if (answer !== "played") return setResult(answer);
      setSounding(phrase.text);
      timer.current = setTimeout(() => setSounding(undefined), 1800);
    },
    onError: () => setResult("failed"),
  });
  return {
    sounding,
    result,
    pending: mutation.isPending,
    play: mutation.mutate,
  };
}

export function Voice({ state, said }: { state: State; said: () => void }) {
  const { view } = state;
  const { settings } = view;
  const preview = usePreview();
  const families = engineerFamilies.filter((family) => settings[family]);
  const level = Object.entries(levels).find(
    ([, list]) =>
      list.length === families.length &&
      list.every((family) => settings[family]),
  )?.[0];
  const key = settings.muteKey ? shown(settings.muteKey) : "";
  const missing = view.running && view.missingVoices.includes(settings.locale);
  const [big, help] = !settings.enabled
    ? [text.off, text.offHelp]
    : !view.running
      ? [text.notRunning, text.notRunningHelp]
      : preview.sounding
        ? [`«${preview.sounding}»`, text.soundsSo]
        : view.muted
          ? [
              text.muted,
              // Sin el juego en marcha, la tecla no es del Ingeniero.
              view.keyState === "waiting"
                ? text.mutedWaiting
                : text.mutedHelp(key),
            ]
          : [
              text.on,
              missing
                ? text.missingVoice(text.voices[settings.locale])
                : settings.volume === 0
                  ? text.volumeZero
                  : text.onHelp,
            ];
  const canHear = settings.enabled && view.running && !preview.pending;
  const test = view.phrases.find((phrase) => phrase.family === "spotter");
  return (
    <>
      <section className="h-eng-hero" aria-label={text.title}>
        <div className="h-eng-now">
          <p
            className="h-eng-big"
            data-long={big.length > 12 || undefined}
            role="status"
          >
            {big}
          </p>
          <p className="h-eng-cap">{help}</p>
          {(state.notice || view.unreadable || preview.result) && (
            <p className="h-eng-warn" role="alert">
              {state.notice ??
                (preview.result
                  ? text.results[preview.result]
                  : text.unreadable)}
            </p>
          )}
          <div className="h-eng-actions">
            {!settings.enabled ? (
              <Button
                variant="primary"
                onClick={() => state.change({ enabled: true })}
              >
                <Glyph name="headphones" />
                {text.turnOn}
              </Button>
            ) : (
              <>
                {missing && settings.locale !== "es" ? (
                  <Button
                    variant="primary"
                    onClick={() => state.change({ locale: "es" })}
                  >
                    {text.useSpanish}
                  </Button>
                ) : (
                  view.running &&
                  test && (
                    <Button
                      variant="primary"
                      busy={preview.pending}
                      onClick={() => preview.play(test)}
                    >
                      <Glyph name="play" />
                      {preview.sounding ? text.testing : text.test}
                    </Button>
                  )
                )}
                <Button onClick={() => state.change({ enabled: false })}>
                  {text.turnOff}
                </Button>
              </>
            )}
          </div>
        </div>
        <Sound state={state} />
      </section>
      <div className="h-eng-low">
        <Apartado
          title={text.about}
          action={
            <Segmented
              label={text.level}
              value={level ?? ""}
              options={(["danger", "normal", "all"] as const).map((value) => ({
                value,
                label: text.levels[value],
              }))}
              onChange={(value) => {
                const list = levels[value as keyof typeof levels];
                state.change(
                  Object.fromEntries(
                    engineerFamilies.map((family) => [
                      family,
                      list.includes(family),
                    ]),
                  ),
                );
              }}
            />
          }
        >
          {engineerFamilies.map((family) => {
            const [title, detail] = text.families[family];
            const phrase = view.phrases.find((item) => item.family === family);
            return (
              <Fila key={family} title={title} detail={detail}>
                <Button
                  variant="ghost"
                  aria-label={text.hearName(title)}
                  disabled={!canHear || !phrase}
                  onClick={() => phrase && preview.play(phrase)}
                >
                  {text.hear}
                </Button>
                <Switch
                  label={title}
                  hideLabel
                  checked={settings[family]}
                  pending={state.saving}
                  onCheckedChange={(checked) =>
                    state.change({ [family]: checked })
                  }
                />
              </Fila>
            );
          })}
        </Apartado>
        <Last said={said} />
      </div>
    </>
  );
}

/** Voz, volumen y la tecla para callarlo. */
function Sound({ state }: { state: State }) {
  const { settings, keyState } = state.view;
  const [volume, setVolume] = useState<number>();
  const [problem, setProblem] = useState<string>();
  const [listening, setListening] = useState(false);
  const [chosen, setChosen] = useState(false);
  const keyRow = useRef<HTMLDivElement>(null);
  const key = settings.muteKey ? shown(settings.muteKey) : "";
  const fail = (message: string) => {
    setProblem(message);
    setChosen(false);
    if (keyRow.current) shake(keyRow.current);
  };
  function rejected(chosenKey: string) {
    return (why: EngineerKeyRejection) =>
      fail(
        why.reason === "profile"
          ? text.keyProfile(chosenKey, why.name)
          : why.reason === "windows"
            ? text.keyWindows(chosenKey)
            : text.keyInvalid(chosenKey),
      );
  }
  const stuck =
    keyState === "inUse"
      ? text.keyInUse
      : keyState === "failed"
        ? text.keyFailed
        : keyState === "invalid"
          ? text.keyInvalid(key)
          : undefined;
  const note = problem ?? stuck;
  return (
    <div className="h-eng-sound">
      <h2>{text.sound}</h2>
      <Fila title={text.voice}>
        <Segmented
          label={text.voice}
          value={settings.locale}
          options={engineerLocales.map((value) => ({
            value,
            label: text.voices[value],
          }))}
          onChange={(value) =>
            state.change({ locale: value as typeof settings.locale })
          }
        />
      </Fila>
      <Fila title={text.volume}>
        <Slider
          label={text.volume}
          hideLabel
          min={0}
          max={100}
          value={volume ?? settings.volume}
          onChange={setVolume}
          onValueCommitted={(value) => {
            setVolume(undefined);
            state.change({ volume: value });
          }}
        />
      </Fila>
      <div ref={keyRow}>
        <Fila
          title={text.muteKey}
          bad={!!note}
          detail={
            note ? (
              <span role="alert">{note}</span>
            ) : listening ? (
              text.keyListening
            ) : chosen ? (
              text.keyTaken
            ) : (
              text.muteKeyHelp
            )
          }
        >
          <Tecla
            name={text.muteKeyName}
            value={key || undefined}
            functionKeys={{ help: text.keyNeeds, f12: text.keyF12 }}
            onListening={(value) => {
              setListening(value);
              if (value) setChosen(false);
            }}
            onProblem={(message) =>
              message ? fail(message) : setProblem(undefined)
            }
            // Los atajos del Hub se miran aquí; perfiles y Windows, el anfitrión.
            taken={(chord) => {
              if (reserved(chord)) return keysText.windows(chordText(chord));
              const set = chords();
              const action = rebindable.find((item) =>
                sameChord(set[item], chord),
              );
              if (action)
                return keysText.used(chordText(chord), keysText.taken[action]);
              if (resetsZoom(chord))
                return keysText.used(chordText(chord), keysText.taken.zoom);
            }}
            onChange={(chord) => {
              const value = hotkey(chord);
              setChosen(true);
              state.change({ muteKey: value }, rejected(shown(value)));
            }}
            onRemove={() => {
              setChosen(false);
              state.change({ muteKey: "" });
            }}
          />
        </Fila>
      </div>
    </div>
  );
}

/** Lo último que dijo o, si aún no ha dicho nada, cómo es. */
function Last({ said }: { said: () => void }) {
  const races = useRaces();
  const last = races.data?.[0];
  const race = useRace(last?.id);
  if (races.isError || race.isError)
    return (
      <Apartado title={text.last}>
        <Fila bad title={text.historyFailed} />
      </Apartado>
    );
  if (races.data && !last)
    return (
      <Apartado title={text.how}>
        {text.howRows.map(([title, detail]) => (
          <Fila key={title} title={title} detail={detail} />
        ))}
      </Apartado>
    );
  const alerts = race.data?.alerts ?? [];
  // Las vueltas tapan lo demás: solo salen si no hay otra cosa.
  const notLaps = alerts.filter((alert) => alert.family !== "laps");
  const rows = (notLaps.length ? notLaps : alerts).slice(-latest).reverse();
  return (
    <Apartado
      title={last && last.kind !== "race" ? text.lastSession : text.last}
      action={
        last && (
          <Button variant="ghost" onClick={said}>
            {text.seeAll(last.alerts)}
            <Glyph name="chevron-right" />
          </Button>
        )
      }
    >
      {rows.map((alert, index) => (
        <div
          className="h-eng-alert"
          // biome-ignore lint/suspicious/noArrayIndexKey: lista fija, sin reordenar.
          key={index}
        >
          <time>{alert.clockS === null ? "" : mmss(alert.clockS)}</time>
          <strong>{alert.text}</strong>
          <span>{text.states[alert.sound]}</span>
        </div>
      ))}
    </Apartado>
  );
}
