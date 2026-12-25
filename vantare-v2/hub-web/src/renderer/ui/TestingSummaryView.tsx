import type { ReactNode } from "react";
import { testingSummaryText as text } from "../i18n/testing-summary";
import { Button } from "./Button";
import { TestingCard } from "./TestingLayout";
import "./testing-summary.css";

export function TestingSummaryView({
  sendingAvailable,
  onNewReport,
  children,
}: {
  sendingAvailable: boolean;
  onNewReport: () => void;
  children: ReactNode;
}) {
  return (
    <div className="v-testing-summary">
      <section className="v-testing-summary-hero">
        <h2>{text.title}</h2>
        <p className="v-testing-summary-help">
          {sendingAvailable ? text.help : text.helpLocal}
        </p>
        <Button variant="primary" onClick={onNewReport}>
          {text.newReport}
        </Button>
      </section>
      <div className="v-testing-summary-pending">
        <TestingCard title={text.pending}>
          <p>{text.pendingHelp}</p>
        </TestingCard>
        <TestingCard title={text.thanks}>
          <p>{text.thanksHelp}</p>
        </TestingCard>
      </div>
      {children}
    </div>
  );
}
