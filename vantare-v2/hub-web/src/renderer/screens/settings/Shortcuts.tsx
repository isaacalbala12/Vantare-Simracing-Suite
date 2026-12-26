import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState, useSyncExternalStore } from "react";
import { coreKey, offline, useHost } from "../../app/Host";
import { lock } from "../../app/navigation";
import { useUi } from "../../app/UiState";
import { comun, keys as text } from "../../i18n/ajustes.es";
import { t } from "../../i18n/es";
import { Ajuste } from "../../ui/ajustes/Ajuste";
import { Hoja } from "../../ui/ajustes/Hoja";
import { type Pressed, reserved, Tecla } from "../../ui/ajustes/Tecla";
import { Button } from "../../ui/Button";
import { Keycap, Skeleton } from "../../ui/Data";
import {
  type Chord,
  chords,
  chordText,
  defaultChords,
  type Rebindable,
  rebindable,
  resetsZoom,
  sameChord,
  setChord,
  watchChords,
} from "../../ui/hub-shortcuts";
import { Apartado, Fila } from "../../ui/kit/Apartado";

/** El formato que entiende el Lanzador: «ctrl+alt+1». */
const hotkey = (chord: Chord) =>
  [chord.alt && "alt", chord.ctrl && "ctrl", chord.shift && "shift", chord.key]
    .filter(Boolean)
    .join("+")
    .replace("alt+ctrl", "ctrl+alt");
const shown = (value: string) =>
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

/** Las mismas que rechaza el Lanzador para una tecla global. */
const globalReserved = "cvxazysopwnqrtfhdebuilkj";

export function Shortcuts() {
  const { client } = useHost();
  const cache = useQueryClient();
  const navigate = useUi((ui) => ui.navigate);
  const hub = useSyncExternalStore(watchChords, chords);
  const [problem, setProblem] = useState<{ row: string; text: string }>();
  const core =
    useQuery({
      queryKey: coreKey,
      queryFn: async () => offline,
      enabled: false,
    }).data ?? offline;
  const launcherLock = lock("launcher", core.access);
  const query = useQuery({
    queryKey: ["shortcuts"],
    enabled: !!client,
    queryFn: async () => {
      const reply = await client?.request({ method: "shortcuts.get" });
      if (reply?.method !== "shortcuts.get")
        throw new Error("Shortcuts unavailable");
      return reply.value;
    },
  });
  const profiles = query.data?.profiles ?? [];
  const save = useMutation({
    mutationFn: async ({ id, value }: { id: string; value: string }) => {
      const read = await client?.request({
        method: "launcher.profile.get",
        id,
      });
      if (read?.method !== "launcher.profile.get")
        throw new Error("profile unavailable");
      const reply = await client?.request({
        method: "launcher.profile.save",
        draft: { ...read.value.draft, hotkey: value },
        baseRevision: read.value.revision,
      });
      if (reply?.method !== "launcher.profile.save")
        throw new Error("profile not saved");
    },
    onSettled: () =>
      Promise.all([
        cache.invalidateQueries({ queryKey: ["shortcuts"] }),
        cache.invalidateQueries({ queryKey: ["launcher"] }),
      ]),
  });
  /** Lo que ya usa esa combinación, contando Vantare y los perfiles. */
  function used(chord: Pressed, self: string) {
    const action = rebindable.find(
      (item) => item !== self && sameChord(hub[item], chord),
    );
    if (action) return text.used(chordText(chord), text.taken[action]);
    if (resetsZoom(chord)) return text.used(chordText(chord), text.taken.zoom);
    const other = profiles.find(
      (item) => item.id !== self && item.hotkey === hotkey(chord),
    );
    if (other) return text.used(chordText(chord), text.launches(other.name));
  }
  function hubTaken(action: Rebindable) {
    return (chord: Pressed) =>
      reserved(chord) ? text.windows(chordText(chord)) : used(chord, action);
  }
  function profileTaken(id: string) {
    return (chord: Pressed) =>
      chord.meta ||
      (chord.ctrl && !chord.alt && globalReserved.includes(chord.key))
        ? text.windows(chordText(chord))
        : used(chord, id);
  }
  const problemIn = (row: string) =>
    problem?.row === row ? problem.text : undefined;
  const report = (row: string) => (value?: string) =>
    setProblem(value ? { row, text: value } : undefined);
  function changeHub(action: Rebindable, chord?: Chord) {
    if (!setChord(action, chord))
      setProblem({ row: action, text: comun.notSaved });
  }
  return (
    <Hoja>
      <Apartado title={text.profiles}>
        {query.isPending ? (
          <Skeleton label={t("settings.loading")} />
        ) : query.isError || query.data?.protected ? (
          <Fila
            bad
            id="profiles"
            title={text.unreadable}
            detail={text.unreadableHelp}
          >
            <Button onClick={() => void query.refetch()}>{text.reload}</Button>
          </Fila>
        ) : !profiles.length ? (
          <Fila id="profiles" title={text.noProfiles}>
            <Button
              disabled={Boolean(launcherLock)}
              aria-description={launcherLock}
              onClick={() => navigate("launcher")}
            >
              {text.noProfilesAction}
            </Button>
          </Fila>
        ) : (
          profiles.map((profile, index) => {
            const row = profile.id;
            const notSaved = save.isError && save.variables?.id === row;
            const rejected = profile.state === "error";
            return (
              <Ajuste
                key={row}
                id={index === 0 ? "profiles" : `profile-${row}`}
                title={profile.name}
                failed={notSaved}
                bad={Boolean(problemIn(row)) || rejected}
                detail={problemIn(row) ?? (rejected ? text.failed : undefined)}
              >
                <Tecla
                  name={profile.name}
                  value={profile.hotkey ? shown(profile.hotkey) : undefined}
                  disabled={Boolean(launcherLock)}
                  busy={save.isPending && save.variables?.id === row}
                  taken={profileTaken(row)}
                  onProblem={report(row)}
                  onChange={(chord) =>
                    save.mutate({ id: row, value: hotkey(chord) })
                  }
                  onRemove={
                    profile.hotkey
                      ? () => save.mutate({ id: row, value: "" })
                      : undefined
                  }
                />
              </Ajuste>
            );
          })
        )}
      </Apartado>
      <Apartado title={text.hub}>
        {rebindable.map((action) => {
          const changed = !sameChord(hub[action], defaultChords[action]);
          return (
            <Ajuste
              key={action}
              id={action}
              title={text[action]}
              bad={Boolean(problemIn(action))}
              detail={problemIn(action)}
            >
              {changed && (
                <Button
                  variant="ghost"
                  disabled={Boolean(
                    used({ ...defaultChords[action], meta: false }, action),
                  )}
                  onClick={() => changeHub(action)}
                >
                  {text.restore(chordText(defaultChords[action]))}
                </Button>
              )}
              <Tecla
                name={text[action]}
                value={chordText(hub[action])}
                taken={hubTaken(action)}
                onProblem={report(action)}
                onChange={(chord) => changeHub(action, chord)}
              />
            </Ajuste>
          );
        })}
        <Fila title={text.zoom}>
          <Keycap>{"Ctrl +"}</Keycap>
          <Keycap>{"Ctrl −"}</Keycap>
          <Keycap>{"Ctrl 0"}</Keycap>
        </Fila>
      </Apartado>
    </Hoja>
  );
}
