import { createContext, type ReactNode, useContext, useState } from "react";
import { useStore } from "zustand";
import { createStore } from "zustand/vanilla";
import type { Section } from "./sections";

export type { Section } from "./sections";

interface UiState {
  section: Section;
  /** Secciones visitadas, para Atrás y Adelante. */
  history: readonly Section[];
  position: number;
  back: () => void;
  forward: () => void;
  /** Salida que debe abrir el Calendario al entrar (ficha). */
  raceRequested?: { id: string; at?: number };
  openRace: (id: string, at?: number) => void;
  consumeRace: () => void;
  /** Apartado que debe enseñar Ajustes, también si ya está abierto. */
  settingsRequested?: string;
  /** Fila a la que hay que llegar, pedida desde el buscador. */
  settingsRow?: string;
  openSettings: (tab: string, row?: string) => void;
  consumeSettings: () => void;
  consumeRow: () => void;
  studioLastSelected: string | null;
  rememberStudio: (id: string) => void;
  sidebarCollapsed: boolean;
  canvasSidebarPrevious: boolean | null;
  canvasSidebar: (active: boolean) => void;
  studioListCollapsed: boolean;
  toggleStudioList: () => void;
  railCollapsed: boolean;
  acknowledgedAnalysisPrune?: string;
  acknowledgeAnalysisPrune: (key: string) => void;
  commandsOpen: boolean;
  noticesOpen: boolean;
  testingReportsRequested: boolean;
  consumeTestingReports: () => void;
  navigate: (section: Section, target?: "reports") => void;
  toggleSidebar: () => void;
  toggleRail: () => void;
  commands: (open: boolean) => void;
  notices: (open: boolean) => void;
}
const historyLimit = 50;
function visit(state: UiState, section: Section) {
  if (state.section === section) return {};
  const history = [
    ...state.history.slice(0, state.position + 1),
    section,
  ].slice(-historyLimit);
  return { section, history, position: history.length - 1 };
}
function move(state: UiState, by: -1 | 1) {
  const position = state.position + by;
  const section = state.history[position];
  return section ? { section, position, commandsOpen: false } : {};
}
export function createUi() {
  return createStore<UiState>((set) => ({
    section: "home",
    history: ["home"],
    position: 0,
    back: () => set((state) => move(state, -1)),
    forward: () => set((state) => move(state, 1)),
    openRace: (id, at) =>
      set((state) => ({
        ...visit(state, "calendar"),
        commandsOpen: false,
        raceRequested: { id, at },
      })),
    consumeRace: () => set({ raceRequested: undefined }),
    openSettings: (tab, settingsRow) =>
      set((state) =>
        // Cuenta es una pantalla propia, aunque viva en el menú de Ajustes.
        tab === "account"
          ? { ...visit(state, "account"), commandsOpen: false }
          : {
              ...visit(state, "settings"),
              commandsOpen: false,
              // Actualizaciones y Diagnóstico son ahora una sola página.
              settingsRequested:
                tab === "updates" || tab === "diagnostics" ? "help" : tab,
              settingsRow,
            },
      ),
    consumeSettings: () => set({ settingsRequested: undefined }),
    consumeRow: () => set({ settingsRow: undefined }),
    studioLastSelected: null,
    rememberStudio: (studioLastSelected) => set({ studioLastSelected }),
    // El menú lleva los nombres a la vista; se pliega solo si la persona quiere.
    sidebarCollapsed: false,
    canvasSidebarPrevious: null,
    studioListCollapsed: false,
    toggleStudioList: () =>
      set((s) => ({ studioListCollapsed: !s.studioListCollapsed })),
    canvasSidebar: (active) =>
      set((s) =>
        active
          ? s.canvasSidebarPrevious !== null
            ? s
            : {
                canvasSidebarPrevious: s.sidebarCollapsed,
                sidebarCollapsed: true,
              }
          : s.canvasSidebarPrevious !== null
            ? {
                sidebarCollapsed: s.canvasSidebarPrevious,
                canvasSidebarPrevious: null,
              }
            : s,
      ),
    railCollapsed: false,
    acknowledgeAnalysisPrune: (acknowledgedAnalysisPrune) =>
      set({ acknowledgedAnalysisPrune }),
    commandsOpen: false,
    noticesOpen: false,
    testingReportsRequested: false,
    consumeTestingReports: () => set({ testingReportsRequested: false }),
    navigate: (section, target) =>
      set((state) => ({
        ...visit(state, section),
        commandsOpen: false,
        testingReportsRequested: section === "testing" && target === "reports",
      })),
    toggleSidebar: () =>
      set((state) => ({ sidebarCollapsed: !state.sidebarCollapsed })),
    toggleRail: () => set((state) => ({ railCollapsed: !state.railCollapsed })),
    commands: (commandsOpen) => set({ commandsOpen }),
    notices: (noticesOpen) => set({ noticesOpen }),
  }));
}
const Context = createContext<ReturnType<typeof createUi> | undefined>(
  undefined,
);
export function UiProvider({ children }: { children: ReactNode }) {
  const [store] = useState(createUi);
  return <Context.Provider value={store}>{children}</Context.Provider>;
}
export function useUi<T>(selector: (state: UiState) => T): T {
  const store = useContext(Context);
  if (!store) throw new Error("UI provider missing");
  return useStore(store, selector);
}
