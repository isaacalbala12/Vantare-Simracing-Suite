import type {
  ReleaseNote,
  RoadmapItem,
  RoadmapPublication,
  UpdatesView,
} from "../../contract/generated/contract";
import type { VersionInfo } from "../../contract/version-bridge";
import { discordSupportUrl } from "../../shared/support";
import type { GlyphName } from "../assets/icons/Glyph";
import { help } from "../i18n/ajustes.es";
import { roadmap as text } from "../i18n/roadmap";
import { versions } from "./ajustes/Cambios";
import { Checklist, Phrase, RaceCard } from "./home/Card";
import { Actions } from "./home/Hero";
import {
  Button,
  Empty,
  Loading,
  Page,
  Row,
  type RowTone,
  Section,
} from "./kit";
import "./roadmap.css";

const icons: Record<string, [GlyphName, RowTone]> = {
  Nuevo: ["plus", "quiet"],
  Mejora: ["arrow-right", "quiet"],
  Arreglo: ["check", "ok"],
};

/** «hoy a las 18:40» o «el 16 de diciembre». */
function when(at: number) {
  const date = new Date(at);
  return date.toDateString() === new Date().toDateString()
    ? text.today(
        date.toLocaleTimeString("es-ES", {
          hour: "2-digit",
          minute: "2-digit",
        }),
      )
    : text.on(
        date.toLocaleDateString("es-ES", { day: "numeric", month: "long" }),
      );
}
function released(date: string) {
  if (!date) return "";
  const day = new Date(`${date}T12:00:00`);
  return day.toDateString() === new Date().toDateString()
    ? text.todayTitle
    : day.toLocaleDateString("es-ES", { day: "numeric", month: "long" });
}

export interface NewsProps {
  view: UpdatesView | undefined;
  unreadable: boolean;
  info: VersionInfo | null;
  seen: { at: number; tags: string[] } | null;
  roadmap: {
    publication: RoadmapPublication | null;
    loading: boolean;
    failed: boolean;
  };
  restart: {
    veto: boolean;
    failed: boolean;
    busy: boolean;
    run: () => void;
  };
  onRetry: () => void;
  onHistory: () => void;
  onReport: () => void;
}

export function RoadmapLayout({
  view,
  unreadable,
  info,
  seen,
  roadmap,
  restart,
  onRetry,
  onHistory,
  onReport,
}: NewsProps) {
  if (!view && !unreadable)
    return (
      <Page>
        <Loading label={text.loading} rows={6} />
      </Page>
    );
  const all = versions(view?.news ?? []);
  // Sin marca guardada, lo nuevo es la última versión.
  const fresh = seen
    ? all.filter((version) => !seen.tags.includes(version.tag))
    : all.slice(0, 1);
  const count = fresh.reduce((n, version) => n + version.notes.length, 0);
  const shown = fresh.length ? fresh : all.slice(0, 1);
  const ready = view?.restartAvailable ? view.beta : null;
  const offline = roadmap.failed && !!roadmap.publication;
  const unreached = roadmap.failed && !roadmap.publication;
  const broken = !ready && (unreadable || (unreached && !all.length));

  const [title, cap] = broken
    ? [text.failed, unreadable ? text.unreadableCap : text.failedCap]
    : ready
      ? [text.ready, text.readyCap(ready.version)]
      : !all.length
        ? [text.empty, text.emptyCap]
        : [
            count ? text.changes(count) : text.upToDate,
            offline
              ? text.offlineCap
              : !count && seen
                ? text.nothingSince(when(seen.at))
                : seen
                  ? text.sinceSeen(when(seen.at))
                  : text.inLatest,
          ];

  return (
    <Page>
      <div className="h-home h-news">
        <RaceCard
          short
          label={text.card}
          main={
            <Phrase
              title={title}
              detail={
                restart.veto
                  ? help.restartVeto
                  : restart.failed
                    ? help.restartFailed
                    : cap
              }
            />
          }
          actions={
            <Actions>
              {ready && (
                <Button
                  variant="primary"
                  size="lg"
                  busy={restart.busy}
                  onClick={restart.run}
                >
                  {restart.busy ? help.restarting : help.restart}
                </Button>
              )}
              {broken && (
                <Button variant="primary" size="lg" onClick={onRetry}>
                  {text.retry}
                </Button>
              )}
            </Actions>
          }
          list={
            view && (
              <Checklist
                title={text.yourVersion}
                items={versionChecks(view, info, offline)}
              />
            )
          }
        />
        <div className="h-news-low">
          {all.length ? (
            <Section
              title={fresh.length || ready ? text.changed : text.lastOut}
              action={
                <Button variant="ghost" size="sm" onClick={onHistory}>
                  {text.history}
                </Button>
              }
            >
              {/* biome-ignore lint/a11y/useSemanticElements: la zona que se desliza necesita foco y nombre. */}
              <div
                className="h-news-scroll"
                role="region"
                aria-label={text.byVersion}
                // biome-ignore lint/a11y/noNoninteractiveTabindex: se desliza con las teclas.
                tabIndex={0}
              >
                {shown.map((version) => (
                  <section key={version.tag}>
                    <h3>
                      {version.tag.replace(/^v/, "")}{" "}
                      <small>{released(version.date)}</small>
                    </h3>
                    {version.notes.map((note) => (
                      <Note key={note.title} note={note} />
                    ))}
                  </section>
                ))}
              </div>
            </Section>
          ) : (
            <Section title={text.meanwhile}>
              <Row
                icon="headphones"
                title={text.discord}
                detail={text.discordDetail}
                action={
                  <a
                    className="v-button v-button--sm v-button--ghost"
                    href={discordSupportUrl}
                    target="_blank"
                    rel="noreferrer"
                  >
                    {text.discordOpen}
                  </a>
                }
              />
              <Row
                icon="clipboard-check"
                title={text.report}
                detail={text.reportDetail}
                action={
                  <Button variant="ghost" size="sm" onClick={onReport}>
                    {text.reportOpen}
                  </Button>
                }
              />
            </Section>
          )}
          <Coming
            {...roadmap}
            onRetry={broken ? undefined : onRetry}
            unreached={unreached}
          />
        </div>
      </div>
    </Page>
  );
}

