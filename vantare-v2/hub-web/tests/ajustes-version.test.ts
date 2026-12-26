// @vitest-environment jsdom
import { mkdir, mkdtemp, readFile, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { afterEach, beforeEach, expect, it } from "vitest";
import catalog from "../../core-go/internal/hubhost/updates/customer-news.json";
import { versionRequest } from "../src/main/version-info";
import { ajustesIndex } from "../src/renderer/i18n/ajustes.es";
import { newsDates } from "../src/renderer/i18n/news-dates";
import {
  hubShortcut,
  resetsZoom,
  setChord,
} from "../src/renderer/ui/hub-shortcuts";

let root = "";
beforeEach(async () => {
  root = await mkdtemp(join(tmpdir(), "version-"));
});
afterEach(() => rm(root, { recursive: true, force: true }));

it("has a date for every release note that ships", () => {
  expect(
    catalog.map((note) => note.tag).filter((tag) => !newsDates[tag]),
  ).toEqual([]);
});

it("knows nothing about a copy that is not installed", async () => {
  expect(await versionRequest({ op: "info" }, undefined, "x")).toBeNull();
  expect(await versionRequest({ op: "info" }, "relativa", "x")).toBeNull();
});

it("tells since when, the last search and how much has been downloaded", async () => {
  const sha = "a".repeat(64);
  await mkdir(join(root, "generations", "g1", "bin"), { recursive: true });
  await mkdir(join(root, "staging"));
  await writeFile(
    join(root, "update-progress.json"),
    JSON.stringify({
      schema: 1,
      state: "downloading",
      version: "0.0.990",
      total: 10,
      sha256: sha,
      checkedAt: 1234,
    }),
  );
  await writeFile(join(root, "staging", `${sha}.download`), "1234");
  const info = await versionRequest(
    { op: "info" },
    root,
    join(root, "generations", "g1", "bin", "Vantare.exe"),
  );
  expect(info).toMatchObject({
    state: "downloading",
    version: "0.0.990",
    total: 10,
    done: 4,
    checkedAt: 1234,
  });
  expect(info?.since).toBeGreaterThan(0);
});

it("asks the launcher to search or download", async () => {
  for (const op of ["search", "download"] as const) {
    // Fuera de una instalación no hay «desde», y sin progreso no hay más.
    expect(await versionRequest({ op }, root, process.execPath)).toEqual({});
    expect(
      JSON.parse(await readFile(join(root, "update-request.json"), "utf8")),
    ).toEqual({ action: op });
  }
});

it("has one search entry for each row", () => {
  const ids = ajustesIndex.map((item) => `${item.page}:${item.row}`);
  expect(new Set(ids).size).toBe(ids.length);
});

it("fires a shortcut with Shift and a number, whose character is another", () => {
  const chord = { key: "1", ctrl: true, alt: false, shift: true };
  setChord("launch", chord);
  try {
    const event = {
      key: "!",
      code: "Digit1",
      ctrlKey: true,
      altKey: false,
      metaKey: false,
      shiftKey: true,
      repeat: false,
      isComposing: false,
      getModifierState: () => false,
    } as unknown as KeyboardEvent;
    expect(hubShortcut(event)).toBe("launch");
  } finally {
    setChord("launch");
  }
});

it("does not let a shortcut take the key that resets the size", () => {
  const chord = { ctrl: true, alt: false, shift: false };
  expect(resetsZoom({ ...chord, key: "0" })).toBe(true);
  expect(resetsZoom({ ...chord, alt: true, key: "0" })).toBe(false);
  expect(resetsZoom({ ...chord, key: "9" })).toBe(false);
});
