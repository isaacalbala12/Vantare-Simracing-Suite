import { Radio } from "@base-ui/react/radio";
import { RadioGroup } from "@base-ui/react/radio-group";
import {
  type PerformanceLevel,
  performanceLevels,
  tableHz,
  widgetHz,
} from "../../../contract/generated/contract";
import { track as text } from "../../i18n/ajustes.es";

/** Las rayas de cada ritmo: tantas como veces se pinta. */
function Marks({ hz }: { hz: number }) {
  return (
    <span className="v-marcas" aria-hidden="true">
      <i data-full={!hz || undefined} style={{ ["--n" as string]: hz }} />
      <em>{hz || text.every}</em>
    </span>
  );
}

export function Niveles({
  value,
  disabled,
  pending,
  onChange,
}: {
  value: PerformanceLevel;
  disabled: boolean;
  pending: boolean;
  onChange: (value: PerformanceLevel) => void;
}) {
  return (
    <RadioGroup
      className="v-niveles"
      aria-label={text.level}
      aria-busy={pending || undefined}
      disabled={disabled}
      value={value}
      onValueChange={(next) => {
        const level = performanceLevels.find((item) => item === next);
        if (level && !pending) onChange(level);
      }}
    >
      {performanceLevels.map((item, index) => (
        <Radio.Root
          key={item}
          value={item}
          className="v-nivel"
          aria-label={text.levels[item]}
          aria-description={`${text.widgets}: ${
            widgetHz[index] ? text.times(widgetHz[index]) : text.every
          }. ${text.tables}: ${text.times(tableHz[index] ?? 0)}.`}
        >
          <strong>{text.levels[item]}</strong>
          <Marks hz={widgetHz[index] ?? 0} />
          <Marks hz={tableHz[index] ?? 0} />
        </Radio.Root>
      ))}
    </RadioGroup>
  );
}
