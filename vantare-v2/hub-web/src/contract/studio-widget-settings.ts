import type { WidgetSettings } from "./generated/studio";
import {
  studioAdditionalOptions as a,
  studioWidgetOptions as o,
  studioWidgetKeys,
} from "./generated/studio";
import { integer, oneOf, record } from "./validation-common";

type Check = (value: unknown) => boolean;
const bool: Check = (v) => typeof v === "boolean";
const text: Check = (v) => typeof v === "string";
const number: Check = (v) => typeof v === "number" && Number.isFinite(v);
const nullable =
  (check: Check): Check =>
  (v) =>
    v === null || check(v);
const list =
  (check: Check, max?: number, unique = false): Check =>
  (v) =>
    Array.isArray(v) &&
    (max === undefined || v.length <= max) &&
    v.every(check) &&
    (!unique || new Set(v).size === v.length);
const choices =
  (values: readonly string[]): Check =>
  (v) =>
    oneOf(v, values);
const range =
  (min: number, max: number): Check =>
  (v) =>
    integer(v) && v >= min && v <= max;
function object(
  v: unknown,
  required: Record<string, Check>,
  optional: Record<string, Check> = {},
): boolean {
  return (
    record(v) &&
    Object.keys(v).every(
      (k) => Object.hasOwn(required, k) || Object.hasOwn(optional, k),
    ) &&
    Object.entries(required).every(
      ([k, check]) => Object.hasOwn(v, k) && check(v[k]),
    ) &&
    Object.entries(optional).every(
      ([k, check]) => !Object.hasOwn(v, k) || check(v[k]),
    )
  );
}
const columnRead: Check = (v) =>
  settingObject(v, "column", {
    id: text,
    metricId: text,
    enabled: bool,
    widthPreset: text,
    format: (f) =>
      settingObject(f, "columnFormat", {
        mode: text,
        maxChars: nullable(
          (v) => typeof v === "number" && Number.isInteger(v) && v >= 0,
        ),
        display: nullable(text),
        decimals: nullable(integer),
      }),
    style: (s) => settingObject(s, "columnStyle", { align: nullable(text) }),
  });
