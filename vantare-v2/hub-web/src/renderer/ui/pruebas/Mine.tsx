import { useState } from "react";
import {
  type TestingReport,
  testingAnswerNoteMaxChars,
} from "../../../contract/generated/contract";
import { testingQuestionnairesText as questionnaire } from "../../i18n/testing-questionnaires";
import { testingText } from "../../screens/testing/es";
import { pruebasText as text } from "../../screens/testing/pruebas.es";
import { useReports } from "../../screens/testing/ReportsState";
import { Button } from "../Button";
import { Callout } from "../Data";
import { Checkbox, Textarea } from "../Forms";
import { Empty, Row, type RowTone, Section } from "../kit";

/** Los informes de la cuenta y lo enviado ahora que aún no ha vuelto. */
export function useMine(): TestingReport[] {
  const state = useReports();
  const known = state.participation.reports;
  const sent = state.sessionReceipts
    .filter((receipt) => !known.some((r) => r.id === receipt.value.id))
    .map((receipt) => ({
      id: receipt.value.id,
      title: receipt.title,
      state: "received",
      credit: false,
      updatedAt: null,
      fixedVersion: null,
      notice: false,
    }));
  // Lo que trae aviso, primero.
  return [...sent, ...known].sort(
    (a, b) => Number(b.notice) - Number(a.notice),
  );
}

function status(report: TestingReport) {
  if (report.state === "fixed" && report.fixedVersion)
    return text.fixedIn(report.fixedVersion);
  return (
    testingText.states[report.state as keyof typeof testingText.states] ??
    testingText.unknownState
  );
}

export function Mine({
  open,
  onOpen,
}: {
  open?: string;
  onOpen: (id: string) => void;
}) {
  const state = useReports();
  const reports = useMine();
  const fixed = reports.filter((report) => report.state === "fixed").length;
  const tester = state.access.tester;
  const unread = tester && !state.participationLoaded && !state.busy;
  // La nota tiene su propio aviso; el resto de fallos de esta columna, aquí.
  const failed =
    state.error &&
    state.failedMethod?.startsWith("testing.") &&
    state.failedMethod !== "testing.answer";
  return (
    <div className="h-pruebas-mine">
      {failed && !unread && (
        <Callout
          tone="err"
          title={
            state.failure === "denied" ? testingText.denied : testingText.failed
          }
        />
      )}
      <Section
        title={text.mine}
        action={
          reports.length > 0 && (
            <small>{text.fixedCount(fixed, reports.length)}</small>
          )
        }
      >
        {unread && (
          <Empty
            icon="triangle-alert"
            title={text.notLoaded}
            action={
              <Button
                size="sm"
                disabled={!state.available}
                onClick={() => void state.refresh().catch(() => {})}
              >
                {text.retry}
              </Button>
            }
          />
        )}
        {reports.map((report) => {
          const tone: RowTone = report.notice
            ? "needs"
            : report.state === "fixed"
              ? "ok"
              : "quiet";
          return (
            <Row
              key={report.id}
              icon={
                report.state === "fixed"
                  ? "check"
                  : report.state === "declined" || report.state === "spam"
                    ? "minus"
                    : "circle"
              }
              tone={tone}
              title={report.title}
              detail={status(report)}
              trailing={
                open === report.id ? <span className="h-pruebas-here" /> : null
              }
              onOpen={() => onOpen(report.id)}
            />
          );
        })}
        {!reports.length && !unread && (
          <Empty icon="circle" title={text.none} detail={text.noneHelp} />
        )}
      </Section>
      {tester && <Score />}
    </div>
  );
}

