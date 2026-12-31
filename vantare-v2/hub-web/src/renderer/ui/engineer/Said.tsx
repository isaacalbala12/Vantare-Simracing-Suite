import {
  type EngineerAlert,
  type EngineerFamily,
  type EngineerRace,
  engineerFamilies,
} from "../../../contract/generated/contract";
import { useKept } from "../../app/kept";
import { useRefreshFailed } from "../../app/refresh-failed";
import { Glyph } from "../../assets/icons/Glyph";
import { engineer as text } from "../../i18n/engineer.es";
import { Button } from "../Button";
import { civilDay, clock, datePart } from "../calendarDate";
import { Apartado, Fila } from "../kit/Apartado";
import { MenuButton } from "../kit/Menu";
import { Failure, Loading } from "../kit/State";
import { mmss, useRace, useRaces } from "./data";

const name = (race: EngineerRace) =>
  [text.kinds[race.kind], race.track].filter(Boolean).join(", ");

function when(at: number) {
  const now = Date.now();
  const day = civilDay(at, 0, false);
  const lead =
    day === civilDay(now, 0, false)
      ? "Hoy"
      : day === civilDay(now, -1, false)
        ? "Ayer"
        : `${datePart(at, "day", false)} ${datePart(at, "month", false)}`;
  return `${lead}, ${clock(at, false)}`;
}

/** Lo que te dijo en una sesión, del primer aviso al último. */
export function Said({ voice }: { voice: () => void }) {
  const races = useRaces();
  const [chosen, setChosen] = useKept<string | undefined>(
    "engineer.race",
    undefined,
  );
  const [filter, setFilter] = useKept<EngineerFamily | undefined>(
    "engineer.family",
    undefined,
  );
  const current =
    races.data?.find((race) => race.id === chosen) ?? races.data?.[0];
  const detail = useRace(current?.id);
  // Con algo que enseñar, el fallo al refrescar solo se avisa.
  const failed =
    (races.isError && !races.data) || (detail.isError && !detail.data);
  useRefreshFailed(!failed && (races.isError || detail.isError));
  if (failed)
    return (
      <Failure
        title={text.historyFailed}
        retry={() => void (races.isError ? races : detail).refetch()}
        retryLabel={text.retry}
      />
    );
  if (races.data && !current)
    return (
      <section className="h-eng-hero h-eng-empty">
        <div className="h-eng-now">
          <p className="h-eng-big" data-long="true">
            {text.emptyTitle}
          </p>
          <p className="h-eng-cap">{text.emptyHelp}</p>
          <div className="h-eng-actions">
            <Button variant="primary" onClick={voice}>
              <Glyph name="headphones" />
              {text.choose}
            </Button>
          </div>
        </div>
      </section>
    );
  if (!current || !detail.data) return <Loading label={text.loading} />;
  const { alerts, gaps, race } = detail.data;
  const end = Math.max(1, ...alerts.map((alert) => alert.clockS ?? 0));
  const seen = filter
    ? alerts.filter((alert) => alert.family === filter)
    : alerts;
  const half = Math.ceil(seen.length / 2);
  // Una sesión de antes puede traer vueltas: entonces tienen su línea.
  const families = engineerFamilies.filter(
    (family) =>
      family !== "laps" || alerts.some((alert) => alert.family === family),
  );
  const rows = (list: EngineerAlert[]) =>
    list.map((alert, index) => (
      <div
        className="h-eng-alert"
        // biome-ignore lint/suspicious/noArrayIndexKey: lista fija, sin reordenar.
        key={index}
      >
        <time>{alert.clockS === null ? "" : mmss(alert.clockS)}</time>
        <strong>
          {alert.text}
          {alert.lap !== null && <small>{text.lap(alert.lap)}</small>}
        </strong>
        <span>{text.states[alert.sound]}</span>
      </div>
    ));
  return (
    <>
      <section className="h-eng-hero" aria-label={text.saidTab}>
        <div className="h-eng-race">
          <h2>{name(race)}</h2>
          {!!races.data && races.data.length > 1 && (
            <MenuButton
              label={text.otherRace}
              variant="ghost"
              items={races.data.map((item) => ({
                id: item.id,
                label: name(item),
                detail: when(item.startedMs),
                checked: item.id === race.id,
                onSelect: () => {
                  setChosen(item.id);
                  setFilter(undefined);
                },
              }))}
            >
              {text.otherRace}
            </MenuButton>
          )}
          <span>{when(race.startedMs)}</span>
        </div>
        <div className="h-eng-now">
          <p className="h-eng-big">{text.alerts(race.alerts)}</p>
          <p className="h-eng-cap">
            {[
              text.voiced(race.voiced),
              ...gaps.map((gap) => text.gap(mmss(gap.fromS), mmss(gap.toS))),
              race.incomplete && !gaps.length ? text.incomplete : "",
            ]
              .filter(Boolean)
              .join(" ")}
          </p>
          <div className="h-eng-actions">
            <Button variant="primary" onClick={voice}>
              <Glyph name="headphones" />
              {text.change}
            </Button>
          </div>
        </div>
        <fieldset className="h-eng-timeline">
          <legend className="v-sr-only">{text.timeline}</legend>
          {families.map((family) => {
            const own = alerts.filter((alert) => alert.family === family);
            return (
              <button
                key={family}
                type="button"
                aria-pressed={filter === family}
                data-dim={(!!filter && filter !== family) || undefined}
                onClick={() =>
                  setFilter(filter === family ? undefined : family)
                }
              >
                <b>{text.shortFamilies[family]}</b>
                <span aria-hidden="true">
                  {own.map(
                    (alert, index) =>
                      alert.clockS !== null && (
                        <i
                          // biome-ignore lint/suspicious/noArrayIndexKey: lista fija.
                          key={index}
                          style={{ left: `${(alert.clockS / end) * 100}%` }}
                        />
                      ),
                  )}
                </span>
                <em>{own.length}</em>
              </button>
            );
          })}
          <div className="h-eng-axis" aria-hidden="true">
            <span>{mmss(0)}</span>
            <span>{mmss(Math.round(end / 2))}</span>
            <span>{mmss(end)}</span>
          </div>
        </fieldset>
      </section>
      <Apartado
        title={filter ? text.families[filter][0] : text.inOrder}
        action={
          filter && (
            <Button variant="ghost" onClick={() => setFilter(undefined)}>
              {text.all}
            </Button>
          )
        }
      >
        {seen.length ? (
          <div className="h-eng-columns">
            <div>{rows(seen.slice(0, half))}</div>
            <div>{rows(seen.slice(half))}</div>
          </div>
        ) : (
          <Fila title={text.alerts(0)} />
        )}
      </Apartado>
    </>
  );
}
