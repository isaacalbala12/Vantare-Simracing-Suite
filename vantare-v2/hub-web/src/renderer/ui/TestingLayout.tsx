import type { ReactNode } from "react";
import { Icon } from "../assets/icons/Icon";
import { Page, PageHead } from "./kit";
import "./testing-layout.css";

export function TestingLayout({
  title,
  description,
  tools,
  toolbar,
  children,
}: {
  title: string;
  description: string;
  tools: ReactNode;
  toolbar?: ReactNode;
  children: ReactNode;
}) {
  return (
    <Page scroll>
      <PageHead title={title} detail={description} actions={tools} />
      <div className="v-testing">
        {toolbar}
        {children}
      </div>
    </Page>
  );
}
export function TestingToolbar({ children }: { children: ReactNode }) {
  return <div className="v-testing-toolbar">{children}</div>;
}
export function TestingCard({
  title,
  children,
  className = "",
}: {
  title?: string;
  children: ReactNode;
  className?: string;
}) {
  return (
    <section className={`v-testing-card ${className}`}>
      {title && (
        <h2>
          <Icon name="v-testing" />
          {title}
        </h2>
      )}
      {children}
    </section>
  );
}
export function TestingNotes({ children }: { children: ReactNode }) {
  return <div className="v-testing-notes">{children}</div>;
}
export function TestingFinePrint({ children }: { children: ReactNode }) {
  return <p className="v-testing-fine-print">{children}</p>;
}
export function TestingFieldPair({ children }: { children: ReactNode }) {
  return <div className="v-testing-compose-pair">{children}</div>;
}

export function TestingComposeCard({
  title,
  children,
}: {
  title: string;
  children: ReactNode;
}) {
  return (
    <TestingCard title={title} className="v-testing-compose">
      {children}
    </TestingCard>
  );
}
