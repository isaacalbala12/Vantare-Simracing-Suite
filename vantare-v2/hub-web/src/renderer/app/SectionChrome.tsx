import { Tabs } from "@base-ui/react/tabs";
import {
  createContext,
  type Dispatch,
  Fragment,
  type ReactNode,
  type SetStateAction,
  useContext,
  useLayoutEffect,
  useMemo,
  useState,
} from "react";
import { createPortal } from "react-dom";
import { Glyph, type GlyphName } from "../assets/icons/Glyph";
import { shellText } from "../i18n/shell.es";
import { IconButton } from "../ui/Button";
import { SlidingMark } from "../ui/SlidingMark";

export interface SectionTab {
  id: string;
  etiqueta: string;
  visible: boolean;
  ariaDisabled?: boolean;
  description?: string;
  /** Al pulsarla ya elegida abre su panel flotante. */
  flyout?: boolean;
}
/** Icono de cada apartado; sin él, solo el nombre. */
export const sectionIcons: Record<string, GlyphName> = {
  upcoming: "clock",
  calendar: "calendar",
  mine: "flag",
  events: "signpost",
  recent: "clock",
  profiles: "folder",
  applications: "sliders-horizontal",
  studio: "layers",
  workshop: "pencil",
  plan: "route",
  data: "chart-line",
  live: "play",
  account: "user",
  general: "sliders-horizontal",
  appearance: "eye",
  performance: "gauge",
  shortcuts: "keyboard",
  privacy: "shield",
  help: "circle-help",
  circuit: "route",
  board: "clipboard-check",
  season: "calendar",
  summary: "layers",
  reports: "triangle-alert",
  questionnaires: "clipboard-check",
  community: "headphones",
  triage: "check",
  recordings: "folder",
  laps: "clock",
  compare: "chart-line",
  map: "route",
  voice: "headphones",
  said: "clock",
};

const Context = createContext<
  | {
      tabs: HTMLDivElement | null;
      rail: HTMLDivElement | null;
      railActive: boolean;
      railHidden: boolean;
      setTabs: (node: HTMLDivElement | null) => void;
      setRail: (node: HTMLDivElement | null) => void;
      setRailActive: (active: boolean) => void;
      setRailHidden: (hidden: boolean) => void;
      flyout: string | undefined;
      setFlyout: Dispatch<SetStateAction<string | undefined>>;
    }
  | undefined
>(undefined);