const base = {
  kind: text,
  designSystem: choices(o.looks),
  style: choices(o.tones),
  accent: choices(o.accents),
};
function settingObject(
  value: unknown,
  kind: unknown,
  required: Record<string, Check>,
  optional: Record<string, Check> = {},
): boolean {
  const schema = studioWidgetKeys[kind as keyof typeof studioWidgetKeys];
  if (!schema || !record(value)) return false;
  const checks = { ...required, ...optional };
  return (
    schema.required.every((key) => Object.hasOwn(value, key)) &&
    Object.keys(value).every(
      (key) =>
        (schema.all as readonly string[]).includes(key) &&
        checks[key]?.(value[key]),
    )
  );
}
// Read values have already been normalized by the native host. Validate their
// shape here without rejecting legacy settings for pre-normalization ranges;
// renderer writes use the stricter ranges in isWidgetSettingsPatch below.
export function isWidgetSettings(
  value: unknown,
  kind: unknown,
): value is WidgetSettings | null {
  if (!record(value))
    return value === null && !Object.hasOwn(studioWidgetKeys, String(kind));
  if (value.kind !== kind) return false;
  const common = { ...base, contentVersion: integer };
  const brand = { brandVisible: bool };
  switch (kind) {
    case "standings":
      return settingObject(
        value,
        kind,
        {
          ...common,
          rowCount: integer,
          columns: nullable(list(columnRead)),
          classScope: text,
          classificationMode: text,
          playerWindow: bool,
          windowAround: integer,
          showSessionHeader: bool,
          templateId: text,
          headerFirst: text,
          headerSecond: text,
          showSessionFooter: bool,
          footerFirst: text,
          footerSecond: text,
          showBrand: bool,
        },
        {
          ...brand,
          practiceColumns: list(columnRead),
          qualifyingColumns: list(columnRead),
          footerSlots: list(text),
        },
      );
    case "relative":
      return settingObject(
        value,
        kind,
        {
          ...common,
          columns: nullable(list(columnRead)),
          rangeAhead: integer,
          rangeBehind: integer,
          classScope: text,
          includePlayer: bool,
          rowHeightMode: text,
          footerSlots: list(text),
        },
        brand,
      );
    case "delta":
      return settingObject(
        value,
        kind,
        {
          ...common,
          size: text,
          reference: text,
          showBar: bool,
          showSectors: bool,
          templateId: text,
        },
        { ...brand, transparentBackground: bool },
      );
    case "pedals":
      return settingObject(
        value,
        kind,
        {
          ...base,
          transparentBackground: bool,
          showBrakePeak: bool,
          gap: number,
        },
        brand,
      );
    case "fuel-strategy":
      return settingObject(
        value,
        kind,
        {
          ...common,
          size: text,
          historyRows: integer,
          showProjection: bool,
          source: text,
          units: text,
        },
        brand,
      );
    case "broadcast-tower":
      return settingObject(value, kind, {
        kind: text,
        driverCarousel: bool,
        rowCount: integer,
        showWeather: bool,
        showSof: bool,
      });
    case "car-damage-numbers":
      return settingObject(value, kind, {
        kind: text,
        showTyres: bool,
        format: text,
      });
    case "car-damage-visual":
      return settingObject(value, kind, {
        kind: text,
        showAero: bool,
        view: text,
        toggleKey: text,
        showPercent: bool,
        popupOnHit: bool,
      });
    case "delta-trace":
      return settingObject(value, kind, {
        kind: text,
        reference: text,
        windowSeconds: number,
        showSectors: bool,
        showTrackMap: bool,
      });
    case "fastest-lap":
      return settingObject(value, kind, {
        kind: text,
        showPersonal: bool,
        showClass: bool,
        durationSeconds: integer,
        showDriver: bool,
      });
    case "head-to-head":
      return settingObject(value, kind, {
        kind: text,
        target: text,
        showSectors: bool,
      });
    case "input-telemetry":
      return settingObject(value, kind, {
        kind: text,
        historySeconds: integer,
        showClutch: bool,
      });
    case "track-map":
      return settingObject(value, kind, {
        kind: text,
        showTrackLabel: bool,
        transparent: bool,
      });
    case "multiclass-relative":
      return settingObject(value, kind, {
        kind: text,
        rowCount: integer,
        classMode: text,
        showClassDivider: bool,
      });
    case "pedals-telemetry":
      return settingObject(value, kind, {
        kind: text,
        steeringWheel: text,
        showClutch: bool,
        showPosition: bool,
      });
    case "radar":
      return settingObject(value, kind, { kind: text, showPhrases: bool });
    case "racing-flags":
      return settingObject(value, kind, {
        kind: text,
        contentVersion: integer,
        textColor: text,
        showSectorFlags: bool,
        hideWhenGreen: bool,
      });
    case "track-weather":
      return settingObject(value, kind, {
        kind: text,
        vertical: bool,
        showAmbient: bool,
        showTrack: bool,
        showRain: bool,
        showWind: bool,
      });
    case "session-alerts":
      return settingObject(value, kind, {
        kind: text,
        session: bool,
        calendar: bool,
        finished: bool,
        starts: bool,
        sound: bool,
        soundZero: bool,
        mini: bool,
        miniSession: bool,
        miniFinal: bool,
        miniCalendar: bool,
        miniStart: bool,
        durationSeconds: integer,
        volume: integer,
        miniLimit: integer,
        thresholds: list(integer),
        miniSize: text,
        companionFor: nullable(text),
        style: text,
      });
    default:
      return false;
  }
}
const columnPatch: Check = (v) =>
  object(
    v,
    { metric: choices(o.columns.metrics) },
    {
      enabled: bool,
      widthPreset: choices(o.columns.widths),
      format: (f) =>
        object(
          f,
          {},
          {
            mode: nullable(choices(o.columns.names)),
            display: nullable(choices(o.columns.timeDisplays)),
            decimals: nullable(range(0, o.columns.decimalsMax)),
            maxChars: nullable(range(0, o.columns.maxChars)),
          },
        ),
      style: (s) =>
        object(s, {}, { align: nullable(choices(o.columns.aligns)) }),
    },
  );
