import { useEffect, useState } from "react";

/**
 * Visual wall clock only; never use for receipts, saves, alerts or launch deadlines.
 * Cae justo en cada vuelta del periodo (segundo o minuto), así que no se desvía.
 */
export function useVisibleNow(period: number, enabled = true) {
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    if (!enabled) return;
    let timer: number | undefined;
    const stop = () => {
      if (timer !== undefined) window.clearTimeout(timer);
      timer = undefined;
    };
    const next = () => {
      timer = window.setTimeout(
        () => {
          setNow(Date.now());
          next();
        },
        period - (Date.now() % period),
      );
    };
    const wake = () => {
      stop();
      if (document.hidden) return;
      // Resume from the current wall clock, not by replaying missed ticks.
      setNow(Date.now());
      next();
    };
    document.addEventListener("visibilitychange", wake);
    wake();
    return () => {
      stop();
      document.removeEventListener("visibilitychange", wake);
    };
  }, [period, enabled]);
  return now;
}
