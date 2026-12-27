import {
  type ReactNode,
  useCallback,
  useEffect,
  useId,
  useRef,
  useState,
} from "react";
import type {
  StrategyCalculationView,
  StrategyComputeForm,
  StrategyEditView,
  StrategyField,
  StrategyPlanView,
  StrategyTimeline,
} from "../../../contract/generated/strategy";
import { Icon } from "../../assets/icons/Icon";
import { strategy } from "../../i18n/strategy";
import { amounts } from "../../i18n/strategyAmounts";
import {
  acceptedTag,
  addedLoad,
  automaticCompare,
  automaticFigure,
  canAccept,
  cannotReach,
  certificateNotice,
  clock,
  differsFromAccepted,
  durationNote,
  editSummary,
  isAcceptedOnly,
  isAcceptedOnView,
  isOutdatedSame,
  keptInParallel,
  load,
  movedStops,
  pitIsPinned,
  planSummary,
  reserveFigure,
  scheduleTimeline,
  type Tag,
} from "../../screens/strategy/planText";
import {
  finishFigures,
  fixedStops,
  fixedSummary,
  pitTime,
  stopIsFixed,
} from "../../screens/strategy/stopAmounts";
import { Button } from "../Button";
import { Select } from "../Forms";
import { PageHead } from "../kit";
import { BeforeStart, type OverlayCheck } from "./BeforeStart";
import { FixedNoPlan } from "./FixedNoPlan";
import {
  AcceptedLine,
  AcceptedMenu,
  acceptedLine,
  CompareCard,
  ConfirmCard,
  ProposalLine,
  proposalLine,
  StaleNotice,
  StateTag,
  staleLine,
} from "./PlanAccept";
import { type EditActions, StopPanel, useBoundaryTarget } from "./PlanAdjust";
import { type CompareActions, PlanCompare } from "./PlanCompare";
import { type ExportActions, ExportMenu, ExportNotice } from "./PlanExport";
import { PlanTimeline } from "./PlanTimeline";
import { AgainCard, AutomaticLine, PinnedTag } from "./StopAmounts";

const t = strategy.calc;

export type AcceptActions = {
  // keeps the proposal on view, replacing the plan accepted before if there is one
  accept: () => void;
  // drops the proposal: the accepted plan is what is shown
  showAccepted: () => void;
  unaccept: () => void;
  // the plan was just accepted for the first time and the file is not saved yet
  fresh: boolean;
};

export type PlanActions = {
  // false when there is no form to send, or an action is already running
  canCalculate: boolean;
  pending: boolean;
  calculate: () => void;
  cancel: () => void;
  // the screen gave up asking the host how the calculation goes
  unreadable: boolean;
  readAgain: () => void;
  // to the Carrera tab; with a field, the editor opens with that field marked
  review: (field: StrategyField | null) => void;
  // «Antes de salir»: el overlay, si se sabe, y la reserva, que se cambia en Datos
  overlay?: OverlayCheck;
  changeReserve: () => void;
  edit: EditActions;
  // The strategy whose «no plan with what you fixed» screen was on view. It lives
  // in the screen, not in the tab: leaving the tab unmounts the plan, and the
  // screen must come back as it was.
  keptFixed: { current: string | null };
  // the strategy on view
  strategyKey: string;
  acceptance: AcceptActions;
  compare: CompareActions;
  export: ExportActions;
  // the saved strategies, the file actions and Guardar, next to the title
  menus: ReactNode;
  // the variant on view, and the others of the race
  variant: {
    value: string;
    name: string;
    options: readonly { id: string; name: string }[];
    select: (id: string) => void;
  };
};

function Heading({
  state,
  title,
  sub,
  actions,
  menus,
  tag,
}: {
  state: string;
  title: string;
  sub?: ReactNode;
  actions?: ReactNode;
  menus: ReactNode;
  tag?: Tag | null;
}) {
  // The heading takes focus by script when the plan changes under a keyboard
  // user (the button they pressed is gone): it is not a control, so no ring.
  const wrap = useRef<HTMLDivElement>(null);
  // biome-ignore lint/correctness/useExhaustiveDependencies: refocus only when the state changes
  useEffect(() => {
    const active = document.activeElement;
    if (!active || active === document.body)
      wrap.current?.querySelector("h1")?.focus();
  }, [state]);
  return (
    <div className="strategy-plan-head" ref={wrap}>
      <PageHead
        title={title}
        actions={
          <>
            {menus}
            {actions}
          </>
        }
      />
      <div className="strategy-sub">
        {tag && <StateTag tag={tag} />}
        {sub}
      </div>
    </div>
  );
}

type AlertNote = {
  summary: string;
  tone: "info" | "warn" | "error";
  node: ReactNode;
};

