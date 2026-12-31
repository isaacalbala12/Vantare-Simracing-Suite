import { type ReactNode, useEffect, useRef, useState } from "react";
import {
  type ReportFields,
  reportModules,
} from "../../../contract/generated/contract";
import { isReportFields } from "../../../contract/testing-validation";
import { useHost } from "../../app/Host";
import { draftConflictText, reportText } from "../../i18n/testing-report";
import { testingTriageText } from "../../i18n/testing-triage";
import { undoText } from "../../i18n/undo.es";
import { testingText } from "../../screens/testing/es";
import { LocalDiagnostic } from "../../screens/testing/LocalDiagnostic";
import { pruebasText as text } from "../../screens/testing/pruebas.es";
import { useReports } from "../../screens/testing/ReportsState";
import {
  reportErrors,
  reportSuggestion,
  sentText,
  titleFrom,
  withReportKind,
} from "../../screens/testing/report-kind";
import { reportSendingAvailable } from "../../screens/testing/report-sending";
import { Button } from "../Button";
import { Callout } from "../Data";
import { DiscardReportDialog } from "../DiscardReportDialog";
import { Checkbox, Segmented, Select, Switch, Textarea } from "../Forms";
import { flushRemovals, useDelayedRemoval } from "../undo";

/** El registro sin los dos campos del texto, que se enseña aparte. */
function logOnly(payload: string) {
  const { p_title, p_body, ...log } = JSON.parse(payload);
  return JSON.stringify(log, null, 2);
}

const places = reportModules.map(([value, label]) => ({
  value,
  label: value === "unknown" ? text.pickWhere : label,
}));

