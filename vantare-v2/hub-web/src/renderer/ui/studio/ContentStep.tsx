import { Tabs } from "@base-ui/react/tabs";
import { useId, useState } from "react";
import type {
  OverlayInstance,
  WidgetSettings,
  WidgetSettingsPatch,
} from "../../../contract/generated/studio";
import { studioWidgetOptions } from "../../../contract/generated/studio";
import { studioText as studio } from "../../i18n/studio";
import { studioCatalogText as catalog } from "../../i18n/studio-catalog";
import { studioContentText as text } from "../../i18n/studio-content.es";
import { useAppearance } from "../../screens/studio/appearance";
import {
  type ColumnSession,
  canEditColumns,
  canResetColumns,
  contentColumns,
  editColumn,
  requiredColumn,
  resetColumns,
  type TableSettings,
} from "../../screens/studio/content-columns";
import { Button } from "../Button";
import { Segmented, Select, Switch } from "../Forms";
import {
  AdditionalWidgetFields,
  hasAdditionalFields,
} from "./AdditionalWidgetFields";
import { ContentNumber, Group } from "./ContentControls";
import { SessionAlertFields } from "./SessionAlertFields";
import "./studio-content.css";
import { SlidingMark } from "../SlidingMark";

type Model = ReturnType<typeof useAppearance>;
const defaultNameMaxChars = 16; // GPUI sessions.rs uses this fallback for a missing limit.
export function ContentStep({ item }: { item: OverlayInstance }) {
  const model = useAppearance(item);
  const settings = item.settings;
  if (!model.readable || !settings)
    return <p>{studio.appearanceUnavailable}</p>;
  if (settings.kind === "standings" || settings.kind === "relative")
    return <TableContent key={item.id} settings={settings} model={model} />;
  if (settings.kind === "session-alerts")
    return (
      <SessionAlertFields id={item.id} settings={settings} model={model} />
    );
  if (hasAdditionalFields(settings.kind))
    return (
      <div className="v-studio-content">
        <AdditionalWidgetFields settings={settings} model={model} />
      </div>
    );
  const paidModel = {
    ...model,
    disabled: model.disabled || model.paidLocked,
  };
  const toggle = (
    label: string,
    checked: boolean,
    value: (checked: boolean) => WidgetSettingsPatch,
  ) => (
    <Switch
      label={label}
      checked={checked}
      disabled={model.disabled}
      pending={model.pending}
      onCheckedChange={(checked) => void model.patch(value(checked), label)}
    />
  );
  return (
    <div className="v-studio-content">
      {settings.kind === "delta" && settings.designSystem === "vantare" ? (
        <Group title={studio.content}>
          <Select
            label={text.reference}
            value={settings.reference}
            disabled={model.disabled}
            pending={model.pending}
            options={studioWidgetOptions.delta.references.map((value) => ({
              value,
              label: text.references[value],
            }))}
            onChange={(value) => {
              const reference = studioWidgetOptions.delta.references.find(
                (id) => id === value,
              );
              if (reference)
                void model.patch({ kind: "delta", reference }, text.reference);
            }}
          />
          <p>{text.referenceHelp}</p>
          {settings.size === "expanded" && (
            <Switch
              label={text.sectors}
              checked={settings.showSectors}
              disabled={model.disabled}
              pending={model.pending}
              onCheckedChange={(showSectors) =>
                void model.patch({ kind: "delta", showSectors }, text.sectors)
              }
            />
          )}
        </Group>
      ) : settings.kind === "pedals" ? (
        <Group title={studio.content}>
          <ContentNumber
            label={text.pedalGap}
            value={settings.gap}
            min={studioWidgetOptions.pedals.gapMin}
            max={studioWidgetOptions.pedals.gapMax}
            integer={false}
            normalize={Math.fround}
            model={model}
            onCommit={(value) =>
              void model.patch({ kind: "pedals", gap: value }, text.pedalGap)
            }
          />
          {settings.designSystem === "vantare" &&
            toggle(text.brakePeak, settings.showBrakePeak, (showBrakePeak) => ({
              kind: "pedals",
              showBrakePeak,
            }))}
        </Group>
      ) : settings.kind === "fuel-strategy" &&
        settings.designSystem === "eficiencia" ? (
        <Group title={studio.content}>
          {model.paidLocked && <p>{catalog.freePart}</p>}
          <ContentNumber
            label={text.historyRows}
            value={settings.historyRows}
            min={studioWidgetOptions.fuel.historyMin}
            max={studioWidgetOptions.fuel.historyMax}
            model={paidModel}
            onCommit={(historyRows) =>
              void model.patch(
                { kind: "fuel-strategy", historyRows },
                text.historyRows,
              )
            }
          />
          <Switch
            label={text.projection}
            checked={settings.showProjection}
            disabled={paidModel.disabled}
            pending={model.pending}
            onCheckedChange={(showProjection) =>
              void model.patch(
                { kind: "fuel-strategy", showProjection },
                text.projection,
              )
            }
          />
        </Group>
      ) : (
        <Group title={text.empty}>
          <p>{text.emptyHelp}</p>
        </Group>
      )}
    </div>
  );
}
const sessionNames: Record<ColumnSession, string> = {
  practice: studio.practiceShort,
  qualifying: studio.qualifyingShort,
  race: studio.raceShort,
};
function TableContent({
  settings,
  model,
}: {
  settings: TableSettings;
  model: Model;
}) {
  const [session, setSession] = useState<ColumnSession>("race");
  const [selection, setSelection] = useState("driverName");
  return (
    <div className="v-studio-content">
      {settings.kind === "standings" ? (
        <Tabs.Root
          className="v-studio-content-table"
          value={session}
          onValueChange={(value) => {
            if (
              value !== "race" &&
              value !== "practice" &&
              value !== "qualifying"
            )
              return;
            const columns = contentColumns(settings, value);
            if (!columns?.some((column) => column.metricId === selection))
              setSelection(columns?.[0]?.metricId ?? "driverName");
            setSession(value);
          }}
        >
          <h3>{text.sessions}</h3>
          <Tabs.List
            className="v-studio-content-sessions v-track"
            aria-label={text.sessions}
            activateOnFocus
          >
            {(Object.keys(sessionNames) as ColumnSession[]).map((session) => (
              <Tabs.Tab key={session} value={session}>
                {sessionNames[session]}
              </Tabs.Tab>
            ))}
            <SlidingMark />
          </Tabs.List>
          {(Object.keys(sessionNames) as ColumnSession[]).map((session) => (
            <Tabs.Panel key={session} value={session}>
              <ColumnSettings
                settings={settings}
                model={model}
                session={session}
                selection={selection}
                setSelection={setSelection}
              />
            </Tabs.Panel>
          ))}
        </Tabs.Root>
      ) : (
        <ColumnSettings
          settings={settings}
          model={model}
          session="race"
          selection={selection}
          setSelection={setSelection}
        />
      )}
      {settings.kind === "standings" && (
        <StandingsContent settings={settings} model={model} />
      )}
      {settings.kind === "relative" && (
        <Group title={studio.content}>
          <ContentNumber
            label={text.relativeAhead}
            value={settings.rangeAhead}
            min={studioWidgetOptions.relative.rangeMin}
            max={studioWidgetOptions.relative.rangeMax}
            model={model}
            onCommit={(rangeAhead) =>
              void model.patch(
                { kind: "relative", rangeAhead },
                text.relativeAhead,
              )
            }
          />
          <ContentNumber
            label={text.relativeBehind}
            value={settings.rangeBehind}
            min={studioWidgetOptions.relative.rangeMin}
            max={studioWidgetOptions.relative.rangeMax}
            model={model}
            onCommit={(rangeBehind) =>
              void model.patch(
                { kind: "relative", rangeBehind },
                text.relativeBehind,
              )
            }
          />
        </Group>
      )}
    </div>
  );
}
function ColumnSettings({
  settings,
  session,
  model,
  selection,
  setSelection,
}: {
  settings: TableSettings;
  session: ColumnSession;
  model: Model;
  selection: string;
  setSelection: (value: string) => void;
}) {
  const columns = contentColumns(settings, session);
  const editable = canEditColumns(settings, session);
  const column =
    columns?.find((item) => item.metricId === selection) ?? columns?.[0];
  const resetHelp = useId();
  const save = (value: WidgetSettingsPatch | null, control: string) => {
    if (value) void model.patch(value, control);
  };
  const edit = (value: Parameters<typeof editColumn>[3]) => {
    if (column)
      save(
        editColumn(settings, session, column.metricId, value),
        text.columnFormat,
      );
  };
  return (
    <div className="v-studio-content-table-grid">
      <section className="v-studio-appearance-group" aria-label={text.columns}>
        <header className="v-studio-content-heading">
          <h3>{text.columns}</h3>
          {settings.kind === "standings" && (
            <Button
              variant="neutral"
              size="sm"
              disabled={model.disabled || !canResetColumns(settings, session)}
              aria-disabled={model.pending || undefined}
              aria-describedby={
                !canResetColumns(settings, session) ? resetHelp : undefined
              }
              onClick={() => {
                if (!model.pending)
                  save(resetColumns(settings, session), text.reset);
              }}
            >
              {text.reset}
            </Button>
          )}
        </header>
        {settings.kind === "standings" &&
          !canResetColumns(settings, session) && (
            <p id={resetHelp}>{text.resetBlocked}</p>
          )}
        {!columns?.length && (
          <p>{columns ? text.noColumns : text.unreadable}</p>
        )}
        {!!columns?.length && !editable && <p>{text.unreadable}</p>}
        <div className="v-studio-content-columns">
          {columns?.map((entry) => (
            <div key={entry.id} className="v-studio-content-column">
              <Switch
                label={text.labels[entry.metricId] ?? entry.metricId}
                checked={
                  entry.enabled || requiredColumn(settings, entry.metricId)
                }
                disabled={
                  model.disabled ||
                  !editable ||
                  requiredColumn(settings, entry.metricId)
                }
                pending={model.pending}
                onCheckedChange={(enabled) =>
                  save(
                    editColumn(settings, session, entry.metricId, { enabled }),
                    text.columns,
                  )
                }
              />
              {requiredColumn(settings, entry.metricId) && (
                <small className="v-sr-only">{text.required}</small>
              )}
            </div>
          ))}
        </div>
      </section>
      {settings.kind === "standings" && column && (
        <Group title={text.columnFormat}>
          <Select
            label={text.column}
            value={column.metricId}
            options={(columns ?? []).map((entry) => ({
              value: entry.metricId,
              label: text.labels[entry.metricId] ?? entry.metricId,
            }))}
            onChange={setSelection}
          />
          {column.metricId === "driverName" && (
            <>
              <Select
                label={text.name}
                value={column.format.mode || "full"}
                disabled={model.disabled || !editable}
                pending={model.pending}
                options={studioWidgetOptions.columns.names.map((value) => ({
                  value,
                  label: text.names[value],
                }))}
                onChange={(value) => {
                  const mode = studioWidgetOptions.columns.names.find(
                    (id) => id === value,
                  );
                  if (mode)
                    edit({
                      format: {
                        mode,
                        ...(mode === "truncate" &&
                        column.format.maxChars === null
                          ? { maxChars: defaultNameMaxChars }
                          : {}),
                      },
                    });
                }}
              />
              {column.format.mode === "truncate" && (
                <ContentNumber
                  key={column.id}
                  label={text.maxChars}
                  value={column.format.maxChars ?? defaultNameMaxChars}
                  min={1}
                  max={studioWidgetOptions.columns.maxChars}
                  model={{ ...model, disabled: model.disabled || !editable }}
                  onCommit={(maxChars) => edit({ format: { maxChars } })}
                />
              )}
              <Select
                label={text.width}
                value={column.widthPreset}
                disabled={model.disabled || !editable}
                pending={model.pending}
                options={studioWidgetOptions.columns.widths.map((value) => ({
                  value,
                  label: text.widths[value],
                }))}
                onChange={(value) => {
                  const widthPreset = studioWidgetOptions.columns.widths.find(
                    (id) => id === value,
                  );
                  if (widthPreset) edit({ widthPreset });
                }}
              />
            </>
          )}
          {["lastLap", "bestLap"].includes(column.metricId) && (
            <>
              <Select
                label={text.timeFormat}
                value={column.format.display ?? "normal"}
                disabled={model.disabled || !editable}
                pending={model.pending}
                options={Object.entries(text.timeNames).map(
                  ([value, label]) => ({ value, label }),
                )}
                onChange={(display) => {
                  if (display === "normal" || display === "compact")
                    edit({ format: { display } });
                }}
              />
              <div className="v-field">
                <span>{text.decimals}</span>
                <Segmented
                  label={text.decimals}
                  value={String(column.format.decimals ?? 3)}
                  disabled={model.disabled || !editable}
                  pending={model.pending}
                  options={Array.from(
                    { length: studioWidgetOptions.columns.decimalsMax + 1 },
                    (_, value) => ({
                      value: String(value),
                      label: String(value),
                    }),
                  )}
                  onChange={(value) =>
                    edit({ format: { decimals: Number(value) } })
                  }
                />
              </div>
            </>
          )}
        </Group>
      )}
    </div>
  );
}
function StandingsContent({
  settings,
  model,
}: {
  settings: Extract<WidgetSettings, { kind: "standings" }>;
  model: Model;
}) {
  const footers = {
    none: text.none,
    track: text.track,
    estimatedLaps: text.estimatedLaps,
  };
  return (
    <Group title={text.classification}>
      <ContentNumber
        label={text.rows}
        value={settings.rowCount}
        min={studioWidgetOptions.standings.rowsMin}
        max={studioWidgetOptions.standings.rowsMax}
        model={model}
        onCommit={(rowCount) =>
          void model.patch({ kind: "standings", rowCount }, text.rows)
        }
      />
      <Select
        label={text.classification}
        value={settings.classificationMode}
        disabled={model.disabled}
        pending={model.pending}
        options={studioWidgetOptions.standings.classifications.map((value) => ({
          value,
          label: value === "normal" ? text.normal : text.multiclass,
        }))}
        onChange={(value) => {
          const classificationMode =
            studioWidgetOptions.standings.classifications.find(
              (id) => id === value,
            );
          if (classificationMode)
            void model.patch(
              { kind: "standings", classificationMode },
              text.classification,
            );
        }}
      />
      {settings.designSystem === "eficiencia" && (
        <>
          <Switch
            label={text.header}
            checked={settings.showSessionHeader}
            disabled={model.disabled}
            pending={model.pending}
            onCheckedChange={(showSessionHeader) =>
              void model.patch(
                { kind: "standings", showSessionHeader },
                text.header,
              )
            }
          />
          <Switch
            label={text.footer}
            checked={settings.showSessionFooter}
            disabled={model.disabled}
            pending={model.pending}
            onCheckedChange={(showSessionFooter) =>
              void model.patch(
                { kind: "standings", showSessionFooter },
                text.footer,
              )
            }
          />
          {(["footerFirst", "footerSecond"] as const).map((field) => (
            <Select
              key={field}
              label={
                field === "footerFirst" ? text.firstFooter : text.secondFooter
              }
              value={settings[field]}
              disabled={model.disabled}
              pending={model.pending}
              options={studioWidgetOptions.standings.footerMetrics.map(
                (value) => ({ value, label: footers[value] }),
              )}
              onChange={(value) => {
                const metric = studioWidgetOptions.standings.footerMetrics.find(
                  (id) => id === value,
                );
                if (metric)
                  void model.patch(
                    { kind: "standings", [field]: metric },
                    field,
                  );
              }}
            />
          ))}
        </>
      )}
    </Group>
  );
}
