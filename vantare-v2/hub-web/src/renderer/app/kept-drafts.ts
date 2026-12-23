import type { KeptDrafts } from "../../contract/drafts-bridge";
import {
  testingAnswerNoteMaxChars,
  triageItems,
  triageLocalBodyMaxChars,
  triageLocalTitleMaxChars,
} from "../../contract/generated/contract";
import { isStrategyForm } from "../../contract/modules/strategy";
import { isPilotFields } from "../../contract/pilot-validation";
import { isProfileEditor } from "../../contract/profile-validation";
import { isTestingId } from "../../contract/testing-validation";
import { exact, record } from "../../contract/validation-common";
import { initial } from "../ui/strategy/StrategyForm";
import type { Drafts } from "./drafts";
import { isSection, type Section } from "./sections";

// Qué borradores pasan por el disco al salir a pista, y qué forma deben traer
// al volver. Lo que no esté aquí, o no la cumpla, no se guarda ni se recupera.
const text = (value: unknown, max = 4096): value is string =>
  typeof value === "string" && value.length <= max;
const values = (value: unknown) =>
  record(value) &&
  exact(value, Object.keys(initial)) &&
  Object.values(value).every((item) => text(item));
const notesMax = 20_000;

const shapes: Record<string, (value: unknown) => boolean> = {
  "strategy.screen": (v) =>
    v === "collection" || v === "wizard" || v === "race",
  "strategy.tab": (v) => v === "race" || v === "plan",
  "strategy.editing": (v) => typeof v === "boolean",
  "strategy.step": (v) => [0, 1, 2, 3, 4].includes(v as number),
  "strategy.draft": (v) =>
    record(v) &&
    exact(v, ["form", "field"]) &&
    isStrategyForm(v.form) &&
    text(v.field, 64),
  "strategy.form.wizard": values,
  "launcher.profile": (v) =>
    record(v) &&
    isProfileEditor({ revision: v.revision, draft: v.draft }) &&
    isProfileEditor({ revision: v.revision, draft: v.original }) &&
    Array.isArray(v.stepKeys) &&
    v.stepKeys.length === (v.draft as { steps: unknown[] }).steps.length &&
    v.stepKeys.every((key) => text(key, 64)) &&
    typeof v.isNew === "boolean",
  "reports.notes": (v) =>
    record(v) &&
    exact(v, ["title", "body"]) &&
    text(v.title, notesMax) &&
    text(v.body, notesMax),
  "reports.answer": (v) =>
    record(v) &&
    (v.id === undefined || isTestingId(v.id)) &&
    [1, 2, 3, 4, 5].includes(v.score as number) &&
    typeof v.note === "string" &&
    [...v.note].length <= testingAnswerNoteMaxChars,
  "reports.triage.title": (v) =>
    typeof v === "string" && [...v].length <= triageLocalTitleMaxChars,
  "reports.triage.body": (v) =>
    typeof v === "string" && [...v].length <= triageLocalBodyMaxChars,
  "reports.triage.items": (v) =>
    Array.isArray(v) && v.every((item) => triageItems.includes(item)),
  pilot: (v) =>
    record(v) &&
    exact(v, ["base", "draft"]) &&
    isPilotFields(v.base) &&
    isPilotFields(v.draft),
};
const editor = "strategy.form.editor.";
const shapeOf = (key: string) =>
  key.startsWith(editor) ? values : shapes[key];

// Sin algo escrito no hay nada que guardar: dónde estaba, solo, no cuenta.
function written(key: string, value: unknown): boolean {
  const item = value as Record<string, unknown>;
  switch (key) {
    case "strategy.draft":
    case "pilot":
      return true;
    case "launcher.profile":
      return JSON.stringify(item?.draft) !== JSON.stringify(item?.original);
    case "reports.notes":
      return !!(item.title || item.body);
    case "reports.answer":
      return !!item.note;
    case "reports.triage.title":
    case "reports.triage.body":
      return !!value;
    default:
      return key.startsWith("strategy.form.");
  }
}

export function collectDrafts(
  drafts: Drafts,
  section: Section,
): KeptDrafts | undefined {
  const kept = drafts.entries().filter(([key]) => shapeOf(key));
  if (!kept.some(([key, value]) => written(key, value))) return;
  return { ...Object.fromEntries(kept), section };
}

/** Devuelve la sección donde estaba, si algo ha vuelto. */
export function restoreDrafts(
  drafts: Drafts,
  kept: KeptDrafts,
): Section | undefined {
  let restored = false;
  for (const [key, value] of Object.entries(kept)) {
    // lo escrito desde que se abrió el Hub no se pisa
    if (!shapeOf(key)?.(value) || drafts.get(key) !== undefined) continue;
    drafts.set(
      key,
      key === "launcher.profile"
        ? { ...(value as object), pending: false, unseen: true }
        : value,
    );
    restored ||= written(key, value);
  }
  const { section } = kept;
  if (restored && typeof section === "string" && isSection(section))
    return section;
}
