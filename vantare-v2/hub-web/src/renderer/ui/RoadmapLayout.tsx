import type {
  RoadmapItem,
  RoadmapPublication,
} from "../../contract/generated/contract";
import { roadmap as text } from "../i18n/roadmap";
import { Page, PageHead } from "./kit";
import { Tooltip } from "./Layers";
import "./roadmap.css";

const lanes = ["next", "now", "done"] as const;
function items(p: RoadmapPublication | null, lane: string) {
  return (
    p?.items.filter(
      (item) =>
        item.section === lane || (lane === "next" && item.section === "later"),
    ) ?? []
  );
}
function Item({ item }: { item: RoadmapItem }) {
  return (
    <article className="v-roadmap-item">
      <strong>{item.title}</strong>
      <p>{item.body}</p>
      <p>
        {[item.version, item.dueDate].filter(Boolean).join(", ") ||
          `${text.noVersion}, ${text.noDate}`}
      </p>
    </article>
  );
}
function Heading({ children }: { children: string }) {
  return <h2 className="v-roadmap-heading">{children}</h2>;
}
export function RoadmapLayout({
  publication: p,
  status,
  view,
}: {
  publication: RoadmapPublication | null;
  status: string;
  view: string;
}) {
  const current = items(p, "now")[0];
  const hero = (
    <section className="v-roadmap-hero" aria-label={text.current}>
      <strong>{text.current}</strong>
      {current ? (
        <>
          <h2>
            <Tooltip label={current.title}>{current.title}</Tooltip>
          </h2>
          <p className="v-roadmap-current-body">{current.body}</p>
        </>
      ) : (
        <p>{text.noCurrent}</p>
      )}
      <div className="v-roadmap-counts">
        {lanes.map((lane) => (
          <div key={lane}>
            <span>{text[lane]}</span>
            <p>{p ? `${items(p, lane).length} ${text.tasks}` : text.dash}</p>
          </div>
        ))}
      </div>
    </section>
  );
  const board = (
    <section className="v-roadmap-board">
      <Heading>{text.coming}</Heading>
      <div className="v-roadmap-lanes">
        {lanes.map((lane) => (
          <section key={lane} className="v-roadmap-lane">
            <Heading>{text[lane]}</Heading>
            <div className="v-roadmap-list">
              {items(p, lane).length ? (
                items(p, lane).map((item) => <Item key={item.id} item={item} />)
              ) : (
                <p>{text.empty}</p>
              )}
            </div>
          </section>
        ))}
      </div>
    </section>
  );
  const scheduled = (p?.items ?? [])
    .filter((item) => item.version || item.dueDate)
    .sort(
      (a, b) =>
        (a.dueDate ?? "~").localeCompare(b.dueDate ?? "~") ||
        (a.version ?? "").localeCompare(b.version ?? ""),
    );
  const season = (
    <section className="v-roadmap-lane v-roadmap-season">
      <Heading>{text.season}</Heading>
      <p>{text.schedule}</p>
      {p && (
        <p>
          {text.published} {p.publishedAt}
        </p>
      )}
      {scheduled.length ? (
        scheduled.map((item) => <Item key={item.id} item={item} />)
      ) : (
        <p>{text.noSchedule}</p>
      )}
    </section>
  );
  return (
    <Page>
      <PageHead title={text.title} detail={text.subtitle} />
      <div className="v-roadmap">
        <p role="status">{status}</p>
        {view !== "board" && hero}
        {view === "season" ? season : board}
        {view === "circuit" && p && <Areas publication={p} />}
      </div>
    </Page>
  );
}

/** Avance por área: cuántas tareas hay entregadas de cada una. */
function Areas({ publication }: { publication: RoadmapPublication }) {
  const groups = new Map<string, { done: number; total: number }>();
  for (const item of publication.items) {
    const area = item.area ?? text.noAreas;
    const g = groups.get(area) ?? { done: 0, total: 0 };
    g.total++;
    if (item.section === "done") g.done++;
    groups.set(area, g);
  }
  if (!groups.size) return null;
  return (
    <section className="v-roadmap-areas" aria-label={text.areas}>
      <Heading>{text.areas}</Heading>
      <dl>
        {[...groups]
          .sort(([a], [b]) => a.localeCompare(b))
          .map(([area, g]) => (
            <div key={area}>
              <dt>{area}</dt>
              <dd>{`${g.done}/${g.total} ${text.completed}`}</dd>
            </div>
          ))}
      </dl>
    </section>
  );
}