/** En qué está un informe, y lo que se puede decidir sobre él. */
export function Detail({
  report,
  onBack,
}: {
  report: TestingReport;
  onBack: () => void;
}) {
  const state = useReports();
  const blocked = !state.available || state.busy;
  const run = (action: () => Promise<void>) => void action().catch(() => {});
  const declined = report.state === "declined" || report.state === "spam";
  const steps = declined
    ? [...text.steps.slice(0, 2), testingText.states.declined]
    : text.steps;
  const at = declined
    ? 2
    : ["received", "reviewing", "accepted", "fixed"].indexOf(report.state);
  return (
    <>
      <div>
        <Button variant="ghost" size="sm" onClick={onBack}>
          {text.back}
        </Button>
      </div>
      <h1 tabIndex={-1}>{report.title}</h1>
      <ol className="h-pruebas-steps" aria-label={text.stepsLabel}>
        {steps.map((step, index) => (
          <li
            key={step}
            data-done={index < at || undefined}
            aria-current={index === at ? "step" : undefined}
          >
            {step}
          </li>
        ))}
      </ol>
      <p>{status(report)}</p>
      {report.notice && (
        <Callout
          title={
            report.state === "fixed"
              ? testingText.fixedNotice
              : testingText.acceptedNotice
          }
          actions={
            state.access.tester &&
            report.updatedAt && (
              <Button
                disabled={blocked}
                onClick={() =>
                  run(() => state.notice(report.id, report.updatedAt ?? ""))
                }
              >
                {testingText.understood}
              </Button>
            )
          }
        />
      )}
      {state.access.tester && (
        <div className="h-pruebas-credit">
          <Checkbox
            label={testingText.credit}
            checked={report.credit}
            disabled={blocked}
            onCheckedChange={(consent) =>
              run(() => state.credit(report.id, consent))
            }
          />
          <p className="h-pruebas-note">{testingText.creditHelp}</p>
        </div>
      )}
    </>
  );
}

/** La nota de 1 a 5 de lo que se esté preguntando, con su comentario. */
function Score() {
  const state = useReports();
  const [tried, setTried] = useState(false);
  const data = state.participation.questionnaires;
  const draft = state.answerDraft;
  const drafted = data.find((item) => item.id === draft.id);
  // Lo que se está contestando; si no, lo que falte por contestar.
  const item =
    (state.unsavedAnswer ? drafted : undefined) ??
    data.find((item) => item.score === null) ??
    drafted ??
    data[0];
  if (!item) return null;
  const chosen = draft.id === item.id;
  const score = chosen ? draft.score : item.score;
  const blocked = !state.available || state.busy;
  const tooLong =
    Array.from(draft.note).length > testingAnswerNoteMaxChars && chosen;
  function choose(value: number) {
    if (!chosen) state.selectQuestionnaire(item?.id ?? "");
    state.setAnswerDraft((current) => ({ ...current, score: value }));
  }
  return (
    <section className="h-pruebas-score" aria-label={item.title}>
      <h2>{item.title}</h2>
      <p>{item.question}</p>
      <fieldset aria-label={text.score(item.title)}>
        <span>{text.bad}</span>
        {questionnaire.scores.map((value) => (
          <Button
            key={value}
            aria-pressed={score === value}
            onClick={() => choose(value)}
          >
            {value}
          </Button>
        ))}
        <span>{text.good}</span>
      </fieldset>
      {state.failedMethod === "testing.answer" && (
        <Callout
          tone="err"
          title={
            state.failure === "rejected"
              ? questionnaire.rejected
              : testingText.failed
          }
        >
          {state.failure === "rejected" && questionnaire.rejectedHelp}
        </Callout>
      )}
      {chosen ? (
        <>
          <Textarea
            label={text.note}
            value={draft.note}
            error={
              tried && tooLong
                ? questionnaire.noteTooLong(testingAnswerNoteMaxChars)
                : undefined
            }
            onChange={(event) => {
              const note = event.currentTarget.value;
              state.setAnswerDraft((current) => ({ ...current, note }));
            }}
          />
          <div className="h-pruebas-actions">
            <Button
              disabled={blocked}
              onClick={() => {
                if (tooLong) return setTried(true);
                void state.answer().catch(() => {});
              }}
            >
              {text.saveScore}
            </Button>
            <p className="h-pruebas-note">{text.scoreHelp}</p>
          </div>
        </>
      ) : (
        item.score !== null && (
          <p className="h-pruebas-note">{text.scored(item.score)}</p>
        )
      )}
    </section>
  );
}
