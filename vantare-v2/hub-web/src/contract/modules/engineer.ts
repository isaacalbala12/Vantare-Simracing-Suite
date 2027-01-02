import {
  engineerChatters,
  engineerFamilies,
  engineerKeyStates,
  engineerLocales,
  engineerPreviewResults,
  engineerRaceKinds,
  engineerSounds,
} from "../generated/contract";
import { exact, integer, oneOf, record } from "../validation-common";

export { engineerMethods as methods } from "../generated/engineer";

const text = (value: unknown): value is string => typeof value === "string";
const bool = (value: unknown) => typeof value === "boolean";
const seconds = (value: unknown) => value === null || integer(value);

function prefs(value: unknown): boolean {
  return (
    record(value) &&
    exact(value, [
      "enabled",
      "locale",
      "volume",
      "radioEffect",
      "chatter",
      "muteKey",
      "spotter",
      "flags",
      "fuel",
      "pitstops",
      "laps",
    ]) &&
    ["enabled", "spotter", "flags", "fuel", "pitstops", "laps"].every((key) =>
      bool(value[key]),
    ) &&
    oneOf(value.locale, engineerLocales) &&
    oneOf(value.chatter, engineerChatters) &&
    integer(value.volume) &&
    value.volume <= 100 &&
    integer(value.radioEffect) &&
    value.radioEffect <= 100 &&
    text(value.muteKey)
  );
}

function view(value: unknown): boolean {
  return (
    record(value) &&
    exact(value, [
      "revision",
      "unreadable",
      "settings",
      "running",
      "starting",
      "muted",
      "keyState",
      "missingVoices",
      "phrases",
    ]) &&
    text(value.revision) &&
    bool(value.unreadable) &&
    prefs(value.settings) &&
    bool(value.running) &&
    bool(value.starting) &&
    bool(value.muted) &&
    oneOf(value.keyState, engineerKeyStates) &&
    Array.isArray(value.missingVoices) &&
    value.missingVoices.every((item) => oneOf(item, engineerLocales)) &&
    Array.isArray(value.phrases) &&
    value.phrases.every(
      (item) =>
        record(item) &&
        exact(item, ["family", "intent", "text"]) &&
        oneOf(item.family, engineerFamilies) &&
        text(item.intent) &&
        text(item.text),
    )
  );
}

function race(value: unknown): boolean {
  return (
    record(value) &&
    exact(value, [
      "id",
      "track",
      "kind",
      "startedMs",
      "alerts",
      "voiced",
      "incomplete",
    ]) &&
    text(value.id) &&
    text(value.track) &&
    oneOf(value.kind, engineerRaceKinds) &&
    Number.isSafeInteger(value.startedMs) &&
    integer(value.alerts) &&
    integer(value.voiced) &&
    bool(value.incomplete)
  );
}

function detail(value: unknown): boolean {
  return (
    record(value) &&
    exact(value, ["race", "alerts", "gaps"]) &&
    race(value.race) &&
    Array.isArray(value.alerts) &&
    value.alerts.every(
      (item) =>
        record(item) &&
        exact(item, ["clockS", "lap", "family", "text", "sound"]) &&
        seconds(item.clockS) &&
        seconds(item.lap) &&
        oneOf(item.family, engineerFamilies) &&
        text(item.text) &&
        oneOf(item.sound, engineerSounds),
    ) &&
    Array.isArray(value.gaps) &&
    value.gaps.every(
      (item) =>
        record(item) &&
        exact(item, ["fromS", "toS"]) &&
        integer(item.fromS) &&
        integer(item.toS),
    )
  );
}

function rejection(value: unknown): boolean {
  if (value === null) return true;
  if (!record(value)) return false;
  if (value.reason === "profile")
    return exact(value, ["reason", "name"]) && text(value.name);
  return (
    exact(value, ["reason"]) &&
    oneOf(value.reason, ["invalid", "windows"] as const)
  );
}

export function isRequest(value: Record<string, unknown>): boolean {
  switch (value.method) {
    case "engineer.save":
      return (
        exact(value, ["method", "settings", "baseRevision"]) &&
        prefs(value.settings) &&
        text(value.baseRevision)
      );
    case "engineer.preview":
      return exact(value, ["method", "intent"]) && text(value.intent);
    case "engineer.history.get":
      return exact(value, ["method", "id"]) && text(value.id);
    default:
      return exact(value, ["method"]);
  }
}
export function isReply(value: Record<string, unknown>): boolean {
  switch (value.method) {
    case "engineer.save":
      return (
        exact(value, ["method", "value", "rejected"]) &&
        view(value.value) &&
        rejection(value.rejected)
      );
    case "engineer.preview":
      return (
        exact(value, ["method", "result"]) &&
        oneOf(value.result, engineerPreviewResults)
      );
    case "engineer.history.list":
      return (
        exact(value, ["method", "races"]) &&
        Array.isArray(value.races) &&
        value.races.every(race)
      );
    case "engineer.history.get":
      return exact(value, ["method", "value"]) && detail(value.value);
    default:
      return exact(value, ["method", "value"]) && view(value.value);
  }
}
export function isError(value: Record<string, unknown>): boolean {
  return (
    value.kind === "engineerConflict" &&
    exact(value, ["kind", "current"]) &&
    view(value.current)
  );
}
export function isEvent(value: Record<string, unknown>): boolean {
  return (
    value.topic === "engineer" &&
    exact(value, ["topic", "value"]) &&
    view(value.value)
  );
}
