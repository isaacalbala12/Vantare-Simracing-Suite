import { type Ref, useEffect, useId, useState } from "react";
import type {
  CalendarAlerts,
  CalendarSchedule,
  CalendarSeries,
} from "../../contract/generated/calendar";
import { calendarLaunchLeadMs } from "../../contract/generated/calendar";
import { Icon } from "../assets/icons/Icon";
import { calendarText as text } from "../i18n/calendar";
import { calendarLaunchText } from "../i18n/calendarLaunch";
import {
  alertAt,
  board,
  nextRace,
  raceMinutes,
} from "../screens/calendar/rows";
import { Button, IconButton } from "./Button";
import { CalendarFilters } from "./CalendarFilters";
import { civilDay, clock, datePart } from "./calendarDate";
import { zoneLabel } from "./calendarZone";
import { SearchInput, Select } from "./Forms";
import "./calendar-live.css";

function classLabel(value: string) {
  return (value.includes("McLaren") ? "LMGT3" : value).replace(" Class", "");
}
function Tier({ series }: { series: CalendarSeries }) {
  return (
    <span
      className="v-calendar-tier"
      data-tier={
        series.eventKind === "special" || series.tier === "weekly"
          ? "event"
          : series.tier
      }
    >
      {series.eventKind === "special"
        ? text.specialty
        : (text.tiers[series.tier as keyof typeof text.tiers] ?? series.tier)}
    </span>
  );
}
function countdown(at: number, now: number) {
  const seconds = Math.max(0, Math.floor((at - now) / 1000));
  const hours = Math.floor(seconds / 3600),
    minutes = Math.floor(seconds / 60) % 60;
  return `${hours ? `${hours}:${String(minutes).padStart(2, "0")}` : minutes}:${String(seconds % 60).padStart(2, "0")}`;
}
export interface CalendarLiveFilters {
  searchOpen: boolean;
  query: string;
  tier: string;
  only: string;
  vehicle: string;
}
export function CalendarLiveView({
  schedule,
  alerts,
  following,
  shown,
  utc,
  now,
  limit,
  profile,
  canLaunch = true,
  canFollow = true,
  initialFilters,
  onFiltersChange,
  onFollow,
  onSerie,
  onDetail,
  onLaunch,
  onArm,
  launchButtonRef,
  armBusy = false,
  armDisabledReason,
}: {
  schedule: CalendarSchedule;
  alerts: CalendarAlerts;
  following: string[];
  /** La próxima que ya enseñan el menú e Inicio. */
  shown?: { series: CalendarSeries; at: number };
  utc: boolean;
  now: number;
  limit: number;
  profile?: string;
  canLaunch?: boolean;
  canFollow?: boolean;
  initialFilters?: CalendarLiveFilters;
  onFiltersChange?: (filters: CalendarLiveFilters) => void;
  onFollow: (id: string, on: boolean) => void;
  onSerie?: (id: string) => void;
  onDetail?: (id: string, at?: number) => void;
  onLaunch: () => void;
  onArm?: (seriesId: string, startAt: number) => void;
  launchButtonRef?: Ref<HTMLButtonElement>;
  armBusy?: boolean;
  armDisabledReason?: string;
}) {
  const launchPendingId = useId();
  const [searchOpen, setSearchOpen] = useState(
    initialFilters?.searchOpen ?? false,
  );
  const [query, setQuery] = useState(initialFilters?.query ?? ""),
    [tier, setTier] = useState(initialFilters?.tier ?? "all"),
    [only, setOnly] = useState(initialFilters?.only ?? "all"),
    [vehicle, setVehicle] = useState(initialFilters?.vehicle ?? "all");
  useEffect(() => {
    onFiltersChange?.({ searchOpen, query, tier, only, vehicle });
  }, [searchOpen, query, tier, only, vehicle, onFiltersChange]);
  const hero = nextRace(schedule, now, following, limit, shown),
    rows = board(schedule, now, following, limit);
  const classes = [
    ...new Set(
      schedule.series.flatMap((s) =>
        s.classes.length ? s.classes.map((c) => c.name) : [s.vehicleClass],
      ),
    ),
  ].sort();
  const included = (s: CalendarSeries) =>
    (tier === "all" || s.tier === tier) &&
    (vehicle === "all" ||
      s.vehicleClass === vehicle ||
      s.classes.some((c) => c.name === vehicle)) &&
    `${s.name} ${s.track}`.toLowerCase().includes(query.trim().toLowerCase());
  const favorites = rows.favorites.filter((r) => included(r.series)),
    rest = only === "all" ? rows.rest.filter((r) => included(r.series)) : [];
  const renderRow = (row: ReturnType<typeof board>["rest"][number]) => {
    const s = row.series,
      hasAlert =
        row.next !== undefined && alertAt(schedule, s, row.next, alerts, limit);
    const band = alerts.bands.find((value) => value.seriesId === s.id);
    const day = new Date(now);
    const midnight = utc
      ? new Date(
          day.getUTCFullYear(),
          day.getUTCMonth(),
          day.getUTCDate(),
        ).getTime()
      : new Date(day.getFullYear(), day.getMonth(), day.getDate()).getTime();
    const lineFrom = now - 10 * 60_000,
      lineUntil = now + 90 * 60_000;
    const bandFrom = band
      ? Math.max(lineFrom, midnight + band.from * 60_000)
      : 0;
    const bandUntil = band
      ? Math.min(lineUntil, midnight + band.to * 60_000)
      : 0;
    const visibleStarts = row.starts.filter(
      (at) =>
        at - (now - 10 * 60_000) > 5.5 * 60_000 &&
        now + 90 * 60_000 - at > 5.5 * 60_000,
    );
    const future = visibleStarts.some((at) => at >= now);
    const nextDay =
      row.next === undefined
        ? ""
        : civilDay(row.next, 0, utc) === civilDay(now, 0, utc)
          ? text.today
          : civilDay(row.next, 0, utc) === civilDay(now, 1, utc)
            ? text.tomorrow
            : `${datePart(row.next, "weekday", utc)} ${datePart(row.next, "day", utc)}`;
    const tag =
      s.eventKind === "special"
        ? text.weekendSlots
        : s.eventKind === "weekly"
          ? text.weekdaySlots
          : "";
    return (
      <div
        className="v-calendar-live-row"
        data-favorite={row.favorite || undefined}
        key={s.id}
      >
        <Button
          variant="ghost"
          className="v-calendar-star"
          aria-label={text.toggleFavorite(s.name)}
          disabled={!canFollow}
          onClick={() => onFollow(s.id, !row.favorite)}
        >
          <Icon name={row.favorite ? "star" : "star-line"} />
        </Button>
        <button
          type="button"
          className="v-calendar-live-series"
          disabled={!onSerie}
          data-calendar-series={s.id}
          onClick={() => onSerie?.(s.id)}
        >
          <strong>{s.name}</strong>
          <span>
            <Tier series={s} />
            <span
              className="v-calendar-series-caption"
              title={`${s.track}${text.separator}${text.minutes(raceMinutes(s))}`}
            >
              {s.track.replace(/\s*\(([^)]+)\)/gu, " $1")}
              {text.separator}
              {text.minutes(raceMinutes(s))}
            </span>
          </span>
        </button>
        <div className="v-calendar-live-classes">
          {s.classes.length > 2 ? (
            <span className="v-calendar-multi-class">
              {s.classes.slice(0, 3).map((item) => (
                <i
                  key={item.name}
                  data-class={classLabel(item.name).toLowerCase()}
                />
              ))}
              {s.classes.length} {text.classes.toLowerCase()}
            </span>
          ) : (
            (s.classes.length
              ? s.classes.map((c) => c.name)
              : [s.vehicleClass]
            ).map((c) => (
              <span key={c} data-class={classLabel(c).toLowerCase()}>
                {classLabel(c)}
              </span>
            ))
          )}
        </div>
        <div
          className="v-calendar-live-next"
          data-soon={
            (row.next !== undefined && row.next - now < 10 * 60_000) ||
            undefined
          }
        >
          <strong>{row.next === undefined ? "—" : clock(row.next, utc)}</strong>
          <small>
            {row.next === undefined
              ? ""
              : new Date(row.next).getDate() !== new Date(now).getDate()
                ? text.tomorrow
                : text.inMinutes(Math.ceil((row.next - now) / 60_000))}
          </small>
        </div>
        <div className="v-calendar-live-line">
          {Array.from({ length: 7 }, (_, i) => {
            const at =
              Math.ceil(lineFrom / (15 * 60_000)) * 15 * 60_000 +
              i * 15 * 60_000;
            return (
              <i
                key={at}
                className="v-calendar-grid-line"
                data-hour={
                  (utc
                    ? new Date(at).getUTCMinutes()
                    : new Date(at).getMinutes()) === 0 || undefined
                }
                aria-hidden="true"
                style={{
                  left: `${(100 * (at - lineFrom)) / (lineUntil - lineFrom)}%`,
                }}
              />
            );
          })}
          {band && bandUntil > bandFrom && (
            <i
              className="v-calendar-time-band"
              aria-hidden="true"
              style={{
                left: `${(100 * (bandFrom - lineFrom)) / (lineUntil - lineFrom)}%`,
                width: `${(100 * (bandUntil - bandFrom)) / (lineUntil - lineFrom)}%`,
              }}
            />
          )}
          <i className="v-calendar-now" />
          {visibleStarts.map((at) => {
            const marked = alerts.bands.some((band) => band.seriesId === s.id)
              ? (row.next === at && alertAt(schedule, s, at, alerts, limit)) ||
                alerts.slots.some(
                  (slot) => slot.seriesId === s.id && slot.at * 1000 === at,
                )
              : alertAt(schedule, s, at, alerts, limit);
            return (
              <button
                type="button"
                key={at}
                className="v-calendar-time"
                data-next={row.next === at || undefined}
                data-gone={at < now || undefined}
                data-alert={marked || undefined}
                style={{
                  left: `${(100 * (at - (now - 10 * 60_000))) / (100 * 60_000)}%`,
                }}
                disabled={!onDetail}
                onClick={() => onDetail?.(s.id, at)}
              >
                {marked && <Icon name="bell-fill" />}
                {clock(at, utc)}
              </button>
            );
          })}
          {!future && row.next !== undefined && (
            <button
              type="button"
              className="v-calendar-event-range"
              disabled={!onDetail}
              onClick={() => onDetail?.(s.id)}
            >
              {nextDay} {clock(row.next, utc)}
              {tag && (
                <>
                  {text.separator}
                  {tag}
                </>
              )}
              <Icon name="down" />
            </button>
          )}
          {hasAlert && <span className="v-sr-only">{text.alerts}</span>}
        </div>
      </div>
    );
  };
  return (
    <div className="v-calendar-live">
      {hero ? (
        <section className="v-calendar-hero">
          <div className="v-calendar-hero-copy">
            <div className="v-calendar-eyebrow">
              {text.yourNext}
              <Tier series={hero.series} />
              {alertAt(schedule, hero.series, hero.at, alerts, limit) && (
                <span className="v-calendar-alert-chip">
                  {text.alertAt(clock(hero.at - alerts.leadMin * 60_000, utc))}
                  <Icon name="bell-fill" />
                </span>
              )}
            </div>
            <h2 title={hero.series.name}>{hero.series.name}</h2>
            <p className="v-calendar-hero-meta">
              <strong>{hero.series.track.split(" (")[0]}</strong>
              <span className="v-calendar-license">
                {hero.series.track.split(" (")[1]?.replace(/\)$/u, "") ?? ""}
              </span>
              <span
                className="v-calendar-hero-class"
                data-class={hero.series.vehicleClass
                  .replace(" Class", "")
                  .toLowerCase()}
              >
                {classLabel(hero.series.vehicleClass)}
              </span>
              <span className="v-calendar-hero-duration">
                {text.raceDuration(raceMinutes(hero.series))}
              </span>
            </p>
            <div className="v-calendar-after">
              {text.after}
              {hero.after.slice(0, 3).map((r) => (
                <span key={`${r.series.id}:${r.time}`}>
                  {r.time === hero.at && <Icon name="star" />}
                  {clock(r.time, utc)}
                  {r.series.id !== hero.series.id && ` ${r.series.name}`}
                </span>
              ))}
            </div>
          </div>
          <div className="v-calendar-hero-time">
            <small>{text.leavesToday(clock(hero.at, utc))}</small>
            <strong>{countdown(hero.at, now)}</strong>
            <p>
              {text.raceAt} <b>{clock(hero.raceAt, utc)}</b>
              {text.separator}
              {utc ? text.utc : zoneLabel(hero.at, true)}
            </p>
          </div>
          <div className="v-calendar-hero-actions">
            <Button
              variant="primary"
              onClick={onLaunch}
              disabled={!profile || !canLaunch}
            >
              <Icon name="play" />
              {profile
                ? text.launch(
                    Array.from(profile).slice(0, 18).join("") +
                      (Array.from(profile).length > 18 ? "…" : ""),
                  )
                : text.launchDefault}
              <kbd>{text.launchShortcut}</kbd>
            </Button>
            <div>
              <Button
                disabled={!onDetail}
                onClick={() => onDetail?.(hero.series.id, hero.at)}
              >
                <Icon name="info" />
                {text.detail}
              </Button>
              <Button
                className="v-calendar-launch-pending"
                ref={launchButtonRef}
                focusableWhenDisabled
                aria-describedby={launchPendingId}
                title={armDisabledReason ?? calendarLaunchText.onlyOpen}
                disabled={
                  !onArm ||
                  !!armDisabledReason ||
                  hero.at - calendarLaunchLeadMs < now
                }
                aria-disabled={
                  armBusy ||
                  !onArm ||
                  !!armDisabledReason ||
                  hero.at - calendarLaunchLeadMs < now
                }
                onClick={() => {
                  if (
                    !armBusy &&
                    !armDisabledReason &&
                    hero.at - calendarLaunchLeadMs >= now
                  )
                    onArm?.(hero.series.id, hero.at);
                }}
              >
                <Icon name="clock" />
                {text.launchAt(clock(hero.at - calendarLaunchLeadMs, utc))}
              </Button>
              <span className="v-sr-only" id={launchPendingId}>
                {armDisabledReason ?? calendarLaunchText.onlyOpen}
              </span>
            </div>
          </div>
        </section>
      ) : (
        <section className="v-calendar-no-favorites">
          <Icon name="star-line" />
          <h2>{text.noFavorites}</h2>
          <p>{text.favoritesHelp}</p>
          <div>
            {["beginner", "intermediate", "advanced"]
              .map((t) => schedule.series.find((s) => s.tier === t))
              .filter((s): s is CalendarSeries => !!s)
              .map((s) => (
                <Button
                  key={s.id}
                  disabled={!canFollow}
                  onClick={() => onFollow(s.id, true)}
                >
                  <Tier series={s} />
                  {s.name}
                  {text.separator}
                  {text.favorite}
                </Button>
              ))}
          </div>
        </section>
      )}
      <section className="v-calendar-live-board">
        <div className="v-calendar-live-tools">
          <div className="v-calendar-board-caption">
            <strong>{text.departures}</strong>
            <span>
              {text.slotsNext90}
              {text.separator}
              {utc ? text.utc : zoneLabel(now, true)}
            </span>
          </div>
          <CalendarFilters
            only={only}
            tier={tier}
            total={schedule.series.length}
            following={following.length}
            onOnly={setOnly}
            onTier={setTier}
          />
          <Select
            label={text.classFilter}
            value={vehicle}
            onChange={setVehicle}
            hideLabel
            options={[
              { value: "all", label: text.class },
              ...classes.map((c) => ({ value: c, label: c })),
            ]}
          />
          <IconButton
            label={text.search}
            className="v-calendar-search-toggle"
            variant="ghost"
            onClick={() => setSearchOpen(!searchOpen)}
          >
            <Icon name="search" />
          </IconButton>
          {(searchOpen || query) && (
            <SearchInput
              label={text.search}
              clearLabel={text.clearSearch}
              value={query}
              onChange={setQuery}
            />
          )}
        </div>
        <div className="v-calendar-live-head">
          <span />
          {[text.series, text.classes, text.next].map((label) => (
            <span key={label}>{label}</span>
          ))}
          <span className="v-calendar-timeline-axis">
            {Array.from({ length: 7 }, (_, i) => {
              const at =
                Math.ceil((now - 10 * 60_000) / (15 * 60_000)) * 15 * 60_000 +
                i * 15 * 60_000;
              return (
                <time
                  key={at}
                  dateTime={new Date(at).toISOString()}
                  style={{
                    left: `${(100 * (at - (now - 10 * 60_000))) / (100 * 60_000)}%`,
                  }}
                >
                  {clock(at, utc)}
                </time>
              );
            })}
          </span>
        </div>
        <div className="v-calendar-live-body">
          {!!favorites.length && (
            <>
              <div className="v-calendar-group">
                {text.yourFavorites}
                <span>{text.nearestFirst}</span>
              </div>
              {favorites.map(renderRow)}
            </>
          )}
          {!!rest.length && (
            <>
              <div className="v-calendar-group">
                {text.remaining}
                <span>{text.tierOrder}</span>
              </div>
              {rest.map(renderRow)}
            </>
          )}
          {!favorites.length && !rest.length && <p>{text.noResults}</p>}
        </div>
      </section>
    </div>
  );
}
