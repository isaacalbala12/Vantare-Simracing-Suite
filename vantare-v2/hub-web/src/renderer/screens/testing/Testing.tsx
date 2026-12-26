import { useEffect, useRef, useState } from "react";
import { draftConflictText } from "../../i18n/testing-report";
import { testingSummaryText } from "../../i18n/testing-summary";
import { Button } from "../../ui/Button";
import { Callout } from "../../ui/Data";
import { DiscardReportDialog } from "../../ui/DiscardReportDialog";
import { Checkbox, Input, Textarea } from "../../ui/Forms";
import { SessionReportReceipts } from "../../ui/SessionReportReceipts";
import { ActionGroup, ContentStack } from "../../ui/ShellLayout";
import {
  TestingCard,
  TestingFinePrint,
  TestingLayout,
  TestingNotes,
  TestingToolbar,
} from "../../ui/TestingLayout";
import { testingText as text } from "./es";
import { LocalDiagnostic } from "./LocalDiagnostic";
import { ReportComposer } from "./ReportComposer";
import { useReports } from "./ReportsState";
import { reportSendingAvailable } from "./report-sending";
import { SendingUnavailable } from "./SendingUnavailable";
import { TriageEditor } from "./TriageEditor";

export type ReportsView = "local" | "compose" | "list" | "diagnostic";

export function Reports({
  view: selectedView,
  onViewChange,
}: {
  view?: ReportsView;
  onViewChange?: (view: ReportsView) => void;
} = {}) {
  const state = useReports();
  const [discardOpen, setDiscardOpen] = useState(false);
  const [internalView, setInternalView] = useState<ReportsView>("local");
  // El anfitrión solo deja consultar informes a testers: sin ese acceso, la lista
  // se ofrece únicamente si esta sesión ya tiene algo que enseñar.
  const canList =
    state.access.tester ||
    state.participation.reports.length > 0 ||
    state.sessionReceipts.length > 0;
  const chosen = selectedView ?? internalView;
  const view = chosen === "list" && !canList ? "local" : chosen;
  const { available, loaded, load, sessionGeneration } = state;
  const loadCurrent = useRef({ load, generation: sessionGeneration });
  loadCurrent.current = { load, generation: sessionGeneration };
  useEffect(() => {
    let active = true;
    if (available && !loaded)
      queueMicrotask(() => {
        if (active && loadCurrent.current.generation === sessionGeneration)
          void loadCurrent.current.load().catch(() => {});
      });
    return () => {
      active = false;
    };
  }, [available, loaded, sessionGeneration]);
  function choose(value: typeof view) {
    state.setConsent(false);
    setInternalView(value);
    onViewChange?.(value);
  }
  const run = (action: () => Promise<void>) => {
    void action().catch(() => {});
  };
  const blocked = !state.available || state.busy;
  return (
    <TestingLayout
      title={state.access.tester ? text.sectionTitle : text.title}
      description={text.description}
      tools={
        <Button
          onClick={() => choose(view === "diagnostic" ? "local" : "diagnostic")}
        >
          {text.diagnostic}
        </Button>
      }
      toolbar={
        view !== "diagnostic" && (
          <TestingToolbar>
            {canList && (
              <Button
                onClick={() => {
                  choose(
                    view !== "list"
                      ? "list"
                      : reportSendingAvailable
                        ? "local"
                        : "compose",
                  );
                  if (view !== "list" && state.access.tester)
                    run(state.refresh);
                }}
              >
                {view === "list" ? text.newReport : text.myReports}
              </Button>
            )}
            <Button size="sm" onClick={() => choose("compose")}>
              {text.withScreenshots}
            </Button>
          </TestingToolbar>
        )
      }
    >
      <DiscardReportDialog
        open={discardOpen}
        disabled={blocked}
        onCancel={() => setDiscardOpen(false)}
        onConfirm={() => {
          setDiscardOpen(false);
          run(state.discard);
        }}
      />
      {state.legacy !== "none" && <Callout title={text.legacy[state.legacy]} />}
      {state.message && (
        <Callout
          title={state.message}
          actions={
            state.closeBlocked ? (
              <Button onClick={state.askCloseWithoutSave}>
                {text.closeWithoutSave}
              </Button>
            ) : undefined
          }
        />
      )}
      {state.error && (
        <Callout
          tone="err"
          title={
            state.failure === "draftConflict"
              ? draftConflictText
              : state.failure === "coreUnavailable"
                ? text.offline
                : state.failure === "denied"
                  ? text.denied
                  : state.failure === "evidencePending"
                    ? text.evidencePending
                    : text.failed
          }
          actions={
            <ActionGroup>
              <Button disabled={blocked} onClick={() => run(state.retry)}>
                {text.retry}
              </Button>
              <Button disabled={blocked} onClick={() => setDiscardOpen(true)}>
                {text.discard}
              </Button>
            </ActionGroup>
          }
        />
      )}
      {view === "diagnostic" ? (
        <LocalDiagnostic />
      ) : view === "list" ? (
        <ReportsPanel />
      ) : view === "local" && state.access.tester ? (
        <TriageEditor onCompose={() => choose("compose")} />
      ) : view === "local" ? (
        reportSendingAvailable ? (
          <TestingCard>
            <TestingNotes>
              <Input
                label={text.localTitle}
                value={state.localNotes.title}
                disabled={state.busy}
                onChange={(event) =>
                  state.editLocal({ title: event.currentTarget.value })
                }
              />
              <Textarea
                label={text.localBody}
                value={state.localNotes.body}
                disabled={state.busy}
                onChange={(event) =>
                  state.editLocal({ body: event.currentTarget.value })
                }
              />
            </TestingNotes>
            <ActionGroup>
              <Button
                variant="primary"
                disabled={blocked || !state.consent || state.access.tester}
                onClick={() => run(state.contribute)}
              >
                {text.send}
              </Button>
            </ActionGroup>
            <Checkbox
              label={text.localConsent}
              checked={state.consent}
              onCheckedChange={state.setConsent}
              disabled={state.busy}
            />
            <TestingFinePrint>{text.localHelp}</TestingFinePrint>
          </TestingCard>
        ) : (
          <SendingUnavailable onCompose={() => choose("compose")} />
        )
      ) : (
        <ReportComposer onDiscard={() => setDiscardOpen(true)} />
      )}
      {(view === "local" || view === "compose") && (
        <TestingFinePrint>
          {reportSendingAvailable
            ? text.goodReportHelp
            : text.goodReportLocalHelp}
        </TestingFinePrint>
      )}
      {state.receipt && (
        <Callout title={text.received}>
          {state.receipt.id}
          {state.receipt.draftState === "cleanupPending"
            ? ` · ${text.cleanupPending}`
            : state.receipt.draftState === "preserved"
              ? ` · ${text.preserved}`
              : ""}
        </Callout>
      )}
    </TestingLayout>
  );
}

