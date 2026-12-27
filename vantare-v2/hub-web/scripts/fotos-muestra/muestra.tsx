// Página solo para las capturas de la pieza: bun scripts/capturas-fotos.ts
import { useState } from "react";
import { createRoot } from "react-dom/client";
import { applyAppearance } from "../../src/renderer/design/appearance";
import { Button } from "../../src/renderer/ui/Button";
import { Foto } from "../../src/renderer/ui/kit/Foto";
import { FotoPicker } from "../../src/renderer/ui/kit/FotoPicker";
import "../../src/renderer/design/base.css";
import "../../src/renderer/ui/ui.css";
import "../../src/renderer/ui/kit/kit.css";
import "./muestra.css";

const cards = [
  ["serie:foto-png", "Con captura", "Spa (WEC)", "beginner"],
  ["serie:foto-b", "Otra serie, otra captura", "Fuji", "intermediate"],
  ["serie:sin-le-mans", "Sin foto, circuito", "Le Mans (WEC)", "advanced"],
  ["serie:sin-imola", "Sin foto, circuito", "Imola (ELMS)", "event"],
  ["serie:sin-color", "Sin foto ni circuito", "Road Atlanta (RC)", "beginner"],
  ["perfil:pro", "Perfil sin color de serie", "", ""],
] as const;

function Muestra() {
  const [open, setOpen] = useState(false);
  return (
    <main className="h muestra">
      <Button onClick={() => setOpen(true)}>{"Elegir foto"}</Button>
      <div className="muestra-rejilla">
        {cards.map(([para, title, track, level]) => (
          <div key={para} data-para={para}>
            <Foto
              para={para}
              ancho={440}
              alto={248}
              alt={title}
              circuito={track}
              nivel={level}
            >
              <h3>{title}</h3>
              <small>{track || "Perfil Pro"}</small>
            </Foto>
          </div>
        ))}
      </div>
      <FotoPicker
        para="serie:foto-png"
        open={open}
        onClose={() => setOpen(false)}
      />
    </main>
  );
}
applyAppearance(
  {
    palette: "vantare",
    scheme: "dark",
    contrast: 100,
    glassOpacity: 80,
    interfaceFont: "inter",
    monoFont: "cascadia",
    reducedMotion: true,
  },
  "balanced",
  100,
);
createRoot(document.getElementById("root") as HTMLElement).render(<Muestra />);
