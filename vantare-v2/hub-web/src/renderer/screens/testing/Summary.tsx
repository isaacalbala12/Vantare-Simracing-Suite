import { testingSummaryText as summaryText } from "../../i18n/testing-summary";
import { Button } from "../../ui/Button";
import { TestingLayout } from "../../ui/TestingLayout";
import { TestingSummaryView } from "../../ui/TestingSummaryView";
import { testingText as text } from "./es";
import { reportSendingAvailable } from "./report-sending";
import { ReportsPanel } from "./Testing";

export function TestingSummary({
  onNewReport,
  onDiagnostic,
}: {
  onNewReport: () => void;
  onDiagnostic: () => void;
}) {
  return (
    <TestingLayout
      title={text.sectionTitle}
      description={summaryText.description}
      tools={<Button onClick={onDiagnostic}>{text.diagnostic}</Button>}
    >
      <TestingSummaryView
        sendingAvailable={reportSendingAvailable}
        onNewReport={onNewReport}
      >
        <ReportsPanel />
      </TestingSummaryView>
    </TestingLayout>
  );
}
