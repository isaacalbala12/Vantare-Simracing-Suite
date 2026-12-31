import { type ReactNode, useLayoutEffect, useRef, useState } from "react";
import { frameText } from "../i18n/frame";
import { Button } from "./Button";

/**
 * Los avisos de la barra, de uno en uno. «+1» pasa al siguiente y dice cuál es;
 * los que no se ven se anuncian también, porque un lector no los alcanza.
 */
export function NoticeBar({ children }: { children: ReactNode }) {
  const bar = useRef<HTMLDivElement>(null);
  const [turn, setTurn] = useState(0);
  const [titles, setTitles] = useState<string[]>([]);
  const shown = titles.length ? turn % titles.length : 0;
  useLayoutEffect(() => {
    const element = bar.current;
    if (!element) return;
    // Cada aviso se pinta por su cuenta: se mira lo que hay en la barra.
    const read = () => {
      const notices = element.querySelectorAll(":scope > .v-callout");
      const count = notices.length;
      notices.forEach((notice, index) => {
        notice.toggleAttribute("data-shown", index === turn % count);
      });
      const found = [...notices].map(
        (notice) => notice.querySelector("strong")?.textContent ?? "",
      );
      setTitles((was) => (was.join("\n") === found.join("\n") ? was : found));
      // Sin avisos se vuelve al primero.
      if (!count) setTurn(0);
    };
    read();
    const watch = new MutationObserver(read);
    watch.observe(element, { childList: true, subtree: true });
    return () => watch.disconnect();
  }, [turn]);
  const others = titles.filter((_, index) => index !== shown);
  return (
    <div className="v-titlebar-notice" ref={bar}>
      {children}
      {others.length > 0 && (
        <Button
          size="sm"
          variant="ghost"
          className="v-titlebar-more"
          aria-label={frameText.nextNotice(
            titles[(shown + 1) % titles.length] ?? "",
          )}
          onClick={() => setTurn(shown + 1)}
        >
          {`+${others.length}`}
        </Button>
      )}
      <span className="v-sr-only" role="status">
        {others.length > 0 ? frameText.otherNotices(others) : ""}
      </span>
    </div>
  );
}
