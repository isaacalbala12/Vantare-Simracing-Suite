import { expect, it } from "vitest";
import { calendarReference } from "../src/mock/calendar-reference";
import { eventDays, raceDay } from "../src/renderer/screens/calendar/events";

it("keeps post-midnight starts in the previous racing night and compresses only mixed days", () => {
  const schedule = calendarReference().official;
  if (!schedule) throw new Error("missing publication");
  const series = {
    ...schedule.series[0],
    eventKind: "weekly",
    recurrence: {
      kind: "weekly-slots",
      intervalMinutes: 0,
      days: ["Thu"],
      timesUTC: ["00:00", "02:00", "20:00", "22:00"],
    },
  };
  const groups = eventDays(
    schedule,
    series,
    Date.parse("2026-10-08T21:00:00Z"),
    true,
    1000,
  );
  expect(
    groups.map((group) => [group.day, group.hidden, group.slots.length]),
  ).toEqual([
    [Date.parse("2026-10-07T00:00:00Z"), 0, 2],
    [Date.parse("2026-10-08T00:00:00Z"), 1, 1],
  ]);
  expect(raceDay(Date.parse("2026-10-08T03:00:00Z"), true)).toBe(
    Date.parse("2026-10-08T00:00:00Z"),
  );
});