// Una línea que no empuja la tabla: el detalle se abre por encima.
function PlanAlert({ notes }: { notes: AlertNote[] }) {
  const box = useRef<HTMLDetailsElement>(null);
  useEffect(() => {
    const outside = (event: PointerEvent) => {
      const node = box.current;
      if (node?.open && !node.contains(event.target as Node)) node.open = false;
    };
    document.addEventListener("pointerdown", outside, true);
    return () => document.removeEventListener("pointerdown", outside, true);
  }, []);
  const [first] = notes;
  if (!first) return null;
  return (
    <details
      ref={box}
      className="strategy-alert"
      data-tone={first.tone}
      onKeyDown={(event) => {
        if (event.key !== "Escape" || !event.currentTarget.open) return;
        event.stopPropagation();
        event.currentTarget.open = false;
        event.currentTarget.querySelector("summary")?.focus();
      }}
    >
      <summary>
        <Icon name={first.tone === "info" ? "info" : "warn"} />
        <span role={first.tone === "error" ? "alert" : undefined}>
          {first.summary}
        </span>
      </summary>
      <div className="strategy-alert-body">
        {notes.map((note) => (
          <div key={note.summary}>{note.node}</div>
        ))}
      </div>
    </details>
  );
}

function Empty({
  icon,
  tone,
  title,
  details,
  children,
}: {
  icon: "play" | "alert";
  tone?: "error";
  title: string;
  details: string[];
  children: ReactNode;
}) {
  return (
    <div className="strategy-card strategy-plan-empty" data-tone={tone}>
      <span className="strategy-avatar" aria-hidden="true">
        <Icon name={icon} />
      </span>
      <h2>{title}</h2>
      {details.map((detail) => (
        <p key={detail}>{detail}</p>
      ))}
      <div className="strategy-actions">{children}</div>
    </div>
  );
}

// The time of the race and what is left: what the line of stops does not say.
function Figures({
  result,
  stale,
  staleLabel,
  durationText,
}: {
  result: StrategyCalculationView;
  stale: boolean;
  staleLabel: string;
  // what the duration says of the accepted plan, or of the automatic one
  durationText?: string;
}) {
  const { metrics } = result;
  if (!metrics) return null;
  const f = t.figures;
  return (
    <ul className="strategy-figures" aria-label={f.label}>
      {[
        [f.duration, clock(metrics.totalSeconds), durationText],
        [f.left, reserveFigure(metrics.fuelReserveRealLaps), undefined],
      ].map(([label, value, note]) => (
        <li key={label} data-stale={stale || undefined}>
          <span className="v-sr-only">{label}</span>
          <b>{value}</b>
          {label === f.left && <small>{f.leftNote}</small>}
          {note && <small>{note}</small>}
          {stale && <em>{staleLabel}</em>}
        </li>
      ))}
    </ul>
  );
}

// One row per stint; the radio of its stop picks what the panel shows.
function PlanTable({
  timeline,
  stale,
  edit,
  index,
  onSelect,
  shown,
}: {
  timeline: StrategyTimeline;
  stale: boolean;
  edit: StrategyEditView | null;
  index: number;
  onSelect: (stop: number) => void;
  // the lap on view of the stop picked, which may still be going to the host
  shown?: number;
}) {
  const name = useId();
  const c = t.table;
  const last = timeline.stints.length - 1;
  const start = load(timeline.fuelStartLiters, timeline.veStartPercent);
  const finish = load(timeline.fuelFinishLiters, timeline.veFinishPercent);
  return (
    <table
      className="strategy-table"
      aria-label={t.list}
      data-stale={stale || undefined}
    >
      <thead>
        <tr>
          <th>{c.stint}</th>
          <th>{c.laps}</th>
          <th>{c.stopAt}</th>
          <th>{c.load}</th>
          <th>{c.tyres}</th>
          <th>{c.pit}</th>
        </tr>
      </thead>
      <tbody>
        {timeline.stints.map((stint, row) => {
          const pit = timeline.pits[row];
          const stop = edit?.stops[row];
          const lap = row === index && shown !== undefined ? shown : pit?.lap;
          return (
            <tr
              key={stint.fromLap}
              data-selected={pit && edit && row === index ? "" : undefined}
              onClick={pit && edit ? () => onSelect(row) : undefined}
            >
              <th scope="row">{row + 1}</th>
              <td>
                {c.range(stint.fromLap, stint.toLap)}
                {row === 0 && start && <small>{t.leaves(start)}</small>}
              </td>
              {pit ? (
                <>
                  <td>
                    {edit && stop ? (
                      <label className="strategy-pick">
                        <input
                          type="radio"
                          name={name}
                          aria-label={`${t.stop(row + 1)}, ${t.lap(stop.lap).toLowerCase()}${stopIsFixed(stop) ? `, ${amounts.pinnedStop}` : ""}`}
                          checked={row === index}
                          onChange={() => onSelect(row)}
                        />
                        {t.lap(lap)}
                      </label>
                    ) : (
                      t.lap(pit.lap)
                    )}
                  </td>
                  <td>
                    {addedLoad(pit)}
                    {/* con ajuste manda lo que dice el host; sin él, las marcas del plan */}
                    {(stop ? stopIsFixed(stop) : pitIsPinned(pit)) && (
                      <PinnedTag />
                    )}
                  </td>
                  <td>{pit.changeTyres ? c.fresh : c.same}</td>
                  <td>
                    {pitTime(stop?.pitSeconds ?? pit.pitSeconds)}
                    {stop && stop.pitSeconds !== pit.pitSeconds && (
                      <small>
                        {amounts.pitBefore(pitTime(pit.pitSeconds))}
                      </small>
                    )}
                  </td>
                </>
              ) : (
                <>
                  <td>{c.finish}</td>
                  <td colSpan={3}>
                    {row === last && finish && t.arrives(finish)}
                  </td>
                </>
              )}
            </tr>
          );
        })}
      </tbody>
    </table>
  );
}

