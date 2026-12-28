import type { ReactNode } from "react";
import { acc } from "../../i18n/acc.es";
import { analysisText as t } from "../../i18n/analysis.es";
import { AccNote } from "../AccNote";
import { Button } from "../Button";
import { Switch } from "../Forms";
import { PageHead } from "../kit";
import { AnalysisNotice } from "./Analysis";

/** «Grabar mis vueltas», donde se ven las grabaciones. */
export function RecordSwitch({
  checked,
  disabled,
  pending,
  onChange,
}: {
  checked: boolean;
  disabled: boolean;
  pending?: boolean;
  onChange: (value: boolean) => void;
}) {
  return (
    <span className="h-an-record">
      <span aria-hidden="true">{t.record}</span>
      <Switch
        hideLabel
        label={t.record}
        checked={checked}
        disabled={disabled}
        pending={pending}
        onCheckedChange={onChange}
      />
    </span>
  );
}

/** Todavía no hay ninguna grabación. */
export function NoRecordings({
  enabled,
  record,
  status,
  goHome,
}: {
  enabled: boolean;
  record: ReactNode;
  status?: ReactNode;
  goHome: () => void;
}) {
  return (
    <div className="h-an">
      <PageHead
        title={enabled ? t.empty : t.off}
        detail={enabled ? t.emptyHelp : t.offHelp}
        actions={record}
      />
      <AccNote text={acc.noRecordedFuel} />
      {status}
      <AnalysisNotice title={t.twoLaps}>
        <Button onClick={goHome}>{t.goHome}</Button>
      </AnalysisNotice>
    </div>
  );
}
