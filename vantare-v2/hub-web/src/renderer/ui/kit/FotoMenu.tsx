import { useState } from "react";
import type { PhotoKey } from "../../../contract/photos-bridge";
import { fotos } from "../../i18n/photos";
import { FotoPicker } from "./FotoPicker";
import { MenuButton, type MenuEntry } from "./Menu";
import "./foto.css";

/** El «…» sobre una foto: lo propio de quien la enseña y «Cambiar foto». */
export function FotoMenu({
  para,
  label,
  items = [],
}: {
  para: PhotoKey;
  label: string;
  items?: MenuEntry[];
}) {
  const [picking, setPicking] = useState(false);
  return (
    <>
      <div className="h-foto-menu">
        <MenuButton
          label={label}
          size="sm"
          align="end"
          chevron={false}
          mark="…"
          items={[
            ...items,
            {
              id: "photo",
              label: fotos.change,
              icon: "eye",
              onSelect: () => setPicking(true),
            },
          ]}
        />
      </div>
      <FotoPicker
        para={para}
        open={picking}
        onClose={() => setPicking(false)}
      />
    </>
  );
}