function columns(value: unknown, kind: "standings" | "relative"): boolean {
  if (value === null) return true;
  if (
    !list(
      columnPatch,
      kind === "standings" ? o.standings.columnsMax : undefined,
    )(value) ||
    !Array.isArray(value)
  )
    return false;
  const ids = value.map((v: Record<string, unknown>) => v.metric);
  return (
    new Set(ids).size === ids.length &&
    ids.every(
      (id) => oneOf(id, o.columns.legacy) || oneOf(id, o[kind].columns),
    ) &&
    value.every((entry: Record<string, unknown>) => {
      const f = entry.format as Record<string, unknown> | undefined;
      return (
        !f ||
        !("display" in f || "decimals" in f) ||
        (kind === "standings" &&
          ["lastLap", "bestLap"].includes(String(entry.metric)))
      );
    })
  );
}
export function isWidgetSettingsPatch(value: unknown): boolean {
  if (!record(value)) return false;
  if (
    Object.hasOwn(value, "tablePreset") &&
    (Object.keys(value).length !== 2 ||
      (value.kind !== "standings" && value.kind !== "relative"))
  )
    return false;
  const common = {
    designSystem: choices(o.looks),
    style: choices(o.tones),
    accent: choices(o.accents),
  };
  const footer = list(choices(o.footerKeys), o.footerMax, true);
  switch (value.kind) {
    case "standings":
      return object(
        value,
        { kind: choices(["standings"]) },
        {
          ...common,
          tablePreset: choices(o.tableSizes),
          rowCount: range(o.standings.rowsMin, o.standings.rowsMax),
          columns: (v) => columns(v, "standings"),
          practiceColumns: (v) => columns(v, "standings"),
          qualifyingColumns: (v) => columns(v, "standings"),
          classScope: choices(o.standings.scopes),
          classificationMode: choices(o.standings.classifications),
          playerWindow: bool,
          windowAround: (v) =>
            integer(v) &&
            (o.standings.windowAround as readonly number[]).includes(v),
          showSessionHeader: bool,
          templateId: choices(o.standings.templates),
          showSessionFooter: bool,
          footerFirst: choices(o.standings.footerMetrics),
          footerSecond: choices(o.standings.footerMetrics),
          footerSlots: nullable(footer),
        },
      );
    case "relative":
      return object(
        value,
        { kind: choices(["relative"]) },
        {
          ...common,
          tablePreset: choices(o.tableSizes),
          columns: (v) => columns(v, "relative"),
          rangeAhead: range(o.relative.rangeMin, o.relative.rangeMax),
          rangeBehind: range(o.relative.rangeMin, o.relative.rangeMax),
          classScope: choices(o.relative.scopes),
          footerSlots: footer,
        },
      );
    case "delta":
      return object(
        value,
        { kind: choices(["delta"]) },
        {
          ...common,
          size: choices(o.delta.sizes),
          reference: choices(o.delta.references),
          templateId: choices(o.delta.templates),
          transparentBackground: bool,
          showBar: bool,
          showSectors: bool,
        },
      );
    case "pedals":
      return object(
        value,
        { kind: choices(["pedals"]) },
        {
          ...common,
          gap: (v) =>
            number(v) &&
            Number(v) >= o.pedals.gapMin &&
            Number(v) <= o.pedals.gapMax,
          transparentBackground: bool,
          showBrakePeak: bool,
        },
      );
    case "fuel-strategy":
      return object(
        value,
        { kind: choices(["fuel-strategy"]) },
        {
          ...common,
          size: choices(o.tableSizes),
          historyRows: range(o.fuel.historyMin, o.fuel.historyMax),
          showProjection: bool,
        },
      );
    case "broadcast-tower":
      return object(
        value,
        { kind: choices(["broadcast-tower"]) },
        {
          rowCount: range(a.broadcastTower.rowsMin, a.broadcastTower.rowsMax),
          driverCarousel: bool,
          showWeather: bool,
        },
      );
    case "car-damage-numbers":
      return object(
        value,
        { kind: choices(["car-damage-numbers"]) },
        {
          showTyres: bool,
        },
      );
    case "car-damage-visual":
      return object(
        value,
        { kind: choices(["car-damage-visual"]) },
        {
          view: choices(a.damage.views),
          toggleKey: choices(a.damage.toggleKeys),
          showAero: bool,
          popupOnHit: bool,
        },
      );
    case "delta-trace":
      return object(
        value,
        { kind: choices(["delta-trace"]) },
        {
          reference: choices(a.deltaTrace.references),
          windowSeconds: range(
            a.deltaTrace.secondsMin,
            a.deltaTrace.secondsMax,
          ),
        },
      );
    case "fastest-lap":
      return object(
        value,
        { kind: choices(["fastest-lap"]) },
        {
          showPersonal: bool,
          showClass: bool,
          showDriver: bool,
          durationSeconds: range(
            a.fastestLap.secondsMin,
            a.fastestLap.secondsMax,
          ),
        },
      );
    case "head-to-head":
      return object(
        value,
        { kind: choices(["head-to-head"]) },
        {
          target: choices(a.headToHead.targets),
        },
      );
    case "input-telemetry":
      return object(
        value,
        { kind: choices(["input-telemetry"]) },
        {
          historySeconds: range(
            a.inputTelemetry.secondsMin,
            a.inputTelemetry.secondsMax,
          ),
          showClutch: bool,
        },
      );
    case "track-map":
      return object(
        value,
        { kind: choices(["track-map"]) },
        {
          transparent: bool,
        },
      );
    case "multiclass-relative":
      return object(
        value,
        { kind: choices(["multiclass-relative"]) },
        {
          rowCount: (v) =>
            integer(v) &&
            (a.multiclassRelative.rows as readonly number[]).includes(v),
          classMode: choices(a.multiclassRelative.classModes),
          showClassDivider: bool,
        },
      );
    case "pedals-telemetry":
      return object(
        value,
        { kind: choices(["pedals-telemetry"]) },
        {
          showClutch: bool,
          steeringWheel: choices(a.pedalsTelemetry.wheels),
        },
      );
    case "radar":
      return object(
        value,
        { kind: choices(["radar"]) },
        {
          showPhrases: bool,
        },
      );
    case "racing-flags":
      return object(
        value,
        { kind: choices(["racing-flags"]) },
        {
          showSectorFlags: bool,
          hideWhenGreen: bool,
          textColor: (v) =>
            typeof v === "string" &&
            v.length === a.racingFlags.colorLength &&
            new RegExp(a.racingFlags.colorPattern).test(v),
        },
      );
    case "track-weather":
      return object(
        value,
        { kind: choices(["track-weather"]) },
        {
          vertical: bool,
        },
      );
    case "session-alerts":
      return object(
        value,
        { kind: choices(["session-alerts"]) },
        {
          soundZero: bool,
          miniFinal: bool,
          session: bool,
          calendar: bool,
          finished: bool,
          starts: bool,
          sound: bool,
          mini: bool,
          miniSession: bool,
          miniCalendar: bool,
          miniStart: bool,
          durationSeconds: range(
            a.sessionAlerts.secondsMin,
            a.sessionAlerts.secondsMax,
          ),
          volume: (v) =>
            range(a.sessionAlerts.volumeMin, a.sessionAlerts.volumeMax)(v) &&
            Number(v) % a.sessionAlerts.volumeStep === 0,
          miniLimit: range(
            a.sessionAlerts.miniLimitMin,
            a.sessionAlerts.miniLimitMax,
          ),
          miniSize: choices(a.sessionAlerts.miniSizes),
          style: choices(a.sessionAlerts.styles),
          threshold: (v) =>
            object(v, {
              index: range(0, a.sessionAlerts.thresholdSlots - 1),
              minutes: range(
                a.sessionAlerts.thresholdMin,
                a.sessionAlerts.thresholdMax,
              ),
            }),
        },
      );
    default:
      return false;
  }
}
