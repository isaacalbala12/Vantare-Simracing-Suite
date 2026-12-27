import {
  reportDraftStates,
  reportFieldLimits,
  reportLegacyStates,
  reportModules,
  reportReceiptLegacyPrefix,
  reportReceiptStates,
  reportScreenshotLimits,
  reportScreenshotsAvailable,
  reportStates,
  testingIdLimits,
  testingUuidGroups,
} from "./generated/contract";
import { exact, integer, record } from "./validation-common";

export function isTestingId(value: unknown): value is string {
  if (
    typeof value !== "string" ||
    value.length !== testingIdLimits.uuid ||
    !/^[0-9a-f-]+$/.test(value)
  )
    return false;
  const groups = value.split("-");
  return (
    groups.length === testingUuidGroups.length &&
    groups.every((group, index) => group.length === testingUuidGroups[index])
  );
}
export function isReportPreviewId(value: unknown): value is string {
  return (
    typeof value === "string" &&
    value.length === testingIdLimits.previewId &&
    /^[0-9a-f]+$/.test(value)
  );
}
export function isReportUpdatedAt(value: unknown): value is string {
  return (
    typeof value === "string" &&
    value.length > 0 &&
    value.length <= testingIdLimits.updatedAt &&
    Array.from(value).every((char) => {
      const code = char.codePointAt(0) ?? 0;
      return code >= 32 && code < 127;
    })
  );
}

function validFields(value: unknown, stored: boolean): boolean {
  if (
    !record(value) ||
    !exact(value, [
      "actionText",
      "expectedText",
      "observedText",
      "contextText",
      "module",
    ])
  )
    return false;
  return (
    reportModules.some(([id]) => id === value.module) &&
    [
      value.actionText,
      value.expectedText,
      value.observedText,
      value.contextText,
    ].every(
      (text, index) =>
        typeof text === "string" &&
        new TextEncoder().encode(text).length <= reportFieldLimits[index] &&
        !text.includes("\0") &&
        (stored ||
          Array.from(text).every((char) => {
            const code = char.codePointAt(0) ?? 0;
            return (
              code === 9 ||
              code === 10 ||
              (code >= 32 && (code < 127 || code > 159))
            );
          })),
    )
  );
}
export function isReportFields(value: unknown): boolean {
  return validFields(value, false);
}
export function isDraftRevision(value: unknown): boolean {
  return (
    value === null ||
    (typeof value === "string" && /^[0-9a-f]{32}$/.test(value))
  );
}
export function isReportDraft(value: unknown): boolean {
  return (
    record(value) &&
    exact(value, [
      "fields",
      "exists",
      "screenshots",
      "legacy",
      "message",
      "revision",
    ]) &&
    isDraftRevision(value.revision) &&
    (value.exists ? value.revision !== null : value.revision === null) &&
    reportLegacyStates.some((state) => state === value.legacy) &&
    typeof value.message === "string" &&
    typeof value.exists === "boolean" &&
    validFields(value.fields, true) &&
    isScreenshots(value.screenshots)
  );
}
export function isTesting(value: unknown): boolean {
  return (
    record(value) &&
    exact(value, ["reports", "questionnaires"]) &&
    Array.isArray(value.questionnaires) &&
    value.questionnaires.every(
      (q) =>
        record(q) &&
        exact(q, [
          "id",
          "version",
          "title",
          "question",
          "score",
          ...(Object.hasOwn(q, "note") ? ["note"] : []),
        ]) &&
        (!Object.hasOwn(q, "note") || typeof q.note === "string") &&
        [q.id, q.version, q.title, q.question].every(
          (text) => typeof text === "string",
        ) &&
        (q.score === null ||
          (integer(q.score) && q.score >= 1 && q.score <= 5)),
    ) &&
    Array.isArray(value.reports) &&
    value.reports.every(
      (report) =>
        record(report) &&
        exact(report, [
          "id",
          "title",
          "state",
          "credit",
          "updatedAt",
          "fixedVersion",
          "notice",
        ]) &&
        [report.id, report.title, report.state].every(
          (text) => typeof text === "string",
        ) &&
        typeof report.credit === "boolean" &&
        reportStates.some((state) => state === report.state) &&
        typeof report.notice === "boolean" &&
        (report.updatedAt === null || typeof report.updatedAt === "string") &&
        (report.fixedVersion === null ||
          typeof report.fixedVersion === "string"),
    )
  );
}

function isScreenshots(value: unknown): boolean {
  return (
    Array.isArray(value) &&
    value.length <= reportScreenshotLimits.count &&
    value.every(
      (s) =>
        record(s) &&
        exact(s, ["id", "jpeg", "width", "height", "byteSize"]) &&
        isReportPreviewId(s.id) &&
        typeof s.jpeg === "string" &&
        s.jpeg.length <= reportScreenshotLimits.jpeg &&
        /^[A-Za-z0-9+/=]*$/.test(s.jpeg) &&
        integer(s.width) &&
        s.width >= 1 &&
        s.width <= reportScreenshotLimits.side &&
        integer(s.height) &&
        s.height >= 1 &&
        s.height <= reportScreenshotLimits.side &&
        integer(s.byteSize) &&
        s.byteSize >= 1 &&
        s.byteSize <= reportScreenshotLimits.bytes,
    )
  );
}
export function isReportPreview(
  value: unknown,
  isLog: (value: unknown) => boolean,
): boolean {
  return (
    record(value) &&
    exact(value, [
      "id",
      "digest",
      "fields",
      "appVersion",
      "osVersion",
      "channel",
      "retry",
      "screenshots",
      "kind",
      "log",
    ]) &&
    ["", "bug", "idea"].some((kind) => kind === value.kind) &&
    (value.log === null || isLog(value.log)) &&
    [
      value.id,
      value.digest,
      value.appVersion,
      value.osVersion,
      value.channel,
    ].every((text) => typeof text === "string") &&
    isReportFields(value.fields) &&
    isReportPreviewId(value.id) &&
    isReportPreviewId(value.digest) &&
    typeof value.retry === "boolean" &&
    isScreenshots(value.screenshots) &&
    (reportScreenshotsAvailable ||
      (Array.isArray(value.screenshots) && value.screenshots.length === 0))
  );
}
export function isReportReceipt(value: unknown): boolean {
  return (
    record(value) &&
    exact(value, ["id", "state", "createdAt", "draftState"]) &&
    [value.id, value.state, value.createdAt].every(
      (text) => typeof text === "string",
    ) &&
    ((value.state === reportReceiptStates[0] && isTestingId(value.id)) ||
      (value.state === reportReceiptStates[1] &&
        typeof value.id === "string" &&
        value.id.startsWith(reportReceiptLegacyPrefix) &&
        isReportPreviewId(value.id.slice(reportReceiptLegacyPrefix.length)))) &&
    reportDraftStates.some((state) => state === value.draftState)
  );
}
