import type {
  CalendarAlerts,
  CalendarSchedule,
  CalendarSeries,
} from "../../../contract/generated/calendar";
import { Glyph } from "../../assets/icons/Glyph";
import { calendarText } from "../../i18n/calendar";
import { calendarHubText as text } from "../../i18n/calendarHub";
import { circuit, raceText } from "../../i18n/race";
import { alertAt, nextStart } from "../../screens/calendar/rows";
import { starts } from "../../screens/calendar/schedule";
import { clock } from "../calendarDate";
import { SearchInput, Segmented, Select } from "../Forms";
import { classNames, dayName, raceLength } from "./format";
import "./calendar.css";

export interface UpcomingFilters {
  only: string;
  tier: string;
  vehicle: string;
  query: string;
}
export const noFilters: UpcomingFilters = {
  only: "all",
  tier: "all",
  vehicle: "all",
  query: "",
};

const minute = 60_000;
const quarter = 15 * minute;
/** La línea de horas enseña hora y media desde el cuarto en curso. */
const span = 95 * minute;
/** Más juntas que esto, las horas se pisan a 1280. */
const gap = 13 * minute;

export function Upcoming({
  schedule,
  alerts,
  following,
  now,
  utc,
  limit,
  filters,
  onFilters,
  selected,
  canFollow,
  onFollow,
  onSelect,
}: {
  schedule: CalendarSchedule;
  alerts: CalendarAlerts;
  following: readonly string[];
  now: number;
  utc: boolean;
  limit: number;
  filters: UpcomingFilters;
  onFilters: (value: UpcomingFilters) => void;
  selected?: string;
  canFollow: boolean;
  onFollow: (id: string, followed: boolean) => void;
  onSelect: (id: string, at?: number) => void;
}) {
  const set = (patch: Partial<UpcomingFilters>) =>
    onFilters({ ...filters, ...patch });
  const from = Math.floor(now / quarter) * quarter;
  const x = (at: number) => 4 + ((at - from) / span) * 93;
  const ticks = Array.from({ length: 7 }, (_, i) => from + i * quarter).filter(
    (at) => at > now,
  );
  const query = filters.query.trim().toLowerCase();
  const included = (series: CalendarSeries) =>
    (filters.only === "all" || following.includes(series.id)) &&
    (filters.tier === "all" ||
      (filters.tier === "special"
        ? series.eventKind === "special"
        : series.eventKind !== "special" && series.tier === filters.tier)) &&
    (filters.vehicle === "all" ||
      classNames(series).includes(filters.vehicle)) &&
    `${series.name} ${series.track}`.toLowerCase().includes(query);
  const rows = schedule.series
    .filter(included)
    .map((series) => ({
      series,
      favorite: following.includes(series.id),
      next: nextStart(schedule, series, now, limit),
    }))
    .sort(
      (a, b) =>
        Number(b.favorite) - Number(a.favorite) ||
        (a.next ?? Infinity) - (b.next ?? Infinity) ||
        a.series.name.localeCompare(b.series.name, "es"),
    );
  const vehicles = [
    ...new Set(schedule.series.flatMap((series) => classNames(series))),
  ].sort();
  const tiers = [
    ...Object.entries(calendarText.tiers).map(([value, label]) => ({
      value,
      label,
    })),
    { value: "special", label: text.filters.special },
  ];
  return (
    <>
      <div className="v-cal-filters">
        <Segmented
          label={text.filters.label}
          value={filters.only}
          onChange={(only) => set({ only })}
          options={[
            { value: "all", label: text.filters.all },
            { value: "favorites", label: text.filters.favorites },
          ]}
        />
        <Select
          label={text.filters.tier}
          hideLabel
          value={filters.tier}
          onChange={(tier) => set({ tier })}
          options={[{ value: "all", label: text.filters.anyTier }, ...tiers]}
        />
        <Select
          label={calendarText.classFilter}
          hideLabel
          value={filters.vehicle}
          onChange={(vehicle) => set({ vehicle })}
          options={[
            { value: "all", label: text.filters.anyVehicle },
            ...vehicles.map((value) => ({ value, label: value })),
          ]}
        />
        <div className="v-cal-search">
          <SearchInput
            label={text.filters.search}
            clearLabel={text.filters.clear}
            value={filters.query}
            onChange={(value) => set({ query: value })}
          />
        </div>
      </div>
      <section className="h-panel v-cal-table">
        <div className="v-cal-row v-cal-row--head">
          <span />
          <span>{text.table.series}</span>
          <span>{text.table.next}</span>
          <span className="v-cal-line">
            {ticks.map((at) => (
              <time
                key={at}
                dateTime={new Date(at).toISOString()}
                style={{ left: `${x(at)}%` }}
              >
                {clock(at, utc)}
              </time>
            ))}
          </span>
        </div>
        <div className="v-cal-rows">
          {!rows.length && <p className="v-cal-note">{text.table.empty}</p>}
          {rows.map(({ series, favorite, next }) => {
            let last = -Infinity;
            const chips = starts(
              schedule,
              series,
              now + 1000,
              from + span,
              limit,
            ).flatMap((at) => {
              const alerted = alertAt(schedule, series, at, alerts, limit);
              if (x(at) > 96 || (!alerted && at - last < gap)) return [];
              last = at;
              return [{ at, alerted }];
            });
            const later = chips.length
              ? []
              : // La primera ya está en «Sale».
                starts(
                  schedule,
                  series,
                  now,
                  now + 8 * 24 * 60 * minute,
                  limit,
                ).slice(1, 3);
            return (
              <div
                className="v-cal-row"
                key={series.id}
                data-on={selected === series.id || undefined}
              >
                <button
                  type="button"
                  className="v-cal-star"
                  aria-label={calendarText.toggleFavorite(series.name)}
                  aria-pressed={favorite}
                  disabled={!canFollow}
                  onClick={() => onFollow(series.id, !favorite)}
                >
                  <Glyph name="star" size={16} />
                </button>
                <button
                  type="button"
                  className="v-cal-name"
                  data-calendar-series={series.id}
                  aria-current={selected === series.id || undefined}
                  onClick={() => onSelect(series.id)}
                >
                  <b>{series.name}</b>
                  <small>
                    {text.list([
                      circuit(series.track).name,
                      raceLength(series),
                    ])}
                  </small>
                </button>
                <span className="v-cal-when">
                  {next !== undefined && (
                    <>
                      <b>{clock(next, utc)}</b>
                      <small>
                        {next - now > 24 * 60 * minute
                          ? dayName(next, now, utc)
                          : raceText.within(next - now)}
                      </small>
                    </>
                  )}
                </span>
                <span className="v-cal-line">
                  {chips.map(({ at, alerted }) => (
                    <button
                      type="button"
                      key={at}
                      className="v-cal-hour"
                      data-alert={alerted || undefined}
                      style={{ left: `${x(at)}%` }}
                      aria-label={`${text.table.at(series.name, clock(at, utc))}${alerted ? `, ${text.table.alerted}` : ""}`}
                      onClick={() => onSelect(series.id, at)}
                    >
                      {clock(at, utc)}
                    </button>
                  ))}
                  {!!later.length && (
                    <button
                      type="button"
                      className="v-cal-later"
                      onClick={() => onSelect(series.id, later[0])}
                    >
                      {text.table.later(
                        later
                          .map(
                            (at) =>
                              `${dayName(at, now, utc)} ${clock(at, utc)}`,
                          )
                          .join(" y "),
                      )}
                    </button>
                  )}
                </span>
              </div>
            );
          })}
        </div>
      </section>
    </>
  );
}
