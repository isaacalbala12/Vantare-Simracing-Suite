import { useQuery } from "@tanstack/react-query";
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { studioAddKinds } from "../../../contract/generated/studio";
import { coreKey, offline } from "../../app/Host";
import { useKept } from "../../app/kept";
import { useUi } from "../../app/UiState";
import { hubKeys } from "../../ui/hub-shortcuts";
import { usePlace } from "./place";
import { initialStudioSelection } from "./selection";
import { useStudio } from "./state";

export function useStudioFocus() {
  const state = useStudio();
  const { view } = state;
  const root = useRef<HTMLDivElement>(null);
  const lastAdded = useRef<string | undefined>(undefined);
  const remembered = useUi((value) => value.studioLastSelected);
  const remember = useUi((value) => value.rememberStudio);
  const [catalogOpen, setCatalogOpen] = useState(false);
  useEffect(() => {
    if (!state.canvasMode) setCatalogOpen(false);
  }, [state.canvasMode]);
  const [filter, setFilter] = useKept<"all" | "visible" | "hidden">(
    "studio.filter",
    "all",
  );
  const [focusReload, setFocusReload] = useState(false);
  const activeFilter = (view?.instances.length ?? 0) >= 9 ? filter : "all";
  const items = (view?.instances ?? []).filter(
    (item) =>
      activeFilter === "all" || item.visible === (activeFilter === "visible"),
  );
  const initial = view ? initialStudioSelection(view, remembered) : null;
  const selected =
    view?.instances.find((item) => item.id === state.selected) ??
    view?.instances.find((item) => item.id === initial);
  const select = (id: string) => {
    state.setSelected(id);
    remember(id);
  };
  const row = (id: string) =>
    Array.from(
      root.current?.querySelectorAll<HTMLButtonElement>("[data-widget]") ?? [],
    ).find((node) => node.dataset.widget === id);
  const focusOptions = () =>
    root.current
      ?.querySelector<HTMLElement>(
        state.canvasMode
          ? '[data-canvas-selected="true"] [data-canvas-move]'
          : '.v-studio-temporary [role="tab"][aria-selected="true"]',
      )
      ?.focus();
  const core =
    useQuery({
      queryKey: coreKey,
      queryFn: async () => offline,
      enabled: false,
      subscribed: state.canvasMode,
    }).data ?? offline;
  const { placing } = usePlace();
  const canvasReadOnly =
    state.canvasMode &&
    (placing ||
      core.live ||
      core.rights !== "connected" ||
      !core.access.verified ||
      state.needsRead);
  const blocked =
    view?.state !== "ready" || view.plan === "unverified" || canvasReadOnly;
  const reload = async () => {
    if (state.pending) return;
    const value = await state.execute({ method: "studio.get" });
    if (value) setFilter("all");
    if (root.current) setFocusReload(true);
  };
  const count = view?.instances.length;
  useEffect(() => {
    if (count !== undefined && count < 9) setFilter("all");
  }, [count, setFilter]);
  useLayoutEffect(() => {
    const target = state.focusAfter.current;
    if (
      target &&
      !state.removing &&
      !items.some((item) => item.id === target.id)
    ) {
      const next = items[Math.min(target.index, items.length - 1)];
      if (next) {
        if (!view?.instances.some((item) => item.id === state.selected))
          select(next.id);
        row(next.id)?.focus();
      } else
        root.current?.querySelector<HTMLElement>("[data-add-widget]")?.focus();
      state.focusAfter.current = undefined;
    } else if (
      selected &&
      !view?.instances.some((item) => item.id === state.selected)
    )
      select(selected.id);
    const added = state.added;
    if (
      added &&
      added.revision === view?.revision &&
      lastAdded.current !== added.revision
    ) {
      // Reveal the added row before selecting and focusing its mounted button.
      if (activeFilter !== "all") {
        setFilter("all");
        return;
      }
      lastAdded.current = added.revision;
      setCatalogOpen(false);
      select(added.id);
      row(added.id)?.focus();
      row(added.id)?.scrollIntoView?.({ block: "nearest" });
    }
    if (focusReload && !state.pending) {
      // After React committed the new view: a protected empty list has no
      // enabled Add button, so the list itself is the stable fallback.
      const target = view
        ? ((selected && row(selected.id)) ??
          root.current?.querySelector<HTMLElement>(
            ".v-studio-list [data-widget]",
          ) ??
          root.current?.querySelector<HTMLElement>(".v-studio-list") ??
          root.current?.querySelector<HTMLElement>(".v-studio-unavailable"))
        : root.current?.querySelector<HTMLElement>("[data-studio-reload]");
      target?.focus();
      setFocusReload(false);
    }
  });
  useEffect(() => {
    const key = (event: KeyboardEvent) => {
      if (
        !view ||
        blocked ||
        state.pending ||
        event.defaultPrevented ||
        event.repeat ||
        event.isComposing ||
        event.altKey ||
        event.getModifierState("AltGraph") ||
        document.querySelector('[role="dialog"],[role="alertdialog"]') ||
        (event.target instanceof Element &&
          event.target.closest(
            'input,textarea,select,[contenteditable]:not([contenteditable="false"]),[role="textbox"],[role="combobox"],[role="menu"]',
          ))
      )
        return;
      if (event.ctrlKey === event.metaKey) return;
      const key = event.key.toLowerCase();
      if (key === hubKeys.duplicate && event.ctrlKey && !event.shiftKey) {
        const target =
          event.target instanceof HTMLButtonElement ? event.target : null;
        if (
          selected &&
          !selected.locked &&
          studioAddKinds.some((kind) => kind === selected.kind) &&
          target &&
          target.dataset.widget === selected.id &&
          root.current?.contains(target) &&
          !target.closest("[inert]") &&
          !document.querySelector("[role=menu]")
        ) {
          event.preventDefault();
          void state.execute({
            method: "studio.duplicate",
            id: selected.id,
            baseRevision: view.revision,
          });
        }
        return;
      }
      const redo =
        (key === hubKeys.redo && !event.shiftKey) ||
        (key === hubKeys.undo && event.shiftKey);
      if (key !== hubKeys.undo && !redo) return;
      event.preventDefault();
      if (redo ? view.canRedo : view.canUndo)
        void state.execute({
          method: redo ? "studio.redo" : "studio.undo",
          baseRevision: view.revision,
        });
    };
    window.addEventListener("keydown", key);
    return () => window.removeEventListener("keydown", key);
  }, [view, selected, state.execute, blocked, state.pending]);
  const toggle = (id: string) => {
    const item = view?.instances.find((item) => item.id === id);
    if (!view || !item || item.locked || blocked || state.pending) return;
    if (activeFilter !== "all")
      state.focusAfter.current = {
        id,
        index: items.findIndex((value) => value.id === id),
      };
    void state
      .execute({
        method: "studio.visibility",
        id,
        visible: !item.visible,
        baseRevision: view.revision,
      })
      .then((value) => {
        if (!value) state.focusAfter.current = undefined;
      });
  };
  const move = (index: number, key: string) => {
    const next =
      key === "Home"
        ? 0
        : key === "End"
          ? items.length - 1
          : key === "ArrowDown"
            ? Math.min(index + 1, items.length - 1)
            : key === "ArrowUp"
              ? Math.max(index - 1, 0)
              : -1;
    if (next < 0 || !items[next]) return false;
    select(items[next].id);
    row(items[next].id)?.focus();
    return true;
  };
  return {
    state,
    root,
    items,
    selected,
    select,
    toggle,
    move,
    focusOptions,
    filter: activeFilter,
    setFilter,
    catalogOpen,
    setCatalogOpen,
    blocked,
    canvasReadOnly,
    reload,
  };
}
