import { useQuery } from "@tanstack/react-query";
import { useId, useState } from "react";
import type {
  ReleaseNote,
  UpdatesView,
} from "../../../contract/generated/contract";
import { coreKey, offline } from "../../app/Host";
import { useUpdates } from "../../app/UpdatesState";
import { Glyph } from "../../assets/icons/Glyph";
import { help as text } from "../../i18n/ajustes.es";
import { newsDates } from "../../i18n/news-dates";
import { Button } from "../Button";
import { Segmented } from "../Forms";
import { Apartado, Fila } from "../kit/Apartado";

type Channel = keyof typeof text.tabs;
const channels = Object.keys(text.tabs) as Channel[];
const shownAtFirst = 5;

/** Las versiones de un canal (o todas), la más reciente primero. */
export function versions(news: ReleaseNote[], channel?: string) {
  const tags = new Map<string, ReleaseNote[]>();
  for (const note of news)
    if (!channel || note.channel === channel)
      tags.set(note.tag, [...(tags.get(note.tag) ?? []), note]);
  return [...tags]
    .map(([tag, notes]) => ({ tag, notes, date: newsDates[tag] ?? "" }))
    .sort(
      (a, b) =>
        b.date.localeCompare(a.date) ||
        b.tag.localeCompare(a.tag, "es", { numeric: true }),
    );
}

const day = (date: string) =>
  date
    ? new Date(`${date}T12:00:00`).toLocaleDateString("es-ES", {
        day: "numeric",
        month: "long",
      })
    : "";

function counts(notes: ReleaseNote[]) {
  return Object.entries(text.counts)
    .map(([kind, [one, many]]) => {
      const n = notes.filter((note) => note.kind === kind).length;
      return n ? `${n} ${n === 1 ? one : many}` : "";
    })
    .filter(Boolean)
    .join(", ");
}

function Lista({ view, channel }: { view: UpdatesView; channel: Channel }) {
  const list = versions(view.news, channel);
  const [open, setOpen] = useState<string | undefined>(list[0]?.tag);
  const [all, setAll] = useState(false);
  const prefix = useId();
  if (!list.length) return <Fila title={text.none} />;
  return (
    <>
      {(all ? list : list.slice(0, shownAtFirst)).map((version) => {
        const name = version.tag.replace(/^v/, "");
        const expanded = open === version.tag;
        const panel = `${prefix}-${version.tag}`;
        return (
          <div className="v-version" key={version.tag}>
            <button
              type="button"
              aria-expanded={expanded}
              aria-controls={expanded ? panel : undefined}
              onClick={() => setOpen(expanded ? undefined : version.tag)}
            >
              <strong>{name}</strong>
              <span>{day(version.date)}</span>
              <span>{counts(version.notes)}</span>
              <em>{name === view.version ? text.isInstalled : ""}</em>
              <Glyph
                name={expanded ? "chevron-down" : "chevron-right"}
                size={16}
              />
            </button>
            {expanded && (
              <ul id={panel}>
                {version.notes.map((note) => (
                  <li key={note.title}>
                    <span>{note.kind}</span>
                    <div>
                      <strong>{note.title}</strong>
                      <p>{note.summary}</p>
                    </div>
                  </li>
                ))}
              </ul>
            )}
          </div>
        );
      })}
      {!all && list.length > shownAtFirst && (
        <div className="v-version-more">
          <Button onClick={() => setAll(true)}>
            {text.more(list.length - shownAtFirst)}
          </Button>
        </div>
      )}
    </>
  );
}

/** Los testers ven los tres canales; los demás, solo el estable. */
export function Cambios() {
  const view = useUpdates().data;
  const core =
    useQuery({
      queryKey: coreKey,
      queryFn: async () => offline,
      enabled: false,
    }).data ?? offline;
  const tester =
    core.access.verified && !core.access.blocked && core.access.tester;
  const [chosen, setChosen] = useState<Channel>("testers");
  if (!view) return null;
  const channel = tester ? chosen : "master";
  // Sin notas en el único canal que ve, no hay nada que contar.
  if (!tester && !versions(view.news, channel).length) return null;
  return (
    <div data-fila="changes">
      <Apartado
        title={text.changes}
        action={
          tester && (
            <Segmented
              label={text.channel}
              options={channels.map((value) => ({
                value,
                label: text.tabs[value],
              }))}
              value={channel}
              onChange={(next) => {
                const value = channels.find((item) => item === next);
                if (value) setChosen(value);
              }}
            />
          )
        }
      >
        {tester && <Fila title={text.says[channel]} />}
        <Lista key={channel} view={view} channel={channel} />
      </Apartado>
    </div>
  );
}
