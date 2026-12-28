import { launcherText as text } from "../../i18n/launcher";
import "./lanzador.css";

export function RecentLaunches({
  items,
}: {
  items: { id: string; title: string; when: string; open: () => void }[];
}) {
  if (!items.length) return null;
  return (
    <section className="v-launcher-recent" aria-label={text.recentTab}>
      <h2>{text.recentTab}</h2>
      <ul>
        {items.map((item) => (
          <li key={item.id}>
            <button type="button" onClick={item.open}>
              <b>{item.title}</b>
              <span>{item.when}</span>
            </button>
          </li>
        ))}
      </ul>
    </section>
  );
}