export function ReportsPanel() {
  const state = useReports();
  const blocked = !state.available || state.busy;
  const run = (action: () => Promise<void>) => {
    void action().catch(() => {});
  };
  return (
    <TestingCard title={text.listTitle}>
      <TestingFinePrint>{text.listHelp}</TestingFinePrint>
      {state.access.tester && (
        <p>
          {state.participationLoaded
            ? testingSummaryText.loaded
            : text.reloadHelp}
        </p>
      )}
      {state.error && (
        <Callout
          tone="err"
          title={
            state.failure === "draftConflict"
              ? draftConflictText
              : state.failure === "coreUnavailable"
                ? text.offline
                : state.failure === "denied"
                  ? text.denied
                  : text.failed
          }
        />
      )}
      {state.access.tester && (
        <Button disabled={blocked} onClick={() => run(state.refresh)}>
          {text.reload}
        </Button>
      )}
      {state.participation.reports.length ? (
        state.participation.reports.map((report) => (
          <TestingCard key={report.id} title={report.title}>
            <TestingFinePrint>{report.id}</TestingFinePrint>
            <p>
              {text.states[report.state as keyof typeof text.states] ??
                text.unknownState}
            </p>
            {report.fixedVersion && (
              <p>{`${text.fixedIn} ${report.fixedVersion}`}</p>
            )}
            {state.access.tester && (
              <>
                <Checkbox
                  label={text.credit}
                  checked={report.credit}
                  disabled={blocked}
                  onCheckedChange={(consent) =>
                    run(() => state.credit(report.id, consent))
                  }
                />
                <TestingFinePrint>{text.creditHelp}</TestingFinePrint>
              </>
            )}
            {report.notice && (
              <Callout
                title={
                  report.state === "fixed"
                    ? text.fixedNotice
                    : text.acceptedNotice
                }
                actions={
                  state.access.tester &&
                  report.updatedAt && (
                    <Button
                      disabled={blocked}
                      onClick={() =>
                        run(() =>
                          state.notice(report.id, report.updatedAt ?? ""),
                        )
                      }
                    >
                      {text.understood}
                    </Button>
                  )
                }
              />
            )}
          </TestingCard>
        ))
      ) : (
        <ContentStack>
          <strong>{text.empty}</strong>
          <p>{text.emptyHelp}</p>
        </ContentStack>
      )}
      {state.sessionReceipts.length > 0 && (
        <SessionReportReceipts
          receipts={state.sessionReceipts}
          reports={state.participation.reports}
          blocked={blocked}
          onRefresh={state.access.tester ? () => run(state.refresh) : undefined}
        />
      )}
    </TestingCard>
  );
}