export function SectionChromeProvider({ children }: { children: ReactNode }) {
  const [tabs, setTabs] = useState<HTMLDivElement | null>(null);
  const [rail, setRail] = useState<HTMLDivElement | null>(null);
  const [railActive, setRailActive] = useState(false);
  const [railHidden, setRailHidden] = useState(false);
  const [flyout, setFlyout] = useState<string>();
  const value = useMemo(
    () => ({
      tabs,
      rail,
      railActive,
      railHidden,
      setTabs,
      setRail,
      setRailActive,
      setRailHidden,
      flyout,
      setFlyout,
    }),
    [tabs, rail, railActive, railHidden, flyout],
  );
  return <Context.Provider value={value}>{children}</Context.Provider>;
}
function useChrome() {
  const value = useContext(Context);
  if (!value) throw new Error("SectionChrome requires the Hub frame");
  return value;
}
/** Portals preserve the screen's providers and state across the three frame areas. */
export function SectionChrome({
  title,
  tabs,
  activeTab,
  onTabChange,
  rail,
}: {
  title?: string;
  tabs?: readonly SectionTab[];
  activeTab?: string;
  onTabChange?: (id: string) => void;
  rail?: ReactNode;
}) {
  const targets = useChrome();
  const hidden = rail === false;
  const active = rail !== undefined && rail !== null && !hidden;
  const setActive = targets.setRailActive;
  const setHidden = targets.setRailHidden;
  useLayoutEffect(() => {
    setActive(active);
    setHidden(hidden);
    return () => {
      setActive(false);
      setHidden(false);
    };
  }, [active, hidden, setActive, setHidden]);
  const visibleTabs = tabs?.filter((tab) => tab.visible) ?? [];
  const { setFlyout } = targets;
  // Cambiar de pestaña cierra el panel, salvo que sea la que lo abre.
  useLayoutEffect(
    () => setFlyout((current) => (current === activeTab ? current : undefined)),
    [activeTab, setFlyout],
  );
  return (
    <>
      {targets.tabs && visibleTabs.length
        ? createPortal(
            <Tabs.Root
              value={activeTab}
              onValueChange={(value) => {
                if (
                  typeof value === "string" &&
                  !visibleTabs.find((tab) => tab.id === value)?.ariaDisabled
                )
                  onTabChange?.(value);
              }}
              className="v-section-tabs"
              orientation="vertical"
            >
              <Tabs.List
                activateOnFocus
                className="v-section-tab-list"
                aria-label={title ?? shellText.sectionTabs}
              >
                {visibleTabs.map((tab) => {
                  const icon = sectionIcons[tab.id];
                  return (
                    <Fragment key={tab.id}>
                      <Tabs.Tab
                        aria-disabled={tab.ariaDisabled || undefined}
                        aria-describedby={
                          tab.description
                            ? `${sectionTabId(tab.id)}-description`
                            : undefined
                        }
                        aria-haspopup={tab.flyout ? "dialog" : undefined}
                        aria-expanded={
                          tab.flyout ? targets.flyout === tab.id : undefined
                        }
                        title={tab.description}
                        value={tab.id}
                        data-tab-id={tab.id}
                        data-flyout-trigger={tab.flyout ? tab.id : undefined}
                        className="v-section-tab"
                        id={sectionTabId(tab.id)}
                        aria-controls={
                          activeTab === tab.id
                            ? sectionPanelId(tab.id)
                            : undefined
                        }
                        onClick={() => {
                          if (tab.flyout)
                            targets.setFlyout(
                              targets.flyout === tab.id ? undefined : tab.id,
                            );
                        }}
                      >
                        {icon && <Glyph name={icon} />}
                        <span className="v-nav-name">{tab.etiqueta}</span>
                        {tab.flyout && <Glyph name="chevron-right" size={15} />}
                      </Tabs.Tab>
                      {tab.description && (
                        <span
                          className="v-sr-only"
                          id={`${sectionTabId(tab.id)}-description`}
                        >
                          {tab.description}
                        </span>
                      )}
                    </Fragment>
                  );
                })}
                <SlidingMark />
              </Tabs.List>
            </Tabs.Root>,
            targets.tabs,
          )
        : null}
      {targets.rail && rail ? createPortal(rail, targets.rail) : null}
    </>
  );
}
const sectionTabId = (id: string) =>
  `hub-section-tab-${encodeURIComponent(id)}`;
const sectionPanelId = (id: string) =>
  `hub-section-panel-${encodeURIComponent(id)}`;
export function SectionPanel({
  activeTab,
  children,
}: {
  activeTab: string;
  children: ReactNode;
}) {
  return (
    <section
      role="tabpanel"
      id={sectionPanelId(activeTab)}
      aria-labelledby={sectionTabId(activeTab)}
    >
      {children}
    </section>
  );
}
/** Botón de la columna de ayuda: solo si la pantalla abierta la usa. */
export function RailToggle({
  label,
  collapsed,
  onToggle,
}: {
  label: string;
  collapsed: boolean;
  onToggle: () => void;
}) {
  return useChrome().railHidden ? null : (
    <IconButton
      variant="ghost"
      label={label}
      aria-expanded={!collapsed}
      onClick={onToggle}
    >
      <Glyph name="panel-right" />
    </IconButton>
  );
}
export function SectionTabsSlot() {
  return <div className="v-section-tabs-slot" ref={useChrome().setTabs} />;
}
export function SectionRailSlot({ fallback }: { fallback: ReactNode }) {
  const chrome = useChrome();
  return (
    <>
      <div className="v-section-rail-slot" ref={chrome.setRail} />
      <div hidden={chrome.railActive}>{fallback}</div>
    </>
  );
}

/** Panel flotante que abre una pestaña: quién lo pinta lo cierra con `close`. */
export function useSectionFlyout(tab: string) {
  // Sin armazón (una pantalla suelta) no hay pestaña que lo abra.
  const chrome = useContext(Context);
  return {
    open: chrome?.flyout === tab,
    close: () => chrome?.setFlyout(undefined),
  };
}

/** The frame removes its rail only while the mounted screen explicitly opts out. */
export function SectionRailVisibility({ children }: { children: ReactNode }) {
  return useChrome().railHidden ? null : children;
}