function Notice({ result }: { result: StrategyCalculationView }) {
  const { tone, title, details } = certificateNotice(result);
  return (
    <section
      className="strategy-certificate"
      data-tone={tone}
      aria-label={t.certificate.label}
    >
      <span className="strategy-icon">
        <Icon name={tone === "ok" ? "v-shield" : "info"} />
      </span>
      <div>
        <strong>{title}</strong>
        {details.map((detail) => (
          <p key={detail}>{detail}</p>
        ))}
      </div>
    </section>
  );
}

// The warning that goes with an edited plan, and the failure of its recalculation.
function EditNotices({
  edit,
  edited,
  recalculating,
}: {
  edit: StrategyEditView;
  edited: boolean;
  recalculating: boolean;
}) {
  const fixed = fixedStops(edit) > 0;
  // The host keeps the failure of the last attempt until the plan is edited
  // again: not shown while a new attempt runs, so a second failure is a new alert.
  const failed = !recalculating && edit.error && t.adjust.errors[edit.error];
  return (
    <>
      {edited && (
        <section
          className="strategy-notice strategy-pending"
          data-tone="warn"
          aria-label={t.adjust.pending.title}
        >
          <span className="strategy-icon">
            <Icon name="warn" />
          </span>
          <div>
            <strong>{t.adjust.pending.title}</strong>
            <p>
              {fixed
                ? `${t.adjust.pending.fixed} ${amounts.pending}`
                : t.adjust.pending.detail}
            </p>
            <p>{t.adjust.pending.accept}</p>
            <p>{t.adjust.notSaved}</p>
          </div>
        </section>
      )}
      {failed && (
        <div className="strategy-notice" data-tone="error" role="alert">
          <span className="strategy-icon">
            <Icon name="alert" />
          </span>
          <div>
            <strong>{failed.title}</strong>
            <p>{failed.detail}</p>
          </div>
        </div>
      )}
    </>
  );
}

function Recalculating({ actions }: { actions: PlanActions }) {
  return (
    <div className="strategy-card strategy-calculating" data-recalculating="">
      <span className="strategy-spinner" aria-hidden="true" />
      <div>
        <strong>{t.adjust.recalculating.title}</strong>
        <p>{t.adjust.recalculating.detail}</p>
      </div>
      <Button disabled={actions.pending} onClick={actions.cancel}>
        <Icon name="x" />
        {t.cancel}
      </Button>
    </div>
  );
}

