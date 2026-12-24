import { lazy, Suspense, useLayoutEffect } from "react";
import { useUi } from "../app/UiState";

declare const __VANTARE_RENDERER_MOCK__: boolean;
const Fixtures = __VANTARE_RENDERER_MOCK__
  ? lazy(() => import("./DialogAuditFixtures"))
  : null;
const Analysis = __VANTARE_RENDERER_MOCK__
  ? lazy(() => import("./AnalysisNavigate"))
  : null;
/** The only audited QA seam in the shell. Production reduces this to null. */
export function RendererQa() {
  const search = new URLSearchParams(location.search);
  const scene = search.get("escena");
  // Los guiones de scripts/ parten de Ajustes. Antes de pintar: más tarde
  // desharía el primer clic del guion.
  const navigate = useUi((state) => state.navigate);
  const start = __VANTARE_RENDERER_MOCK__ && scene !== null;
  useLayoutEffect(() => {
    if (start) navigate("settings");
  }, [start, navigate]);
  if (Analysis && scene?.startsWith("analysis-qa-"))
    return (
      <Suspense fallback={null}>
        <Analysis />
      </Suspense>
    );
  return Fixtures && search.has("dialog-fixture") ? (
    <Suspense fallback={null}>
      <Fixtures />
    </Suspense>
  ) : null;
}