/** Contar algo: escribir, dónde, el borrador y, cuando se pueda, enviarlo. */
export function Write() {
  const state = useReports();
  const triage = state.triage;
  const sending = reportSendingAvailable;
  const [panel, setPanel] = useState(false);
  const [attach, setAttach] = useState(false);
  const [exporting, setExporting] = useState(false);
  const [discarding, setDiscarding] = useState(false);
  const [problem, setProblem] = useState<"text" | "where">();
  const [dismissed, setDismissed] = useState<string>();
  const form = useRef<HTMLDivElement>(null);
  const review = useRef<HTMLElement>(null);
  const { fields, preview, available } = state;
  const tester = state.access.tester;
  const run = (action: () => Promise<void>) => void action().catch(() => {});

  // Sin acceso o a medio pedir algo al núcleo, se lee pero no se cambia.
  const locked = !state.access.verified || state.access.blocked;
  const reading =
    locked || state.busy || (available && !state.loaded && !state.error);
  const blocked = !available || state.busy;
  const errors = reportErrors(fields);
  const suggestion = reportSuggestion(fields.contextText);
  const context = withReportKind(fields.contextText, suggestion);
  const valid = isReportFields(fields) && context !== undefined;
  const log = attach && tester;
  const written = sentText(fields);
  const tooLong = sending && !written.fits;

  // Lo que un borrador anterior tenga de más se enseña mientras exista.
  const oldContext = fields.contextText.replace(
    /^Tipo: (Algo falla|Sugerencia)\n/,
    "",
  );
  const shown = useRef(new Set<string>());
  const extra = (key: string, value: string, automatic = "") => {
    if (value && value !== automatic) shown.current.add(key);
    return shown.current.has(key);
  };

  function change(patch: Partial<ReportFields>) {
    setProblem(undefined);
    setPanel(false);
    state.edit(patch);
  }
  function write(observedText: string) {
    const patch: Partial<ReportFields> = { observedText };
    if (fields.actionText === titleFrom(fields.observedText))
      patch.actionText = titleFrom(observedText);
    if (!fields.expectedText || fields.expectedText === text.unsaid)
      patch.expectedText = observedText.trim() ? text.unsaid : "";
    change(patch);
  }
  function kind(value: string) {
    const contextText = withReportKind(fields.contextText, value === "idea");
    if (contextText !== undefined) change({ contextText });
  }
  function toggleLog(on: boolean) {
    setAttach(on);
    setPanel(false);
    state.withdraw();
    if (on) {
      triage.choose("system", true);
      triage.choose("session", true);
      triage.choose("app_log", true);
      triage.choose("telemetry_fragment", false);
      triage.choose("posthog_session", false);
    }
    triage.accept(on);
  }
  function fail(what: "text" | "where") {
    setProblem(what);
    form.current
      ?.querySelector<HTMLElement>(
        what === "text" ? "textarea" : ".v-select-trigger",
      )
      ?.focus();
  }
  function open(retry = false) {
    const removing = removals.hidden.size > 0;
    if (removing)
      run(async () => {
        await flushRemovals(client ?? document);
      });
    if (sending && !retry) {
      if (fields.observedText.trim().length < 3) return fail("text");
      if (fields.module === "unknown") return fail("where");
      // Un borrador antiguo puede no tener título ni «qué esperabas».
      if (!fields.actionText || !fields.expectedText)
        state.edit({
          actionText: fields.actionText || titleFrom(fields.observedText),
          expectedText: fields.expectedText || text.unsaid,
        });
    }
    setProblem(undefined);
    setPanel(true);
    if (retry) run(() => state.prepare(true));
    else if (sending && (!preview || removing))
      run(() => state.prepare(false, log));
    else if (log && !triage.preview) triage.accept(true);
  }
  // Sin envío, el registro que iría se pide solo para enseñarlo.
  // biome-ignore lint/correctness/useExhaustiveDependencies: las funciones cambian en cada pintado.
  useEffect(() => {
    if (
      !sending &&
      panel &&
      log &&
      triage.consent &&
      !triage.preview &&
      available
    )
      run(triage.prepareReport);
  }, [sending, panel, log, triage.consent, triage.preview, available]);
  // biome-ignore lint/correctness/useExhaustiveDependencies: el foco va a cada revisión nueva.
  useEffect(() => {
    if (panel) review.current?.focus();
  }, [panel, preview]);
  // Al quitar una captura desaparece su botón: el foco vuelve al texto.
  // La captura quitada se borra de verdad al pasar el plazo de «Deshacer».
  const { client } = useHost();
  const removals = useDelayedRemoval(client ?? document);
  const visibleShots = state.screenshots.filter(
    (shot) => !removals.hidden.has(shot.id),
  );
  const shots = useRef(visibleShots.length);
  useEffect(() => {
    if (visibleShots.length < shots.current)
      form.current?.querySelector("textarea")?.focus();
    shots.current = visibleShots.length;
  }, [visibleShots.length]);
  // El consentimiento no sobrevive a salir de la pantalla.
  const consent = useRef(state.setConsent);
  consent.current = state.setConsent;
  useEffect(() => () => consent.current(false), []);

  if (exporting)
    return (
      <>
        <div>
          <Button variant="ghost" size="sm" onClick={() => setExporting(false)}>
            {text.back}
          </Button>
        </div>
        <LocalDiagnostic />
      </>
    );

  const notices = (
    <>
      {state.legacy !== "none" && (
        <Callout title={testingText.legacy[state.legacy]} />
      )}
      {state.message && (
        <Callout
          title={state.message}
          actions={
            state.closeBlocked ? (
              <Button onClick={state.askCloseWithoutSave}>
                {testingText.closeWithoutSave}
              </Button>
            ) : undefined
          }
        />
      )}
      {state.error && !state.failedMethod?.startsWith("testing.") && (
        <Callout
          tone="err"
          title={
            state.failure === "draftConflict"
              ? draftConflictText
              : state.failure === "coreUnavailable"
                ? testingText.offline
                : state.failure === "denied"
                  ? testingText.denied
                  : state.failure === "evidencePending"
                    ? testingText.evidencePending
                    : testingText.failed
          }
          actions={
            <>
              <Button disabled={blocked} onClick={() => run(state.retry)}>
                {testingText.retry}
              </Button>
              <Button disabled={blocked} onClick={() => setDiscarding(true)}>
                {text.discard}
              </Button>
            </>
          }
        />
      )}
      <DiscardReportDialog
        open={discarding}
        disabled={blocked}
        onCancel={() => setDiscarding(false)}
        onConfirm={() => {
          setDiscarding(false);
          setPanel(false);
          shown.current.clear();
          run(state.discard);
        }}
      />
    </>
  );

  if (state.receipt && state.receipt.id !== dismissed)
    return (
      <>
        {notices}
        <div className="h-pruebas-done" role="status">
          <h1>{text.sent}</h1>
          <p>{text.sentHelp}</p>
          {state.receipt.draftState === "preserved" && (
            <p>{testingText.preserved}</p>
          )}
          {state.receipt.draftState === "cleanupPending" && (
            <p>{testingText.cleanupPending}</p>
          )}
        </div>
        <div className="h-pruebas-actions">
          <Button
            variant="primary"
            onClick={() => setDismissed(state.receipt?.id)}
          >
            {text.another}
          </Button>
        </div>
      </>
    );

  const shownLog = sending ? preview?.log : log && triage.preview?.payload;
  const prepareBlocked =
    blocked || !state.loaded || !valid || tooLong || visibleShots.length > 0;
  return (
    <>
      <div className="h-pruebas-title">
        <h1 tabIndex={-1}>{text.what}</h1>
        <Segmented
          label={text.kind}
          options={[
            { value: "bug", label: text.bug },
            { value: "idea", label: text.idea },
          ]}
          value={suggestion ? "idea" : "bug"}
          disabled={reading}
          onChange={kind}
        />
      </div>
      {notices}
      <div className="h-pruebas-form" ref={form}>
        <div className="h-pruebas-text">
          <Textarea
            label={text.field}
            placeholder={suggestion ? text.ideaHint : text.bugHint}
            value={fields.observedText}
            readOnly={reading}
            error={
              problem === "text"
                ? text.writeFirst
                : errors.observedText && fields.observedText.trim().length >= 3
                  ? errors.observedText
                  : tooLong
                    ? text.tooLong
                    : undefined
            }
            onChange={(event) => write(event.currentTarget.value)}
          />
          {sending && <p className="h-pruebas-note">{text.noPersonal}</p>}
        </div>
        {extra("title", fields.actionText, titleFrom(fields.observedText)) && (
          <Textarea
            label={text.oldTitle}
            value={fields.actionText}
            readOnly={reading}
            error={fields.actionText ? errors.actionText : undefined}
            onChange={(event) =>
              change({ actionText: event.currentTarget.value })
            }
          />
        )}
        {extra("expected", fields.expectedText, text.unsaid) && (
          <Textarea
            label={text.oldExpected}
            value={fields.expectedText}
            readOnly={reading}
            error={fields.expectedText ? errors.expectedText : undefined}
            onChange={(event) =>
              change({ expectedText: event.currentTarget.value })
            }
          />
        )}
        {extra("context", oldContext) && (
          <Textarea
            label={text.oldContext}
            value={oldContext}
            readOnly={reading}
            error={errors.contextText}
            onChange={(event) => {
              const contextText = withReportKind(
                event.currentTarget.value,
                suggestion,
              );
              if (contextText !== undefined) change({ contextText });
            }}
          />
        )}
        {context === undefined && (
          <p className="h-pruebas-problem">{reportText.kindLimit}</p>
        )}
        <OldNotes />
        {visibleShots.length > 0 && (
          <div className="h-pruebas-shots">
            {visibleShots.map((shot, index) => (
              <figure key={shot.id}>
                <img
                  src={`data:image/jpeg;base64,${shot.jpeg}`}
                  alt={text.oldShot(index + 1)}
                />
                <Button
                  size="sm"
                  disabled={reading || blocked}
                  onClick={() => {
                    setPanel(false);
                    state.setConsent(false);
                    removals.remove(shot.id, undoText.shot, () =>
                      state.removeScreenshot(shot.id),
                    );
                  }}
                >
                  {text.removeShot(index + 1)}
                </Button>
              </figure>
            ))}
            {sending && <p>{text.shotBlocks}</p>}
          </div>
        )}
        <div className="h-pruebas-row">
          <span>{text.where}</span>
          <Select
            hideLabel
            label={text.where}
            options={places}
            value={fields.module}
            disabled={locked}
            readOnly={reading}
            onChange={(module) => change({ module })}
          />
        </div>
        {problem === "where" && (
          <p className="h-pruebas-problem" role="alert">
            {text.whereFirst}
          </p>
        )}
        {tester && (
          <div className="h-pruebas-row">
            <span>
              {text.log}
              <small>{text.attachHelp}</small>
            </span>
            <Switch
              hideLabel
              label={text.attach}
              checked={attach}
              disabled={locked}
              onCheckedChange={toggleLog}
            />
          </div>
        )}
      </div>
      {!sending && (
        <p className="h-pruebas-note">
          <strong>{text.noSending}</strong> {available && text.savedHere}
        </p>
      )}
      {!available && <p className="h-pruebas-note">{text.offline}</p>}
      <div className="h-pruebas-actions">
        {sending && (
          <Button
            variant="primary"
            disabled={prepareBlocked}
            onClick={() => open()}
          >
            {text.send}
          </Button>
        )}
        <Button
          variant={sending ? "ghost" : "primary"}
          disabled={blocked || !state.loaded || !valid || !state.dirty}
          onClick={() => run(state.save)}
        >
          {!state.dirty && state.draftExists ? text.saved : text.saveDraft}
        </Button>
        <Button
          variant="ghost"
          aria-expanded={panel}
          disabled={sending ? prepareBlocked : false}
          onClick={() => (panel ? setPanel(false) : open())}
        >
          {sending ? text.review : text.reviewOff}
        </Button>
        {sending && (
          <Button variant="ghost" disabled={blocked} onClick={() => open(true)}>
            {reportText.pending}
          </Button>
        )}
        {state.draftExists && (
          <Button
            variant="ghost"
            disabled={blocked}
            onClick={() => setDiscarding(true)}
          >
            {text.discard}
          </Button>
        )}
        {!sending && (
          <Button variant="ghost" onClick={() => setExporting(true)}>
            {text.export}
          </Button>
        )}
      </div>
      {panel && (
        <section
          className="h-pruebas-panel"
          ref={review}
          tabIndex={-1}
          aria-label={sending ? text.all : text.allOff}
        >
          <header>
            <h2>{sending ? text.all : text.allOff}</h2>
            <Button variant="ghost" size="sm" onClick={() => setPanel(false)}>
              {text.close}
            </Button>
          </header>
          {!sending ? (
            <Going
              written={written.body}
              kind={suggestion ? "idea" : "bug"}
              module={fields.module}
              log={log}
            >
              <Fact name={text.pc} value={text.pcHelp} />
            </Going>
          ) : preview ? (
            <>
              {preview.retry && <p>{reportText.retryOriginal}</p>}
              <Going
                written={preview.fields.observedText}
                kind={preview.kind}
                module={preview.fields.module}
                log={preview.log !== null}
              >
                <Fact name={text.version} value={preview.appVersion} />
                <Fact name={text.osVersion} value={preview.osVersion} />
                <Fact name={text.channel} value={preview.channel} />
              </Going>
            </>
          ) : (
            !state.error && <p role="status">{text.preparing}</p>
          )}
          {shownLog && <pre className="h-pruebas-log">{logOnly(shownLog)}</pre>}
          {log && !shownLog && !sending && available && <p>{text.preparing}</p>}
          {sending && preview && (
            <>
              <Checkbox
                label={
                  preview.log
                    ? `${reportText.consent}. ${testingTriageText.consent} ${testingTriageText.retention}`
                    : `${reportText.consent}. ${testingTriageText.retention}`
                }
                checked={state.consent}
                disabled={blocked}
                onCheckedChange={state.setConsent}
              />
              <p className="h-pruebas-note">{text.limits}</p>
              <div className="h-pruebas-actions">
                <Button
                  variant="primary"
                  disabled={
                    blocked ||
                    !state.consent ||
                    state.dirty ||
                    visibleShots.length > 0
                  }
                  onClick={() => run(state.send)}
                >
                  {reportText.send}
                </Button>
              </div>
            </>
          )}
        </section>
      )}
    </>
  );
}

