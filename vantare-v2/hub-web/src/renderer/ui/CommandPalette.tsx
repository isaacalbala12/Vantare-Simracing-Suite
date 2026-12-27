import { Combobox } from "@base-ui/react/combobox";
import {
  type ReactNode,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
} from "react";
import { Glyph, type GlyphName } from "../assets/icons/Glyph";
import { Icon, type IconName } from "../assets/icons/Icon";
import { commandsText as text } from "../i18n/commands.es";
import { Keycap } from "./Data";
import { WindowDialog as Dialog } from "./WindowDialog";
import "./kit/kit.css";
import "./command-palette.css";

export type PaletteCommand = {
  id: string;
  label: string;
  group?: "navigation" | "actions";
  icon?: IconName;
  glyph?: GlyphName;
  meta?: string;
  trail?: string;
  locked?: boolean;
  /** Otros nombres por los que se encuentra. */
  words?: string;
  /** Solo aparece al escribir: son muchos para la lista de entrada. */
  searchOnly?: boolean;
  shortcut?: string;
  disabled?: boolean;
  run: () => void;
};
// Base UI 1.9 implements "always" in AriaCombobox and passes it through Root,
// but Root's public declaration still narrows this property to boolean. Keep
// the compatibility cast here; Chromium checks initial highlight and Enter.
const highlightOnOpen = { autoHighlight: "always" } as unknown as Pick<
  Combobox.Root.Props<PaletteCommand>,
  "autoHighlight"
>;
/** Sin mayúsculas ni tildes: «analisis» encuentra «Análisis». */
const plain = (text: string) =>
  text.trim().toLowerCase().normalize("NFD").replace(/\p{M}/gu, "");
export function CommandPalette({
  title,
  description,
  trigger,
  empty,
  commands,
  open,
  onOpenChange,
  notice,
}: {
  title: string;
  description: string;
  trigger: ReactNode;
  empty: string;
  commands: PaletteCommand[];
  open: boolean;
  onOpenChange: (open: boolean) => void;
  notice?: string;
}) {
  const [query, setQuery] = useState("");
  const committed = useRef(false);
  // Se abre desde «Buscar», también con Ctrl K. Sin menú, centrado arriba.
  const [anchored, setAnchored] = useState(false);
  useLayoutEffect(() => {
    if (!open) return;
    const box = document
      .querySelector("[data-command-trigger]")
      ?.getBoundingClientRect();
    setAnchored(!!box?.width);
    if (!box?.width) return;
    const { style } = document.documentElement;
    style.setProperty("--command-left", `${box.left}px`);
    style.setProperty("--command-top", `${box.top}px`);
  }, [open]);
  useEffect(() => {
    if (!open) {
      setQuery("");
    } else committed.current = false;
  }, [open]);
  const words = plain(query);
  const filtered = commands
    .filter((item) => {
      if (item.searchOnly && !words) return false;
      const text = plain(
        `${item.label} ${item.meta ?? ""} ${item.trail ?? ""} ${item.words ?? ""}`,
      );
      return words.split(" ").every((word) => text.includes(word));
    })
    // Lo que lleva en el nombre justo lo escrito, primero.
    .sort(
      (a, b) =>
        Number(plain(b.label).includes(words)) -
        Number(plain(a.label).includes(words)),
    );
  return (
    <Dialog.Root
      open={open}
      onOpenChange={(value) => {
        if (!value) setQuery("");
        onOpenChange(value);
      }}
    >
      {trigger !== null && (
        <Dialog.Trigger className="v-button">{trigger}</Dialog.Trigger>
      )}
      <Dialog.Portal>
        <Dialog.Backdrop className="v-command-backdrop" />
        <Dialog.Popup
          className="h v-command-palette"
          data-anchored={anchored ? "" : undefined}
          finalFocus={() => {
            if (!committed.current) return true; // Escape: Base UI restores the origin.
            // Base UI resolves an element to its first tabbable child, which
            // navigation may replace. Restore the stable main after cleanup.
            queueMicrotask(() =>
              document
                .querySelector<HTMLElement>(".v-shell-main")
                ?.focus({ preventScroll: true }),
            );
            return false;
          }}
          initialFocus={(event) => {
            if (event !== "touch")
              return document.querySelector<HTMLInputElement>(
                "[data-command-palette]",
              );
            return false;
          }}
        >
          <Dialog.Title className="v-sr-only">{title}</Dialog.Title>
          <Dialog.Description className="v-sr-only">
            {description}
          </Dialog.Description>
          <Combobox.Root<PaletteCommand>
            items={filtered}
            filter={null}
            inputValue={query}
            onInputValueChange={setQuery}
            {...highlightOnOpen}
            defaultOpen
            itemToStringLabel={(item) => item.label}
            itemToStringValue={(item) => item.id}
            isItemEqualToValue={(a, b) => a.id === b.id}
            inline
            onValueChange={(item, event) => {
              if (!item) return;
              if (item.disabled || committed.current) {
                event.cancel();
                return;
              }
              if (item) {
                committed.current = true;
                onOpenChange(false);
                setQuery("");
                item.run();
              }
            }}
          >
            <div className="v-command-search">
              <Glyph name="search" size={16} />
              <Combobox.Input
                data-command-palette=""
                aria-label={title}
                placeholder={text.placeholder}
              />
            </div>
            {notice && (
              <p className="v-command-notice" role="status">
                {notice}
              </p>
            )}
            <Combobox.List className="v-command-results">
              {(["navigation", "actions"] as const).map((group) => {
                const items = filtered.filter(
                  (item) => (item.group ?? "actions") === group,
                );
                if (!items.length) return null;
                return (
                  <Combobox.Group key={group} items={items}>
                    <Combobox.GroupLabel className="v-command-group">
                      {group === "navigation"
                        ? text.destinations
                        : text.actions}
                    </Combobox.GroupLabel>
                    <Combobox.Collection>
                      {(item: PaletteCommand) => (
                        <Combobox.Item
                          className="v-command-row"
                          key={item.id}
                          value={item}
                          aria-disabled={item.disabled || undefined}
                          aria-label={
                            item.meta
                              ? `${item.label} · ${item.meta}`
                              : item.label
                          }
                        >
                          <span className="v-command-icon">
                            {item.glyph ? (
                              <Glyph name={item.glyph} size={16} />
                            ) : (
                              <Icon name={item.icon ?? "i-comando"} />
                            )}
                          </span>
                          <span className="v-command-label">{item.label}</span>
                          <span className="v-command-meta">{item.meta}</span>
                          {item.shortcut && <Keycap>{item.shortcut}</Keycap>}
                          {(item.disabled || item.locked) && (
                            <Glyph name="lock" size={13} />
                          )}
                        </Combobox.Item>
                      )}
                    </Combobox.Collection>
                  </Combobox.Group>
                );
              })}
            </Combobox.List>
            <Combobox.Empty className="v-sr-only">{empty}</Combobox.Empty>
          </Combobox.Root>
          <footer className="v-command-footer">
            <span>{text.navigate}</span>
            <span>{text.execute}</span>
          </footer>
        </Dialog.Popup>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