function Result({
  plan,
  result,
  actions,
  reserveLaps,
  only = false,
}: {
  plan: StrategyPlanView;
  result: StrategyCalculationView;
  actions: PlanActions;
  reserveLaps?: number;
  // only the accepted plan is on view: there is no proposal and nothing to adjust
  only?: boolean;
}) {
  const { state, edit } = plan;
  const { timeline } = result;
  const [selected, setSelected] = useState(0);
  // A press on Recalcular waits for the lap that is still going to the host, and
  // then goes: it is never lost, and never goes before the move it follows.
  const [typing, setTyping] = useState(false);
  const [wantsRecalculation, setWantsRecalculation] = useState(false);
  // a lap the host refused takes with it the press that was waiting for it
  const dropPress = useCallback(() => setWantsRecalculation(false), []);
  const recalculating = state === "calculating";
  const busy = actions.pending || recalculating;
  const stops = edit?.stops.length ?? 0;
  const adjustable = !!edit && !!timeline && !!result.metrics && stops > 0;
  const index = Math.max(0, Math.min(selected, stops - 1));
  const [target, setTarget] = useBoundaryTarget(
    index,
    edit?.stops[index]?.lap,
    actions.pending,
    actions.edit.moveBoundary,
    dropPress,
  );
  const unsettled = target !== undefined || typing;
  const recalculate = actions.edit.recalculate;
  const isEdited = plan.state === "edited";
  useEffect(() => {
    if (!wantsRecalculation || (isEdited && unsettled)) return;
    setWantsRecalculation(false);
    if (isEdited) recalculate();
  }, [wantsRecalculation, unsettled, isEdited, recalculate]);
  const edited = state === "edited";
  const canReset = !!edit?.canReset && !recalculating;
  // the plan accepted, and what the plan on view is next to it
  const { accepted } = plan;
  const acceptance = actions.acceptance;
  const onView = !only && isAcceptedOnView(plan);
  const showsAccepted = !!accepted && (only || onView);
  const outdated = showsAccepted && accepted.state !== "accepted";
  // another proposal than the accepted plan (it has other stops), or one with its
  // stops that still brings an outdated plan up to date
  const differs = !only && differsFromAccepted(plan);
  const other = differs || (!only && isOutdatedSame(plan));
  const acceptable = !only && canAccept(plan);
  const [confirm, setConfirm] = useState<"replace" | "remove" | null>(null);
  // «Calcular de nuevo» throws away what was fixed by hand: it asks before
  const fixedCount = fixedStops(edit);
  const [askAgain, setAskAgain] = useState(false);
  const againRef = useRef<HTMLButtonElement>(null);
  const againCancel = useRef<HTMLButtonElement>(null);
  const backToAgain = useRef(false);
  const mustAsk = !only && !edited && !recalculating && fixedCount > 0;
  const asking = askAgain && mustAsk;
  useEffect(() => {
    if (askAgain && !mustAsk) setAskAgain(false);
  }, [askAgain, mustAsk]);
  useEffect(() => {
    if (asking) againCancel.current?.focus();
    else if (backToAgain.current) {
      backToAgain.current = false;
      againRef.current?.focus();
    }
  }, [asking]);
  // Closing the comparison takes the focus back to the button that opened it.
  const comparison = only ? null : actions.compare.view;
  const comparing = comparison !== null;
  const compareRef = useRef<HTMLButtonElement>(null);
  const wasComparing = useRef(comparing);
  useEffect(() => {
    if (wasComparing.current && !comparing) compareRef.current?.focus();
    wasComparing.current = comparing;
  }, [comparing]);
  // the fixed «no plan» screen was on view (see `fixedNoPlan`)
  const kept = actions.keptFixed;
  const keptHere = kept.current === actions.strategyKey;
  // Going back to automatic takes away the button that was pressed: the focus goes to
  // Recalcular, which is what comes next.
  const recalcRef = useRef<HTMLButtonElement>(null);
  const [focusRecalc, setFocusRecalc] = useState(false);
  useEffect(() => {
    if (!focusRecalc) return;
    // the request is spent whether or not «Recalcular» is there: one left over
    // would swallow the next real one
    setFocusRecalc(false);
    recalcRef.current?.focus();
  }, [focusRecalc]);
  const clearAll = async () => {
    const answer = await actions.edit.clearStopServices();
    if (answer) setFocusRecalc(true);
  };
  const backToAutomatic = async (stop: number) => {
    // the whole stop goes back: both amounts and the tyres
    const answer = await actions.edit.setStopService(stop, null, null, null);
    if (answer && "value" in answer) setFocusRecalc(true);
  };
  const cancelRef = useRef<HTMLButtonElement>(null);
  const acceptRef = useRef<HTMLButtonElement>(null);
  const menuRef = useRef<HTMLButtonElement>(null);
  const exportRef = useRef<HTMLButtonElement>(null);
  // the question takes the focus; the menu that opened it must not take it back
  const skipFocus = useRef(false);
  const restore = useRef<"accept" | "menu" | null>(null);
  // the question goes when what it asks about is no longer there
  const asks =
    (confirm === "replace" && differs) ||
    (confirm === "remove" && showsAccepted);
  useEffect(() => {
    if (confirm && !asks) setConfirm(null);
  }, [confirm, asks]);
  useEffect(() => {
    if (asks) cancelRef.current?.focus();
    else {
      if (restore.current)
        (restore.current === "accept" ? acceptRef : menuRef).current?.focus();
      restore.current = null;
      // however the question closed (Cancelar, Confirmar or because it no longer
      // applies), the menu may give the focus back again next time
      skipFocus.current = false;
    }
  }, [asks]);
  function cancelQuestion() {
    restore.current = confirm === "replace" ? "accept" : "menu";
    setConfirm(null);
  }
  function confirmQuestion() {
    const kind = confirm;
    restore.current = kind === "replace" ? "accept" : "menu";
    setConfirm(null);
    if (kind === "replace") acceptance.accept();
    else acceptance.unaccept();
  }
  // with the proposal on view nothing is lost: it stays and can be accepted again
  function remove() {
    if (onView) acceptance.unaccept();
    else {
      skipFocus.current = true;
      setConfirm("remove");
    }
  }
  const shown = timeline ? scheduleTimeline(timeline, edit) : null;
  const certificate = certificateNotice(result);
  // only a proven plan with nothing to warn of is said in one line under the title
  const cleanProven = certificate.tone === "ok";
  // faster, the same or slower than the automatic plan, when the host gave its figures
  const compare =
    fixedCount > 0 ? automaticCompare(result, edit?.automatic) : null;
  // the stops with something fixed: the edit says it, a plan with no edit has its own marks
  const pinned = edit
    ? edit.stops.map(stopIsFixed)
    : timeline?.pits.map(pitIsPinned);
  const proposal = timeline?.pits.map((pit) => pit.lap) ?? [];
  const moves = movedStops(timeline, edit);
  // The notice of the export goes away, or tries again, and the focus stays on the
  // button that opened it: the notice it was in is gone.
  const exporting = actions.export;
  const closeExport = () => {
    exporting.dismiss();
    exportRef.current?.focus();
  };
  const retryExport = () => {
    exporting.retry();
    exportRef.current?.focus();
  };
  // «Calcular de nuevo» throws away what was fixed: the question is the same wherever
  // the button is (the plan, or a calculation that did not finish)
  const askCard = asking && (
    <AgainCard
      stops={fixedCount}
      cancelRef={againCancel}
      cancel={() => {
        backToAgain.current = true;
        setAskAgain(false);
      }}
      confirm={() => {
        setAskAgain(false);
        actions.calculate();
      }}
      pending={actions.pending}
    />
  );
  const again = (
    <Button
      ref={againRef}
      variant="ghost"
      disabled={!actions.canCalculate || actions.pending}
      onClick={mustAsk ? () => setAskAgain(true) : actions.calculate}
    >
      <Icon name="refresh" />
      {t.again}
    </Button>
  );
  const reset = canReset && (
    <Button variant="ghost" disabled={busy} onClick={actions.edit.reset}>
      {t.adjust.reset}
    </Button>
  );
  // the proposal has no plan: the accepted one must still be within reach
  const backToAccepted = !only && accepted && (
    <Button
      variant="ghost"
      disabled={actions.pending}
      onClick={acceptance.showAccepted}
    >
      {strategy.calc.accept.compare.back}
    </Button>
  );
  // The screen of «no plan with what you fixed» stays while the person edits it, even
  // once nothing is fixed any more (they went back to automatic), but a plan that
  // never had anything fixed is the plain «no plan» one.
  const noPlan = result.certificate === "no_solution" && !!edit;
  const fixedNoPlan =
    noPlan && (edit.cause !== null || fixedCount > 0 || (edited && keptHere));
  useEffect(() => {
    if (!noPlan) {
      if (kept.current === actions.strategyKey) kept.current = null;
    } else if (edit?.cause != null || fixedCount > 0)
      kept.current = actions.strategyKey;
  });
  if (comparison && timeline && result.metrics)
    return (
      <PlanCompare
        comparison={comparison}
        mine={{
          timeline: scheduleTimeline(timeline, edit),
          totalSeconds: result.metrics.totalSeconds,
          spareLaps: result.metrics.fuelReserveRealLaps,
        }}
        head={(title, sub, buttons) => (
          <Heading
            menus={actions.menus}
            state={`compare/${comparison.state}`}
            title={title}
            sub={sub}
            actions={buttons}
          />
        )}
        actions={actions.compare}
        pending={actions.pending}
      />
    );
  if (fixedNoPlan && edit)
    return (
      <>
        <Heading
          menus={actions.menus}
          state={state}
          title={amounts.noPlan.heading}
          sub={amounts.noPlan.sub}
          actions={
            recalculating ? undefined : (
              <>
                {reset}
                {edited && (
                  <Button
                    ref={recalcRef}
                    variant="primary"
                    onClick={() => setWantsRecalculation(true)}
                  >
                    <Icon name="refresh" />
                    {t.adjust.recalculate}
                  </Button>
                )}
              </>
            )
          }
        />
        {recalculating && <Recalculating actions={actions} />}
        <EditNotices edit={edit} edited={false} recalculating={recalculating} />
        <FixedNoPlan
          edit={edit}
          steps={result.steps}
          edited={edited}
          locked={recalculating}
          set={actions.edit.setStopService}
          back={backToAutomatic}
          clear={fixedCount > 0 ? () => void clearAll() : undefined}
        />
      </>
    );
  if (result.certificate === "no_solution")
    return (
      <>
        <Heading
          menus={actions.menus}
          state={state}
          title={t.noSolution.heading}
          sub={t.noSolution.sub}
        />
        <Empty
          icon="alert"
          tone="error"
          title={t.certificate.noSolution}
          details={[...certificateNotice(result).details, t.noSolution.hint]}
        >
          {reset}
          {backToAccepted}
          <Button variant="primary" onClick={() => actions.review(null)}>
            <Icon name="pencil" />
            {t.review}
          </Button>
        </Empty>
      </>
    );
  if (!result.metrics)
    return (
      <>
        <Heading
          menus={actions.menus}
          state={state}
          title={t.unfinished.heading}
          sub={t.unfinished.sub}
          actions={asking ? undefined : again}
        />
        {askCard}
        <Notice result={result} />
        <div className="strategy-actions">
          {reset}
          {backToAccepted}
          <Button variant="primary" onClick={() => actions.review(null)}>
            <Icon name="pencil" />
            {t.review}
          </Button>
        </div>
      </>
    );
  const [title, sub] = recalculating
    ? [t.adjust.recalculating.heading, t.adjust.recalculating.sub]
    : edited
      ? [
          t.adjust.modified,
          moves.length > 0
            ? [editSummary(moves), fixedSummary(edit)].filter(Boolean).join(" ")
            : fixedSummary(edit) || editSummary(moves),
        ]
      : [t.headline(result), ""];
  const headActions = recalculating ? undefined : edited ? (
    <>
      {reset}
      <Button
        ref={recalcRef}
        variant="primary"
        onClick={() => setWantsRecalculation(true)}
      >
        <Icon name="refresh" />
        {t.adjust.recalculate}
      </Button>
    </>
  ) : (
    <>
      {reset}
      {exporting.available && (
        <ExportMenu actions={exporting} triggerRef={exportRef} />
      )}
      {edit && timeline && result.metrics && !only && (
        <Button
          ref={compareRef}
          variant="ghost"
          disabled={actions.pending}
          onClick={actions.compare.start}
        >
          {strategy.calc.versus.action}
        </Button>
      )}
      {again}
      {acceptable && !asks && (
        <Button
          ref={acceptRef}
          variant="primary"
          disabled={actions.pending}
          onClick={() =>
            differs ? setConfirm("replace") : acceptance.accept()
          }
        >
          <Icon name="check" />
          {strategy.calc.accept.action}
        </Button>
      )}
      {showsAccepted && (
        <AcceptedMenu
          remove={remove}
          keeps={onView}
          triggerRef={menuRef}
          skipFocus={skipFocus}
          disabled={actions.pending}
        />
      )}
    </>
  );
  // the state of the plan, next to its title (only in the summary)
  const tag: Tag | null =
    edited || recalculating
      ? null
      : showsAccepted && accepted
        ? acceptedTag(accepted)
        : acceptable
          ? { tone: "neutral", text: strategy.calc.accept.tags.proposal }
          : null;
  const variant = actions.variant;
  const panelIndex = adjustable ? index : undefined;
  const stop = edit?.stops[index];
  const shownLap = target ?? stop?.lap ?? 0;
  const drag =
    adjustable && stop
      ? {
          min: stop.minLap,
          max: stop.maxLap,
          value: shownLap,
          disabled: recalculating || stop.minLap === stop.maxLap,
          valueText: t.adjust.stops.valueText(
            shownLap,
            index + 1,
            shownLap - (stop.minLap - 1),
            stop.maxLap + 1 - shownLap,
          ),
          change: setTarget,
        }
      : undefined;
  // Lo que hay que saber del plan: una sola línea, con el detalle al abrirla.
  // El primero que haya pone el título.
  const quiet = !edited && !recalculating;
  const notes: AlertNote[] = [
    edit && edited
      ? {
          summary: t.alerts.pending,
          tone: "warn" as const,
          node: <EditNotices edit={edit} edited recalculating />,
        }
      : null,
    quiet && outdated && accepted
      ? {
          summary: staleLine(accepted),
          tone: cannotReach(accepted.unreachable)
            ? ("error" as const)
            : ("warn" as const),
          node: (
            <StaleNotice
              accepted={accepted}
              canCalculate={actions.canCalculate}
              pending={actions.pending}
              calculate={actions.calculate}
              review={() => actions.review(null)}
            />
          ),
        }
      : null,
    quiet && other && accepted && !asks
      ? {
          summary: t.alerts.other,
          tone: "info" as const,
          node: (
            <CompareCard
              accepted={accepted}
              proposal={proposalLine(accepted, planSummary(result))}
              back={acceptance.showAccepted}
              pending={actions.pending}
            />
          ),
        }
      : null,
    quiet && compare
      ? {
          summary: t.alerts[compare.kind],
          tone:
            compare.kind === "slower" ? ("warn" as const) : ("info" as const),
          node: (
            <AutomaticLine
              compare={compare}
              why={keptInParallel(timeline)}
              clear={() => void clearAll()}
              disabled={actions.pending}
            />
          ),
        }
      : null,
    quiet && !outdated && !cleanProven
      ? {
          summary: t.alerts.unproven,
          tone: "warn" as const,
          node: <Notice result={result} />,
        }
      : null,
    quiet && acceptable && !other && result.certificate !== "proven"
      ? {
          summary: t.alerts.unproven,
          tone: "warn" as const,
          node: <ProposalLine unproven />,
        }
      : null,
    quiet && showsAccepted && !outdated && accepted
      ? {
          summary: acceptedLine(accepted),
          tone: "info" as const,
          node: (
            <AcceptedLine
              accepted={accepted}
              pending={actions.pending}
              undo={acceptance.fresh ? acceptance.unaccept : undefined}
            />
          ),
        }
      : null,
    !edit && shown
      ? {
          summary: t.alerts.fixedPlan,
          tone: "info" as const,
          node: (
            <p className="strategy-help">
              {only ? strategy.calc.accept.noAdjust : t.adjust.notEditable}
            </p>
          ),
        }
      : null,
  ].filter((note) => note !== null);
  const figures = (
    <Figures
      result={result}
      stale={edited || recalculating || outdated}
      staleLabel={
        outdated && !edited && !recalculating
          ? strategy.calc.accept.oldData
          : t.adjust.previous
      }
      durationText={
        other
          ? durationNote(accepted?.compare ?? null)
          : compare
            ? automaticFigure(compare)
            : undefined
      }
    />
  );
  return (
    <>
      <Heading
        menus={actions.menus}
        state={`${state}/${tag?.text ?? ""}`}
        title={title}
        sub={
          <>
            {sub ||
              (quiet && !outdated && cleanProven ? (
                // el porqué de la garantía, al pasar el ratón o con lector
                <section
                  aria-label={t.certificate.label}
                  title={certificate.details.join(" ")}
                >
                  {certificate.title}
                  <span className="v-sr-only">
                    {" "}
                    {certificate.details.join(" ")}
                  </span>
                </section>
              ) : null)}
            <PlanAlert notes={notes} />
          </>
        }
        actions={headActions}
        tag={tag}
      />
      <ExportNotice
        state={exporting.state}
        retry={retryExport}
        dismiss={closeExport}
      />
      {recalculating && <Recalculating actions={actions} />}
      {actions.unreadable && recalculating && (
        <div className="strategy-notice" data-tone="error" role="alert">
          <span className="strategy-icon">
            <Icon name="alert" />
          </span>
          <div>
            <strong>{t.unreadable.title}</strong>
            <p>{t.unreadable.detail}</p>
            <div className="strategy-actions">
              <Button variant="primary" onClick={actions.readAgain}>
                <Icon name="refresh" />
                {t.retry}
              </Button>
            </div>
          </div>
        </div>
      )}
      {askCard}
      {edit && (
        <EditNotices edit={edit} edited={false} recalculating={recalculating} />
      )}
      {!edited && !recalculating && (
        <>
          {asks && accepted && (
            <ConfirmCard
              kind={confirm === "replace" ? "replace" : "remove"}
              summary={planSummary(accepted.result)}
              saved={accepted.saved}
              cancelRef={cancelRef}
              cancel={cancelQuestion}
              confirm={confirmQuestion}
              pending={actions.pending}
            />
          )}
        </>
      )}
      {shown ? (
        <>
          <section className="strategy-card strategy-line-card">
            <div className="strategy-line-name">
              {variant.options.length > 1 ? (
                <Select
                  label={strategy.variant}
                  hideLabel
                  value={variant.value}
                  options={variant.options.map(({ id, name }) => ({
                    label: name,
                    value: id,
                  }))}
                  pending={actions.pending}
                  onChange={variant.select}
                />
              ) : (
                <strong>{variant.name}</strong>
              )}
            </div>
            <PlanTimeline
              timeline={shown}
              selected={panelIndex}
              proposal={proposal}
              pinned={pinned}
              drag={drag}
              onSelect={adjustable ? setSelected : undefined}
            />
            {figures}
          </section>
          <div className="strategy-split">
            <section className="strategy-card strategy-table-card">
              <PlanTable
                timeline={shown}
                stale={edited || recalculating}
                edit={adjustable ? edit : null}
                index={index}
                onSelect={setSelected}
                shown={target}
              />
            </section>
            {adjustable && edit && timeline && stop ? (
              <section className="strategy-card strategy-panel">
                <h2>
                  {t.stop(index + 1)}
                  <small>{t.lap(shownLap).toLowerCase()}</small>
                </h2>
                <StopPanel
                  edit={edit}
                  timeline={timeline}
                  proposal={proposal}
                  index={index}
                  busy={actions.pending}
                  locked={recalculating}
                  stale={edited || recalculating}
                  steps={result.steps}
                  finish={
                    !edited && index === stops - 1
                      ? finishFigures(timeline, edit.automatic)
                      : undefined
                  }
                  shown={shownLap}
                  moveTo={setTarget}
                  move={actions.edit.moveStop}
                  set={actions.edit.setStopService}
                  // con la comparación en pantalla el botón ya está allí
                  clear={
                    fixedCount > 0 && (edited || !compare)
                      ? () => void clearAll()
                      : undefined
                  }
                  onDraft={setTyping}
                />
              </section>
            ) : (
              edit &&
              stops === 0 && (
                <section className="strategy-card strategy-panel">
                  <h2>{t.noStops}</h2>
                  <p className="strategy-help">{t.adjust.noStops}</p>
                </section>
              )
            )}
          </div>
        </>
      ) : (
        <section className="strategy-card strategy-line-card">
          <p className="strategy-too-long">{t.tooLong}</p>
          {figures}
        </section>
      )}
      {showsAccepted && !edited && !recalculating && (
        <BeforeStart
          overlay={actions.overlay}
          // con el plan desfasado, la de Datos ya no es la suya
          reserveLaps={outdated ? undefined : reserveLaps}
          changeReserve={actions.changeReserve}
          disabled={actions.pending}
        />
      )}
    </>
  );
}