function versionChecks(
  view: UpdatesView,
  info: VersionInfo | null,
  offline: boolean,
) {
  const ready = view.restartAvailable ? view.beta : null;
  const newer =
    info?.state === "available" || info?.state === "downloading"
      ? info.version
      : undefined;
  const current =
    info?.state === "current" ||
    (view.beta?.state === "current" && view.beta.version === view.version);
  const detail = ready
    ? text.running
    : offline
      ? text.unknown
      : newer
        ? text.newer(newer)
        : current
          ? text.latest
          : text.unknown;
  const installed = {
    id: "installed",
    tone: "ok" as const,
    icon: "check" as const,
    title: text.versionLine(
      view.version,
      help.channels[view.channel] ?? help.channels.unknown,
    ),
    detail,
  };
  return ready
    ? [
        installed,
        {
          id: "ready",
          tone: "todo" as const,
          icon: "download" as const,
          title: text.downloaded(ready.version),
          detail: help.readyHelp,
        },
      ]
    : [installed];
}

function Note({ note }: { note: ReleaseNote }) {
  const [icon, tone] = icons[note.kind] ?? icons.Mejora ?? ["minus", "quiet"];
  return (
    <Row
      icon={icon}
      tone={tone}
      title={note.title}
      detail={note.summary}
      trailing={note.kind}
    />
  );
}

/** Lo publicado para después, sin fechas. */
function Coming({
  publication,
  loading,
  unreached,
  onRetry,
}: NewsProps["roadmap"] & { unreached: boolean; onRetry?: () => void }) {
  const items = (...sections: string[]) =>
    publication?.items.filter((item) => sections.includes(item.section)) ?? [];
  const rows = (list: RoadmapItem[], icon: GlyphName) =>
    list.map((item) => (
      <Row
        key={item.id}
        icon={icon}
        title={item.title}
        // Lo publicado desde Plane traía «Estado: …»: eso no es un texto para nadie.
        detail={item.body.startsWith("Estado: ") ? undefined : item.body}
      />
    ));
  if (!publication)
    return (
      <Section title={text.coming}>
        {unreached ? (
          <Empty
            icon="triangle-alert"
            title={text.unreadable}
            action={
              onRetry && (
                <Button size="sm" onClick={onRetry}>
                  {text.retry}
                </Button>
              )
            }
          />
        ) : loading ? (
          <Loading label={text.loading} rows={3} />
        ) : (
          <Empty icon="circle" title={text.unpublished} />
        )}
      </Section>
    );
  const now = items("now");
  const later = items("next", "later");
  return (
    // biome-ignore lint/a11y/useSemanticElements: la zona que se desliza necesita foco y nombre.
    <div
      className="h-news-scroll h-news-coming"
      role="region"
      aria-label={text.coming}
      // biome-ignore lint/a11y/noNoninteractiveTabindex: se desliza con las teclas.
      tabIndex={0}
    >
      <Section title={text.now}>
        {now.length ? (
          rows(now, "circle-dot")
        ) : (
          <Empty icon="circle" title={text.nothingNow} />
        )}
      </Section>
      {later.length > 0 && (
        <Section title={text.later}>{rows(later, "circle")}</Section>
      )}
      <p className="h-news-note">{text.noDates}</p>
    </div>
  );
}
