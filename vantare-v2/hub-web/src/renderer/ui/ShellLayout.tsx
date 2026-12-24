import type { ReactNode } from "react";
import {
  SectionChromeProvider,
  SectionRailVisibility,
} from "../app/SectionChrome";
export function ShellLayout({
  header,
  sidebar,
  bar,
  rail,
  toasts,
  collapsed = false,
  children,
}: {
  header: ReactNode;
  sidebar: ReactNode;
  bar?: ReactNode;
  rail: ReactNode;
  toasts?: ReactNode;
  collapsed?: boolean;
  children: ReactNode;
}) {
  // El contenido va primero: con el teclado se llega a él sin pasar por el menú.
  return (
    <SectionChromeProvider>
      <div className="v-shell" data-collapsed={collapsed || undefined}>
        <div className="v-shell-column">
          {bar}
          <div className="v-shell-body">
            <div className="v-content-column">
              <main className="v-shell-main" tabIndex={-1}>
                {children}
              </main>
              <div className="v-shell-toast-anchor">{toasts}</div>
            </div>
            <SectionRailVisibility>{rail}</SectionRailVisibility>
          </div>
        </div>
        {sidebar}
        {header}
      </div>
    </SectionChromeProvider>
  );
}
export function ContentStack({ children }: { children: ReactNode }) {
  return <div className="v-content-stack">{children}</div>;
}
export function ActionGroup({ children }: { children: ReactNode }) {
  return <div className="v-actions">{children}</div>;
}
export function InfoList({
  items,
}: {
  items: { label: string; value: ReactNode }[];
}) {
  return (
    <dl className="v-info-list">
      {items.map((item) => (
        <div key={item.label}>
          <dt>{item.label}</dt>
          <dd>{item.value}</dd>
        </div>
      ))}
    </dl>
  );
}

export function CardGrid({ children }: { children: ReactNode }) {
  return <div className="v-card-grid">{children}</div>;
}