// la reserva escrita en Datos; sin dato o sin número, no se enseña
function reserveOf(form: StrategyComputeForm | null) {
  const text = form?.inputs.reserveLaps.trim();
  const laps = text ? Number(text.replace(",", ".")) : Number.NaN;
  return Number.isFinite(laps) ? laps : undefined;
}

export function PlanTab({
  plan,
  form,
  actions,
}: {
  plan: StrategyPlanView;
  form: StrategyComputeForm | null;
  actions: PlanActions;
}) {
  const state = plan.state;
  const calculate = (
    <Button
      variant="primary"
      disabled={!actions.canCalculate || actions.pending}
      onClick={actions.calculate}
    >
      <Icon name="play" />
      {t.calculate}
    </Button>
  );
  const review = (
    <Button
      variant="ghost"
      disabled={actions.pending}
      onClick={() => actions.review(null)}
    >
      {t.review}
    </Button>
  );
  const heading = (title: string, sub: string) => (
    <Heading menus={actions.menus} state={state} title={title} sub={sub} />
  );

  // no proposal on view but a plan accepted: that plan is what the tab shows
  if (isAcceptedOnly(plan) && plan.accepted)
    return (
      <div className="strategy-plan">
        <Result
          plan={{
            ...plan,
            state: "calculated",
            result: plan.accepted.result,
            edit: null,
          }}
          result={plan.accepted.result}
          actions={actions}
          reserveLaps={reserveOf(form)}
          only
        />
      </div>
    );

  switch (state) {
    case "uncalculated":
      return (
        <div className="strategy-plan">
          {heading(t.uncalculated.heading, t.uncalculated.sub)}
          <Empty
            icon="play"
            title={t.uncalculated.title}
            details={[t.uncalculated.detail(form?.inputs.raceLaps ?? "")]}
          >
            {form && calculate}
            {review}
          </Empty>
        </div>
      );
    case "pendingChanges":
      return (
        <div className="strategy-plan">
          {heading(t.changed.heading, t.changed.sub)}
          <Empty
            icon="play"
            title={t.changed.title}
            details={[t.changed.detail]}
          >
            {form && calculate}
            {review}
          </Empty>
        </div>
      );
    case "calculating":
      // a recalculation keeps the plan and the edit on view
      if (plan.result)
        return (
          <div className="strategy-plan">
            <Result
              plan={plan}
              result={plan.result}
              actions={actions}
              reserveLaps={reserveOf(form)}
            />
          </div>
        );
      return (
        <div className="strategy-plan">
          {heading(t.calculating.heading, t.calculating.sub)}
          <div className="strategy-card strategy-calculating">
            <span className="strategy-spinner" aria-hidden="true" />
            <div>
              <strong>{t.calculating.title}</strong>
              <p>{t.calculating.detail}</p>
            </div>
            <Button disabled={actions.pending} onClick={actions.cancel}>
              <Icon name="x" />
              {t.cancel}
            </Button>
          </div>
          {actions.unreadable && (
            <div className="strategy-notice" data-tone="error" role="alert">
              <span className="strategy-icon">
                <Icon name="alert" />
              </span>
              <div>
                <strong>{t.unreadable.title}</strong>
                <p>{t.unreadable.detail}</p>
                <div className="strategy-actions">
                  <Button variant="primary" onClick={actions.readAgain}>
                    <Icon name="refresh" />
                    {t.retry}
                  </Button>
                </div>
              </div>
            </div>
          )}
          <div className="strategy-skeleton" aria-hidden="true">
            <ul>
              {[
                t.figures.duration,
                t.figures.laps,
                t.figures.stops,
                t.figures.left,
              ].map((label) => (
                <li key={label}>
                  <span>{label}</span>
                  <i />
                </li>
              ))}
            </ul>
            <div />
          </div>
        </div>
      );
    case "error": {
      const field = plan.errorField;
      const rejected = plan.error === "invalidInput";
      const label =
        field && field in strategy.labels
          ? strategy.labels[field as keyof typeof strategy.labels]
          : undefined;
      return (
        <div className="strategy-plan">
          {heading(
            rejected ? t.rejected.heading : t.failed.heading,
            rejected ? t.rejected.sub : t.failed.sub,
          )}
          <div className="strategy-notice" data-tone="error" role="alert">
            <span className="strategy-icon">
              <Icon name="alert" />
            </span>
            <div>
              <strong>{rejected ? t.rejected.title : t.failed.title}</strong>
              <p>
                {rejected
                  ? label
                    ? t.rejected.field(label)
                    : t.rejected.detail
                  : t.failed.detail}
              </p>
              <div className="strategy-actions">
                {rejected ? (
                  <Button
                    variant="primary"
                    disabled={actions.pending}
                    onClick={() => actions.review(field)}
                  >
                    <Icon name="pencil" />
                    {t.review}
                  </Button>
                ) : (
                  <>
                    <Button
                      variant="primary"
                      disabled={!actions.canCalculate || actions.pending}
                      onClick={actions.calculate}
                    >
                      <Icon name="refresh" />
                      {t.retry}
                    </Button>
                    {review}
                  </>
                )}
                {plan.accepted && (
                  <Button
                    variant="ghost"
                    disabled={actions.pending}
                    onClick={actions.acceptance.showAccepted}
                  >
                    {strategy.calc.accept.compare.back}
                  </Button>
                )}
              </div>
            </div>
          </div>
        </div>
      );
    }
    default:
      // calculated, partial and edited
      return plan.result ? (
        <div className="strategy-plan">
          <Result
            plan={plan}
            result={plan.result}
            actions={actions}
            reserveLaps={reserveOf(form)}
          />
        </div>
      ) : null;
  }
}
