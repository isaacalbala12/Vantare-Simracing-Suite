import { type ReactNode, useEffect, useRef, useState } from "react";
import { SectionRailSlot, SectionTabsSlot } from "../app/SectionChrome";
import { Glyph, type GlyphName } from "../assets/icons/Glyph";
import { Icon, type IconName } from "../assets/icons/Icon";
import { shellText } from "../i18n/shell.es";
import { IconButton } from "./Button";
import { Segmented } from "./Forms";
import { TrackedCaps } from "./TrackedCaps";
import "./kit/kit.css";
import "./frame.css";
/** Barra de arriba: menú, atrás y adelante; estado, campana y ventana. */
export function TitleBar({
  navigation,
  status,
  actions,
  controls,
}: {
  navigation?: ReactNode;
  status?: ReactNode;
  actions?: ReactNode;
  controls?: ReactNode;
}) {
  return (
    <header className="h v-titlebar">
      {navigation && <div className="v-titlebar-navigation">{navigation}</div>}
      <div className="v-titlebar-actions">
        {status}
        {actions}
      </div>
      {controls && <span className="v-titlebar-line" aria-hidden="true" />}
      {controls}
    </header>
  );
}
/** Estado corto de la barra. El punto lleno es «sí»; hueco, «no». */
export function StatusMark({
  label,
  on,
  icon,
}: {
  label: string;
  on?: boolean;
  icon?: GlyphName;
}) {
  return (
    <span role="status" className="v-simulator-pill" data-on={on || undefined}>
      {icon ? <Glyph name={icon} size={14} /> : <i aria-hidden="true" />}
      {label}
    </span>
  );
}
export interface NavItem {
  id: string;
  label: string;
  glyph: GlyphName;
  /** Motivo por el que no se abre; se dice al pasar por encima. */
  locked?: string;
  /** Cosas que te necesitan en esa sección. */
  count?: number;
}
function NavButton({
  item,
  active,
  collapsed,
  tabIndex,
  onFocus,
  onSelect,
  children,
}: {
  item: NavItem;
  active: boolean;
  collapsed: boolean;
  tabIndex?: number;
  onFocus?: () => void;
  onSelect: (id: string) => void;
  children?: ReactNode;
}) {
  return (
    <button
      type="button"
      className="v-nav-item"
      data-nav={item.id}
      aria-current={active ? "page" : undefined}
      aria-label={
        collapsed
          ? [item.label, item.count].filter(Boolean).join(" ")
          : undefined
      }
      aria-disabled={item.locked ? true : undefined}
      title={item.locked ?? (collapsed ? item.label : undefined)}
      tabIndex={tabIndex}
      onFocus={onFocus}
      onClick={() => {
        if (!item.locked) onSelect(item.id);
      }}
    >
      {children ?? <Glyph name={item.glyph} />}
      {!collapsed && <span className="v-nav-name">{item.label}</span>}
      {item.count ? " " : null}
      {!collapsed && item.locked && <Glyph name="lock" size={13} />}
      {!!item.count && <span className="v-nav-count">{item.count}</span>}
    </button>
  );
}
export function Sidebar({
  label,
  items,
  footer,
  active,
  collapsed,
  onSelect,
  search,
  profiles,
  launch,
  account,
}: {
  label: string;
  items: NavItem[];
  footer: NavItem[];
  active: string;
  collapsed: boolean;
  onSelect: (id: string) => void;
  search: { label: string; shortcut: string; run: () => void };
  profiles?: ReactNode;
  launch?: ReactNode;
  account: { label: string; name: string; plan: string; avatar: ReactNode };
}) {
  const nav = useRef<HTMLElement>(null);
  const ids = items.map((item) => item.id);
  const [cursor, setCursor] = useState({ active, id: active });
  const focused =
    cursor.active === active && ids.includes(cursor.id)
      ? cursor.id
      : ids.includes(active)
        ? active
        : ids[0];
  // Un solo salto de tabulador para las secciones; dentro, con las flechas.
  function navigate(event: React.KeyboardEvent<HTMLElement>) {
    if (!["ArrowDown", "ArrowUp", "Home", "End"].includes(event.key)) return;
    const buttons = Array.from(
      nav.current?.querySelectorAll<HTMLButtonElement>(
        ".v-nav-sections > [data-nav]",
      ) ?? [],
    );
    const index = buttons.indexOf(event.target as HTMLButtonElement);
    if (index < 0) return;
    event.preventDefault();
    const next =
      event.key === "Home"
        ? 0
        : event.key === "End"
          ? buttons.length - 1
          : (index + (event.key === "ArrowDown" ? 1 : -1) + buttons.length) %
            buttons.length;
    const target = buttons[next];
    if (target) {
      setCursor({ active, id: target.dataset.nav ?? active });
      target.focus();
    }
  }
  return (
    <nav
      aria-label={label}
      className={`h v-sidebar${collapsed ? " v-sidebar--collapsed" : ""}`}
      ref={nav}
      onKeyDown={navigate}
    >
      <div className="v-nav-sections">
        {items.map((item) => (
          <NavButton
            key={item.id}
            item={item}
            active={active === item.id}
            collapsed={collapsed}
            tabIndex={focused === item.id ? 0 : -1}
            onFocus={() => setCursor({ active, id: item.id })}
            onSelect={onSelect}
          />
        ))}
      </div>
      <hr />
      <button
        type="button"
        className="v-nav-item"
        data-command-trigger=""
        aria-label={collapsed ? search.label : undefined}
        title={collapsed ? `${search.label} (${search.shortcut})` : undefined}
        aria-haspopup="dialog"
        onClick={search.run}
      >
        <Glyph name="search" />
        {!collapsed && (
          <>
            <span className="v-nav-name">{search.label}</span>{" "}
            <kbd>{search.shortcut}</kbd>
          </>
        )}
      </button>
      <hr />
      {!collapsed && profiles}
      <div className="v-sidebar-footer">
        {launch}
        {footer.map((item) => (
          <NavButton
            key={item.id}
            item={item}
            active={active === item.id}
            collapsed={collapsed}
            onSelect={onSelect}
          />
        ))}
        <button
          type="button"
          className="v-nav-item v-account-link"
          data-nav="account"
          aria-current={active === "account" ? "page" : undefined}
          aria-label={collapsed ? account.label : undefined}
          onClick={() => onSelect("account")}
        >
          <span aria-hidden={!collapsed}>{account.avatar}</span>
          {!collapsed && (
            <>
              <span className="v-nav-name">{account.name}</span>{" "}
              <small>{account.plan}</small>
            </>
          )}
        </button>
      </div>
    </nav>
  );
}
/** Perfiles del menú: pulsar uno lo abre en el Lanzador. */
export function SidebarProfiles({
  label,
  add,
  profiles,
  selected,
}: {
  label: string;
  add: { label: string; run: () => void };
  profiles: {
    id: string;
    name: string;
    label: string;
    favorite?: string;
    /** Color del icono: el de la aplicación que manda en el Lanzador. */
    tint?: string;
    open: () => void;
  }[];
  selected?: string;
}) {
  const { list, more } = useMoreProfiles();
  return (
    <section
      className="v-sidebar-profiles"
      aria-label={label}
      data-more={more.below ? "true" : undefined}
      data-more-above={more.above ? "true" : undefined}
    >
      <div className="v-nav-heading">
        <span>{label}</span>
        <IconButton
          size="sm"
          variant="ghost"
          label={add.label}
          onClick={add.run}
        >
          <Glyph name="plus" size={15} />
        </IconButton>
      </div>
      <div className="v-sidebar-profile-list" ref={list}>
        {profiles.map((profile) => (
          <button
            type="button"
            className="v-nav-item v-sidebar-profile"
            key={profile.id}
            aria-label={profile.label}
            data-on={selected === profile.id || undefined}
            title={profile.name}
            onClick={profile.open}
          >
            <span className="v-sidebar-profile-icon" data-tint={profile.tint}>
              <Glyph name="rocket" size={15} />
            </span>
            <span className="v-nav-name">{profile.name}</span>
            {profile.favorite && (
              <span className="v-nav-star" title={profile.favorite}>
                <Glyph name="star" size={13} />
              </span>
            )}
          </button>
        ))}
      </div>
    </section>
  );
}
/**
 * Avisos de «hay más» de la lista de perfiles: `below` mientras se pueda bajar,
 * `above` cuando ya no se está arriba (issue 2649). Mide después de pintar.
 */
