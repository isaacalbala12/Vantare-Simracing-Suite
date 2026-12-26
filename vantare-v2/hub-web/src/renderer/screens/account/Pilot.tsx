import { useEffect, useState } from "react";
import {
  type PilotFields,
  pilotCountryOptions,
  pilotEditorLimits,
  pilotSimulatorOptions,
} from "../../../contract/generated/contract";
import { isPilotFields } from "../../../contract/pilot-validation";
import { usePilot } from "../../app/PilotState";
import { cuentaText as text } from "../../i18n/account.es";
import { t } from "../../i18n/es";
import { pilotText } from "../../i18n/pilot.es";
import { Button } from "../../ui/Button";
import { Callout } from "../../ui/Data";
import { Select } from "../../ui/Forms";
import { Apartado, Fila } from "../../ui/kit/Apartado";

const edited = [
  "country",
  "simulators",
  "favoriteCar",
  "favoriteTeam",
  "description",
] as const;
const countryName = (id: string | null) =>
  pilotCountryOptions.find(([value]) => value === id)?.[1] ?? id ?? "";
const simulatorName = (id: string) =>
  pilotSimulatorOptions.find(([value]) => value === id)?.[1] ?? id;

export function Pilot() {
  const pilot = usePilot();
  const [open, setOpen] = useState(false);
  const { view, draft, lastSaved, sessionDiscarded } = pilot;
  const { dismissSessionDiscarded } = pilot;
  useEffect(() => () => dismissSessionDiscarded(), [dismissSessionDiscarded]);
  useEffect(() => {
    if (lastSaved) setOpen(false);
  }, [lastSaved]);
  // Un borrador recuperado se enseña abierto: si no, no se vería.
  const changed =
    !!view &&
    !!draft &&
    edited.some(
      (key) => JSON.stringify(view.fields[key]) !== JSON.stringify(draft[key]),
    );
  const editing = !!draft && (open || changed);
  const saved = view?.fields;
  const filled =
    !!saved && edited.some((key) => (saved[key]?.length ?? 0) > 0);
  const rows: [string, string][] = saved
    ? [
        [text.country, countryName(saved.country)],
        [text.simulators, saved.simulators.map(simulatorName).join(", ")],
        [text.car, saved.favoriteCar],
        [text.team, saved.favoriteTeam],
        [text.about, saved.description],
      ]
    : [];
  function edit<K extends keyof PilotFields>(field: K, value: PilotFields[K]) {
    pilot.edit((current) => ({ ...current, [field]: value }));
  }
  const line = (
    label: string,
    key: "favoriteCar" | "favoriteTeam",
    value: string,
  ) => (
    <label className="v-cuenta-field">
      <span>{label}</span>
      <input
        className="v-input"
        maxLength={pilotEditorLimits.favorite}
        value={value}
        readOnly={pilot.busy}
        onChange={(event) => edit(key, event.currentTarget.value)}
      />
    </label>
  );
  return (
    <>
      {sessionDiscarded && (
        <Callout tone="warn" title={pilotText.sessionDiscarded} />
      )}
      {pilot.closeVeto && <Callout title={t("pilot.unsaved")} />}
      <Apartado
        title={text.pilotTitle}
        action={
          saved &&
          !editing && (
            <Button variant="ghost" size="sm" onClick={() => setOpen(true)}>
              {filled ? text.pilotEdit : text.pilotFill}
            </Button>
          )
        }
      >
        {pilot.error && (
          <Fila
            bad
            title={t(view ? "pilot.failed" : "pilot.unavailable")}
            detail={view ? t("pilot.failedHelp") : undefined}
          >
            {view && (
              <Button busy={pilot.busy} onClick={() => void pilot.retry()}>
                {t("pilot.retry")}
              </Button>
            )}
            <Button disabled={pilot.busy} onClick={() => void pilot.load()}>
              {t(view ? "pilot.reload" : "settings.reload")}
            </Button>
          </Fila>
        )}
        {!saved && !pilot.error && (
          <Fila title={t("settings.loading")} />
        )}
        {editing ? (
          <form
            className="v-cuenta-form"
            onSubmit={(event) => {
              event.preventDefault();
              void pilot.save();
            }}
          >
            <div className="v-cuenta-field">
              <span aria-hidden="true">{text.country}</span>
              <Select
                hideLabel
                label={text.country}
                value={draft.country ?? ""}
                pending={pilot.busy}
                options={[
                  { value: "", label: t("pilot.noCountry") },
                  ...pilotCountryOptions.map(([value, label]) => ({
                    value,
                    label,
                  })),
                  // Un país guardado que no está en la lista se conserva.
                  ...(draft.country &&
                  !pilotCountryOptions.some(([id]) => id === draft.country)
                    ? [{ value: draft.country, label: draft.country }]
                    : []),
                ]}
                onChange={(value) => edit("country", value || null)}
              />
            </div>
            <fieldset className="v-cuenta-field">
              <legend>{text.simulators}</legend>
              <div>
                {pilotSimulatorOptions.map(([id, label]) => {
                  const on = draft.simulators.includes(id);
                  return (
                    <Button
                      key={id}
                      size="sm"
                      aria-pressed={on}
                      onClick={() =>
                        edit(
                          "simulators",
                          on
                            ? draft.simulators.filter((value) => value !== id)
                            : [...draft.simulators, id],
                        )
                      }
                    >
                      {label}
                    </Button>
                  );
                })}
              </div>
            </fieldset>
            {line(text.car, "favoriteCar", draft.favoriteCar)}
            {line(text.team, "favoriteTeam", draft.favoriteTeam)}
            <label className="v-cuenta-field">
              <span>{text.about}</span>
              <textarea
                className="v-input"
                rows={2}
                maxLength={pilotEditorLimits.description}
                value={draft.description}
                readOnly={pilot.busy}
                onChange={(event) =>
                  edit("description", event.currentTarget.value)
                }
              />
            </label>
            {!isPilotFields(draft) && (
              <p className="v-cuenta-error" role="alert">
                {t("pilot.invalid")}
              </p>
            )}
            <Fila title="" detail={text.pilotPrivate}>
              <Button
                onClick={() => {
                  pilot.discard();
                  setOpen(false);
                }}
              >
                {text.cancel}
              </Button>
              <Button
                type="submit"
                variant="primary"
                busy={pilot.busy}
                disabled={!changed || !isPilotFields(draft)}
              >
                {text.pilotSave}
              </Button>
            </Fila>
          </form>
        ) : (
          rows.length > 0 && (
            <dl className="v-cuenta-data">
              {rows.map(([label, value]) => (
                <div key={label}>
                  <dt>{label}</dt>
                  <dd data-empty={!value || undefined}>
                    {value || text.unset}
                  </dd>
                </div>
              ))}
            </dl>
          )
        )}
      </Apartado>
    </>
  );
}