/** Lo que sale del PC. */
function Going({
  written,
  kind,
  module,
  log,
  children,
}: {
  written: string;
  kind: string;
  module: string;
  log: boolean;
  children: ReactNode;
}) {
  return (
    <dl>
      <Fact name={text.field} value={written} />
      <Fact
        name={text.kind}
        value={kind === "idea" ? text.idea : kind === "bug" ? text.bug : ""}
      />
      <Fact
        name={text.where}
        value={
          module === "unknown"
            ? text.whereEmpty
            : (places.find((place) => place.value === module)?.label ?? module)
        }
      />
      {children}
      <Fact name={text.log} value={log ? text.withLog : text.noLog} />
    </dl>
  );
}

function Fact({ name, value }: { name: string; value: string }) {
  if (!value) return null;
  return (
    <div>
      <dt>{name}</dt>
      <dd>{value}</dd>
    </div>
  );
}

/** Lo que alguien dejó escrito en las notas de las pantallas anteriores. */
function OldNotes() {
  const state = useReports();
  const shown = useRef(new Set<string>());
  const notes = [
    {
      key: "title",
      label: text.oldNoteTitle,
      value: state.localNotes.title,
      set: (title: string) => state.editLocal({ title }),
    },
    {
      key: "body",
      label: text.oldNoteBody,
      value: state.localNotes.body,
      set: (body: string) => state.editLocal({ body }),
    },
    {
      key: "review-title",
      label: text.oldNoteTitle,
      value: state.triage.title,
      set: state.triage.editTitle,
    },
    {
      key: "review-body",
      label: text.oldNoteBody,
      value: state.triage.body,
      set: state.triage.editBody,
    },
  ].filter((note) => {
    if (note.value) shown.current.add(note.key);
    return shown.current.has(note.key);
  });
  if (!notes.length) return null;
  return (
    <fieldset className="h-pruebas-old">
      <legend>{text.oldNotes}</legend>
      {notes.map((note) => (
        <Textarea
          key={note.key}
          label={note.label}
          value={note.value}
          onChange={(event) => note.set(event.currentTarget.value)}
        />
      ))}
    </fieldset>
  );
}
