import { homeText as t } from "../../i18n/home";
import { duration } from "../../i18n/race";
import { capital } from "../calendar/format";
import { civilDay, clock } from "../calendarDate";

export interface RaceClock {
  text: string;
  caption: string;
  /** Palabras («8 h 25 min», «Sábado»): más pequeñas que las cifras. */
  words: boolean;
  hot: boolean;
}
export function digits(seconds: number) {
  const s = Math.max(0, Math.ceil(seconds));
  return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, "0")}`;
}
/**
 * Lo grande: con días, el día; con horas, horas y minutos; en la última hora, el
 * reloj; pasada la hora de entrar, lo que queda para que arranque y hasta cuándo
 * se puede entrar.
 */
export function raceClock(
  at: number,
  raceAt: number,
  closesAt: number,
  now: number,
  utc: boolean,
): RaceClock {
  const left = (at - now) / 1000;
  if (left <= 0)
    return {
      text: digits((raceAt - now) / 1000),
      caption:
        now < closesAt ? t.clock.open(clock(closesAt, utc)) : t.clock.closed,
      words: false,
      hot: false,
    };
  if (left < 3600)
    return {
      text: digits(left),
      caption: t.clock.enter,
      words: false,
      hot: left < 60,
    };
  const minutes = Math.ceil(left / 60);
  if (minutes < 1440)
    return {
      text: duration(minutes),
      caption: t.clock.enter,
      words: true,
      hot: false,
    };
  return {
    text: dayWord(at, now, utc),
    caption: t.clock.left(
      Math.floor(minutes / 1440),
      Math.floor((minutes % 1440) / 60),
    ),
    words: true,
    hot: false,
  };
}
/** «Mañana» o «Sábado»; vacío si es hoy. */
export function dayWord(at: number, now: number, utc: boolean) {
  const day = civilDay(at, 0, utc);
  if (day === civilDay(now, 0, utc)) return "";
  if (day === civilDay(now, 1, utc)) return t.clock.tomorrow;
  return capital(
    new Intl.DateTimeFormat("es", {
      weekday: "long",
      ...(utc ? { timeZone: "UTC" } : {}),
    }).format(at),
  );
}
