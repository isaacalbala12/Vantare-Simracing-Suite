import { useEffect, useRef } from "react";
import { track as text } from "../../i18n/ajustes.es";

const rivals = [
  ["4", "L. Berg", -2.9],
  ["5", "R. Costa", -1.06],
  ["6", text.you, 0],
  ["7", "P. Lund", 0.45],
  ["8", "J. Sato", 2.55],
] as const;

const figure = (value: number, digits: number) =>
  `${value < 0 ? "−" : ""}${Math.abs(value).toFixed(digits).replace(".", ",")}`;

/**
 * Cómo se mueve un widget y una tabla a ese ritmo (0 = cada fotograma).
 * Un solo requestAnimationFrame: se para al salir de la página, con la
 * ventana escondida y con las animaciones reducidas.
 */
export function Ritmo({
  widgetHz,
  tableHz,
  still,
}: {
  widgetHz: number;
  tableHz: number;
  still: boolean;
}) {
  const root = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const box = root.current;
    if (!box) return;
    const part = (name: string) =>
      box.querySelector<HTMLElement>(`[data-r="${name}"]`);
    const gear = part("gear");
    const speed = part("speed");
    const brake = part("brake");
    const throttle = part("throttle");
    const delta = part("delta");
    const bar = part("bar");
    const gaps = [...box.querySelectorAll<HTMLElement>("[data-gap]")];
    function widgets(seconds: number) {
      // Una vuelta de juguete: acelerar, frenar y volver a acelerar.
      const lap = (seconds % 6) / 6;
      const braking = lap > 0.6 && lap < 0.75;
      const pace = braking ? 1 - (lap - 0.6) / 0.15 : (lap + 0.25) % 1;
      const kmh = Math.round(110 + 150 * pace);
      if (speed) speed.textContent = String(kmh);
      if (gear)
        gear.textContent = String(Math.min(6, 2 + Math.floor(pace * 5)));
      if (brake) brake.style.transform = `scaleY(${braking ? 0.9 : 0.04})`;
      if (throttle)
        throttle.style.transform = `scaleY(${braking ? 0.04 : 0.55 + 0.4 * pace})`;
      const value = Math.sin(seconds * 0.9) * 0.24;
      if (delta) delta.textContent = figure(value, 3);
      if (bar) bar.style.transform = `scaleX(${Math.abs(value) / 0.24})`;
    }
    function table(seconds: number) {
      for (const [index, gap] of gaps.entries()) {
        const base = rivals[index]?.[2] ?? 0;
        gap.textContent = base
          ? figure(base + Math.sin(seconds + index) * 0.2, 2)
          : "";
      }
    }
    widgets(1.7);
    table(1.7);
    if (still) return;
    let frame = 0;
    let lastWidgets = 0;
    let lastTable = 0;
    function tick(now: number) {
      frame = requestAnimationFrame(tick);
      // El margen evita saltarse un fotograma que llega un poco antes.
      if (!widgetHz || now - lastWidgets >= 1000 / widgetHz - 2) {
        lastWidgets = now;
        widgets(now / 1000);
      }
      if (now - lastTable >= 1000 / tableHz - 2) {
        lastTable = now;
        table(now / 1000);
      }
    }
    function watch() {
      cancelAnimationFrame(frame);
      if (!document.hidden) frame = requestAnimationFrame(tick);
    }
    watch();
    document.addEventListener("visibilitychange", watch);
    return () => {
      cancelAnimationFrame(frame);
      document.removeEventListener("visibilitychange", watch);
    };
  }, [widgetHz, tableHz, still]);
  return (
    <div className="v-ritmo" ref={root} aria-hidden="true">
      <div className="v-ritmo-caja">
        <strong>{text.widgets}</strong>
        <div className="v-ritmo-widget">
          <div>
            <b data-r="gear" />
            <span>
              <span data-r="speed" /> {text.speed}
            </span>
          </div>
          <div className="v-ritmo-pedales">
            <span>
              <i>
                <u data-r="brake" data-brake />
              </i>
              {text.brake}
            </span>
            <span>
              <i>
                <u data-r="throttle" />
              </i>
              {text.throttle}
            </span>
          </div>
          <div className="v-ritmo-delta">
            <span>{text.delta}</span>
            <b data-r="delta" />
            <i>
              <u data-r="bar" />
            </i>
          </div>
        </div>
      </div>
      <div className="v-ritmo-caja">
        <strong>{text.tables}</strong>
        <div className="v-ritmo-tabla">
          {rivals.map(([place, name]) => (
            <div key={place} data-you={name === text.you || undefined}>
              <b>{place}</b>
              {name}
              <span data-gap />
            </div>
          ))}
        </div>
      </div>
    </div>
  );
}
