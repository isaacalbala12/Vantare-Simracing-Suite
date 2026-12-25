import { type ReactNode, type Ref, useEffect, useRef, useState } from "react";
import type {
  StrategyComputeForm,
  StrategyField,
  StrategyPlanView,
} from "../../../contract/generated/strategy";
import { Icon } from "../../assets/icons/Icon";
import { strategy as t } from "../../i18n/strategy";
import { changedFields } from "../../screens/strategy/planText";
import { Button } from "../Button";
import { PageHead } from "../kit";
import {
  decimal,
  type Field,
  formValues,
  toForm,
  useStrategyForm,
} from "./StrategyForm";

const sections = [
  [
    t.car,
    [
      "fuelCapacityLiters",
      "fuelPerLapLiters",
      "reserveLaps",
      "basePaceSeconds",
      "veCapacityPercent",
      "vePerLapPercent",
      "tyreLifeLaps",
      "degradationSeconds",
    ],
  ],
  [
    t.pits,
    [
      "pitTransitSeconds",
      "refuelRate",
      "veRate",
      "tyreServiceSeconds",
      "fuelStep",
      "veStep",
      "serviceMode",
    ],
  ],
  [
    t.race,
    [
      "name",
      "track",
      "class",
      "startAt",
      "durationMinutes",
      "raceLaps",
      "formationSeconds",
    ],
  ],
  [
    t.driverAndStrategy,
    ["driverName", "driverInitials", "variantName", "variantNote"],
  ],
] as const satisfies readonly (readonly [string, readonly Field[]])[];
const editable: readonly Field[] = sections.flatMap(([, fields]) => [
  ...fields,
]);
const whole = new Intl.NumberFormat("es-ES");

function lapEstimate(duration: string, pace: string) {
  const minutes = Number(decimal(duration));
  const seconds = Number(decimal(pace));
  const laps = Math.round((minutes * 60) / seconds);
  if (!Number.isSafeInteger(laps) || minutes <= 0 || seconds <= 0) return "";
  return t.lapEstimate(whole.format(laps));
}

// What the editor opens with after a calculation refused an input: the form
// that was sent and the field to mark.
export type Draft = { form: StrategyComputeForm; field: StrategyField };

type RaceProps = {
  // the saved strategies and the file actions, next to the title
  menus: ReactNode;
  title: Ref<HTMLDivElement>;
  form: StrategyComputeForm | null;
  // to mark the data that changed since the plan was accepted
  plan: StrategyPlanView;
  viewPlan: () => void;
  editing: boolean;
  draft?: Draft;
  // la estrategia de la que es lo escrito en el editor
  draftKey: string;
  pending: boolean;
  // the first change starts the editing
  edit: () => void;
  cancel: () => void;
  clearError: () => void;
  confirm: (form: StrategyComputeForm) => Promise<boolean>;
  calculate: (form: StrategyComputeForm) => Promise<boolean>;
};

export function RaceTab(props: RaceProps) {
  const { form, menus, title } = props;
  if (!form)
    return (
      <div ref={title}>
        <PageHead title={t.dataTitle} detail={t.noForm} actions={menus} />
      </div>
    );
  return <RaceEditor {...props} form={form} />;
}

// The data are always there to be written: editing starts with the first change.
function RaceEditor({
  menus,
  title,
  form,
  plan,
  viewPlan,
  editing,
  draft,
  draftKey,
  pending,
  edit,
  cancel,
  clearError,
  confirm,
  calculate,
}: RaceProps & { form: StrategyComputeForm }) {
  const confirmButton = useRef<HTMLButtonElement>(null);
  const calculateButton = useRef<HTMLButtonElement>(null);
  const [failures, setFailures] = useState<{
    count: number;
    last: "confirm" | "calculate";
  }>({ count: 0, last: "confirm" });
  // after a failed confirmation the focus goes back to the button that was used
  useEffect(() => {
    if (failures.count)
      (failures.last === "confirm"
        ? confirmButton
        : calculateButton
      ).current?.focus();
  }, [failures]);
  const original = formValues(form);
  // a field the calculation refused starts marked; one with no control is said apart
  const refused = draft && editable.includes(draft.field as Field);
  const { v, id, field, errorSummary, validate, clearErrors } = useStrategyForm(
    `strategy.form.editor.${draftKey}`,
    formValues(draft?.form ?? form),
    refused ? { [draft.field as Field]: t.calc.rejected.inField } : undefined,
  );
  useEffect(() => {
    if (refused)
      document
        .getElementById(`${id}-${draft.field}`)
        ?.scrollIntoView?.({ block: "nearest" });
  }, [refused, draft, id]);
  const changed = changedFields(plan);
  const estimate = lapEstimate(v.durationMinutes, v.basePaceSeconds);
  const changes = editable.filter((key) => v[key] !== original[key]).length;
  // Validates and sends; a failure keeps the editor, with what was written.
  function send(
    action: (form: StrategyComputeForm) => Promise<boolean>,
    used: "confirm" | "calculate",
  ) {
    if (pending) return;
    clearError();
    if (validate(editable))
      void action(toForm(v, form)).then((done) => {
        if (!done)
          setFailures((last) => ({ count: last.count + 1, last: used }));
      });
  }
  return (
    <form
      className="strategy-race-editor"
      noValidate
      onChange={() => {
        if (!editing) edit();
      }}
      onSubmit={(event) => {
        event.preventDefault();
        if (editing) send(confirm, "confirm");
      }}
    >
      <div ref={title}>
        <PageHead
          title={editing ? t.editing : t.dataTitle}
          detail={editing ? t.editingDetail : t.dataDetail}
          actions={
            <>
              {menus}
              {editing ? (
                <>
                  {changes > 0 && (
                    <span className="strategy-changes-count">
                      {t.unconfirmed(changes)}
                    </span>
                  )}
                  <Button
                    type="button"
                    variant="ghost"
                    disabled={pending}
                    onClick={() => {
                      clearErrors();
                      cancel();
                    }}
                  >
                    {t.cancelEdit}
                  </Button>
                  <Button ref={confirmButton} type="submit" disabled={pending}>
                    {t.confirm}
                  </Button>
                  <Button
                    ref={calculateButton}
                    type="button"
                    variant="primary"
                    disabled={pending}
                    onClick={() => send(calculate, "calculate")}
                  >
                    {t.calc.confirmAndCalculate}
                  </Button>
                </>
              ) : (
                <Button type="button" variant="strong" onClick={viewPlan}>
                  {t.calc.card.view}
                  <Icon name="right" />
                </Button>
              )}
            </>
          }
        />
      </div>
      {draft && !refused && (
        <div className="strategy-notice" data-tone="error" role="alert">
          {t.calc.rejected.general}
        </div>
      )}
      {errorSummary}
      <div className="strategy-data">
        {sections.map(([name, fields]) => (
          <fieldset key={name} disabled={pending} className="strategy-card">
            <legend>{name}</legend>
            {fields.map((key) =>
              field(key, v[key] !== original[key] ? original[key] : undefined, {
                compact: true,
                changed: changed.has(key),
              }),
            )}
            {name === t.race && estimate && (
              <p className="strategy-help">{estimate}</p>
            )}
          </fieldset>
        ))}
      </div>
    </form>
  );
}
