import { type ComponentType, useEffect } from "react";
import { Skeleton } from "../ui/Data";
import { KeptScroll } from "./KeptScroll";
import { Loaded, Loader } from "./Loaded";
import { RefreshFailedNotice } from "./refresh-failed";
import { isSection, type Section } from "./sections";

const entries = import.meta.glob<{ default: ComponentType }>(
  "../screens/*/entry.tsx",
);
const screens = new Map(
  Object.entries(entries).flatMap(([path, load]) => {
    const id = path.split("/").at(-2) ?? "";
    return isSection(id)
      ? [[id, new Loader(async () => (await load()).default)] as const]
      : [];
  }),
);
export const registeredSections: readonly Section[] = [...screens.keys()];
/** Trae una pantalla. Si falla no pasa nada: se vuelve a pedir al abrirla. */
const bring = async (section: Section) => {
  try {
    await screens.get(section)?.fetch();
  } catch {}
};
// Inicio es la primera: se pide ya, mientras contestan el anfitrión y la cuenta.
void bring("home");
/** Con el Hub en pantalla, trae las demás de una en una y en los ratos libres. */
export function useScreensAhead() {
  useEffect(() => {
    // Solo falta en las pruebas con jsdom: allí cada pantalla se carga al abrirla.
    if (!("requestIdleCallback" in window)) return;
    let idle = 0;
    const pending = [...registeredSections];
    const next = () => {
      const section = pending.shift();
      if (section)
        idle = requestIdleCallback(() => void bring(section).then(next));
    };
    next();
    return () => {
      pending.length = 0;
      cancelIdleCallback(idle);
    };
  }, []);
}
export function RegisteredScreen({
  section,
  loading,
  fallback,
}: {
  section: Section;
  loading: string;
  fallback: React.ReactNode;
}) {
  const loader = screens.get(section);
  return loader ? (
    <>
      <Loaded
        key={section}
        loader={loader}
        props={{}}
        fallback={<Skeleton label={loading} />}
      />
      <RefreshFailedNotice />
      <KeptScroll key={`scroll:${section}`} section={section} />
    </>
  ) : (
    fallback
  );
}
