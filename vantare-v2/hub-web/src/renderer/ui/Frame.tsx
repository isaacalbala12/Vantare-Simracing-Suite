import { type ReactNode, useState } from "react";
import { SectionRailSlot, SectionTabsSlot } from "../app/SectionChrome";
import { Mark } from "../assets/brand/Mark";
import { Glyph, type GlyphName } from "../assets/icons/Glyph";
import { Icon, type IconName } from "../assets/icons/Icon";
import { IconButton } from "./Button";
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
      <Mark />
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
/** Apartado del menú de una sección que no sale de sus pestañas (Inicio). */
export interface MenuItem extends Omit<NavItem, "id"> {
  id: string;
  current?: boolean;
  /** Abre un panel flotante: identidad de ese panel y si está abierto. */
  flyout?: { id: string; open: boolean };
  run: () => void;
}
/** Flechas arriba y abajo, Inicio y Fin entre los botones de una lista. */
function arrows(event: React.KeyboardEvent<HTMLElement>, selector: string) {
  if (!["ArrowDown", "ArrowUp", "Home", "End"].includes(event.key)) return;
  const buttons = Array.from(
    event.currentTarget.querySelectorAll<HTMLButtonElement>(selector),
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
  buttons[next]?.focus();
}
function RailButton({
  item,
  active,
  tabIndex,
  expanded,
  onFocus,
  onSelect,
}: {
  item: NavItem;
  active: boolean;
  tabIndex?: number;
  expanded?: boolean;
  onFocus?: () => void;
  onSelect: (id: string) => void;
}) {
  return (
    <button
      type="button"
      className="v-nav-item"
      data-nav={item.id}
      aria-current={active ? "page" : undefined}
      aria-expanded={expanded}
      aria-label={[item.label, item.count].filter(Boolean).join(" ")}
      aria-disabled={item.locked ? true : undefined}
      title={item.locked ?? item.label}
      tabIndex={tabIndex}
      onFocus={onFocus}
      onClick={() => {
        if (!item.locked) onSelect(item.id);
      }}
    >
      <Glyph name={item.glyph} size={18} />
      {!!item.count && <span className="v-nav-count">{item.count}</span>}
    </button>
  );
}
interface Account {
  label: string;
  name: string;
  plan: string;
  avatar: ReactNode;
}
function AccountLink({
  account,
  active,
  folded,
  onSelect,
}: {
  account: Account;
  active: boolean;
  folded: boolean;
  onSelect: (id: string) => void;
}) {
  return (
    <button
      type="button"
      className="v-nav-item v-account-link"
      data-nav="account"
      aria-current={active ? "page" : undefined}
      aria-label={folded ? account.label : undefined}
      title={folded ? account.name : undefined}
      onClick={() => onSelect("account")}
    >
      <span aria-hidden={!folded}>{account.avatar}</span>
      {!folded && (
        <span className="v-account-text">
          <span className="v-nav-name">{account.name}</span>{" "}
          <small>{account.plan}</small>
        </span>
      )}
    </button>
  );
}
/** Tira de iconos y menú de la sección. Plegado, el menú se abre flotando. */
export function Sidebar({
  label,
  items,
  footer,
  active,
  current,
  collapsed,
  floating,
  onFloating,
  onSelect,
  search,
  title,
  entries,
  launch,
  account,
}: {
  label: string;
  items: NavItem[];
  footer: NavItem[];
  /** Icono marcado. */
  active: string;
  /** Pantalla abierta: la cuenta no tiene icono propio. */
  current: string;
  collapsed: boolean;
  floating: boolean;
  onFloating: (open: boolean) => void;
  onSelect: (id: string) => void;
  search: { label: string; shortcut: string; run: () => void };
  title: string;
  entries?: MenuItem[];
  launch?: (collapsed: boolean) => ReactNode;
  account: Account;
}) {
  const ids = items.map((item) => item.id);
  const [cursor, setCursor] = useState({ active, id: active });
  const focused =
    cursor.active === active && ids.includes(cursor.id)
      ? cursor.id
      : ids.includes(active)
        ? active
        : ids[0];
  function choose(id: string) {
    // Plegado, el icono de la sección abierta enseña sus apartados.
    if (collapsed && id === active) onFloating(!floating);
    else onSelect(id);
  }
  const shown = !collapsed || floating;
  return (
    <nav
      aria-label={label}
      className={`h v-sidebar${collapsed ? " v-sidebar--collapsed" : ""}`}
      data-floating={(collapsed && floating) || undefined}
    >
      <div
        className="v-rail"
        role="toolbar"
        aria-label={label}
        aria-orientation="vertical"
        onKeyDown={(event) => arrows(event, ".v-rail-sections > [data-nav]")}
      >
        <div className="v-rail-sections">
          {items.map((item) => (
            <RailButton
              key={item.id}
              item={item}
              active={active === item.id}
              expanded={collapsed && active === item.id ? floating : undefined}
              tabIndex={focused === item.id ? 0 : -1}
              onFocus={() => setCursor({ active, id: item.id })}
              onSelect={choose}
            />
          ))}
        </div>
        <div className="v-rail-end">
          {collapsed && (
            <>
              <button
                type="button"
                className="v-nav-item"
                data-command-trigger=""
                aria-label={search.label}
                title={`${search.label} (${search.shortcut})`}
                aria-haspopup="dialog"
                onClick={search.run}
              >
                <Glyph name="search" size={18} />
              </button>
              {launch?.(true)}
            </>
          )}
          {footer.map((item) => (
            <RailButton
              key={item.id}
              item={item}
              active={active === item.id}
              expanded={collapsed && active === item.id ? floating : undefined}
              onSelect={choose}
            />
          ))}
          {collapsed && (
            <AccountLink
              account={account}
              active={current === "account"}
              folded
              onSelect={onSelect}
            />
          )}
        </div>
      </div>
      {/* biome-ignore lint/a11y/useSemanticElements: no es un formulario; un fieldset no toca. */}
      <div
        className="v-menu"
        role="group"
        aria-label={title}
        data-shown={shown || undefined}
        onClick={(event) => {
          // Elegir un apartado cierra el menú flotante; las flechas, no.
          if (
            floating &&
            event.target instanceof Element &&
            event.target.closest(
              '[role="tab"]:not([data-flyout-trigger]), .v-menu-item:not([data-flyout-trigger])',
            )
          )
            onFloating(false);
        }}
        onKeyDown={(event) => arrows(event, ".v-menu-item")}
      >
        {!collapsed && (
          <button
            type="button"
            className="v-menu-search"
            data-command-trigger=""
            aria-haspopup="dialog"
            onClick={search.run}
          >
            <Glyph name="search" />
            <span className="v-nav-name">{search.label}</span>{" "}
            <kbd>{search.shortcut}</kbd>
          </button>
        )}
        <p className="v-menu-title">{title}</p>
        <div className="v-menu-body">
          {entries && (
            <div className="v-menu-items">
              {entries.map((item) => (
                <button
                  key={item.id}
                  type="button"
                  className="v-menu-item"
                  data-menu={item.id}
                  data-flyout-trigger={item.flyout?.id}
                  aria-current={item.current ? "page" : undefined}
                  aria-haspopup={item.flyout ? "dialog" : undefined}
                  aria-expanded={item.flyout?.open}
                  aria-disabled={item.locked ? true : undefined}
                  title={item.locked}
                  onClick={() => {
                    if (!item.locked) item.run();
                  }}
                >
                  <Glyph name={item.glyph} />
                  <span className="v-nav-name">{item.label}</span>{" "}
                  {item.locked && <Glyph name="lock" size={13} />}
                  {!!item.count && (
                    <span className="v-menu-badge">{item.count}</span>
                  )}
                  {item.flyout && <Glyph name="chevron-right" size={15} />}
                </button>
              ))}
            </div>
          )}
          <SectionTabsSlot />
        </div>
        {!collapsed && (
          <div className="v-menu-footer">
            {launch?.(false)}
            <AccountLink
              account={account}
              active={current === "account"}
              folded={false}
              onSelect={onSelect}
            />
          </div>
        )}
      </div>
    </nav>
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