function useMoreProfiles() {
  const list = useRef<HTMLDivElement>(null);
  const [more, setMore] = useState({ above: false, below: false });
  useEffect(() => {
    const node = list.current;
    if (!node) return;
    const update = () => {
      const above = node.scrollTop > 1;
      const below = node.scrollHeight - node.scrollTop - node.clientHeight > 1;
      setMore((current) =>
        current.above === above && current.below === below
          ? current
          : { above, below },
      );
    };
    update();
    node.addEventListener("scroll", update, { passive: true });
    // jsdom (pruebas) no tiene ResizeObserver; el Hub sí.
    const observer =
      typeof ResizeObserver === "undefined"
        ? undefined
        : new ResizeObserver(update);
    observer?.observe(node);
    for (const child of Array.from(node.children)) observer?.observe(child);
    window.addEventListener("resize", update);
    return () => {
      node.removeEventListener("scroll", update);
      window.removeEventListener("resize", update);
      observer?.disconnect();
    };
  });
  return { list, more };
}
/** Selector provisional entre pantallas que ya son de la misma sección. */
export function SiblingSwitch({
  label,
  value,
  options,
  onChange,
}: {
  label: string;
  value: string;
  options: { value: string; label: string }[];
  onChange: (value: string) => void;
}) {
  return (
    <div className="h v-siblings">
      <Segmented
        label={label}
        value={value}
        options={options}
        onChange={onChange}
      />
    </div>
  );
}
/** Lo de arriba del panel: apartados y pestañas de la sección. Sin nada, no ocupa. */
export function SectionBar({ siblings }: { siblings?: ReactNode }) {
  return (
    <section className="v-section-bar" aria-label={shellText.sectionTabs}>
      {siblings}
      <SectionTabsSlot />
    </section>
  );
}
export function ContextRail({
  label,
  collapsed,
  onToggle,
  toggleLabel,
  children,
}: {
  label: string;
  collapsed: boolean;
  onToggle: () => void;
  toggleLabel: string;
  children: ReactNode;
}) {
  return (
    <aside
      aria-label={label}
      className={`v-context${collapsed ? " v-context--collapsed" : ""}`}
    >
      {collapsed && (
        <IconButton
          label={toggleLabel}
          variant="ghost"
          onClick={onToggle}
          aria-expanded={!collapsed}
        >
          <Icon name="v-side" />
        </IconButton>
      )}
      {!collapsed && <SectionRailSlot fallback={children} />}
    </aside>
  );
}
export function PageHeader({
  title,
  description,
  actions,
}: {
  title: string;
  description?: string;
  actions?: ReactNode;
}) {
  return (
    <div className="v-page-header">
      <div>
        <h1 tabIndex={-1}>{title}</h1>
        {description && <p className="v-muted">{description}</p>}
      </div>
      {actions}
    </div>
  );
}
export function SectionPageHeader({
  title,
  description,
  search,
}: {
  title: string;
  description?: string;
  search?: ReactNode;
}) {
  return (
    <div className="v-settings-heading">
      <PageHeader title={title} description={description} />
      {search && <div className="v-settings-search">{search}</div>}
    </div>
  );
}
export function StatusAnnouncement({ children }: { children: ReactNode }) {
  return (
    <p className="v-sr-only" role="status" aria-live="polite">
      {children}
    </p>
  );
}
export { CommandPalette } from "./CommandPalette";

export function RailBlock({
  title,
  icon,
  children,
}: {
  title: string;
  icon: IconName;
  children: ReactNode;
}) {
  return (
    <section className="v-rail-block">
      <h2>
        <Icon name={icon} />
        <TrackedCaps>{title}</TrackedCaps>
      </h2>
      <div className="v-rail-block-body">{children}</div>
    </section>
  );
}
export function RailVersion({ children }: { children: ReactNode }) {
  return <strong className="v-rail-version">{children}</strong>;
}
export function RailShortcut({
  label,
  children,
}: {
  label: string;
  children: ReactNode;
}) {
  return (
    <div className="v-rail-shortcut">
      <span>{label}</span>
      {children}
    </div>
  );
}
