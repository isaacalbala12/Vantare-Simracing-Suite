/**
 * Reparto de `web-a11y.ts` en partes para el workflow «Hub web» (VANTA-138).
 * Sin imports de Playwright: lo lee también un test de cobertura.
 *
 * Cada nombre es el que `timed(...)` imprime como `[tiempo]`. La parte
 * `paginas` es la suma de `paginas-1` y `paginas-2`, que CI ejecuta a la vez.
 * Lo que la página principal hace sin `timed` va con su mitad: axe del specimen,
 * diálogo, menú, paleta y aviso en la primera; axe de Studio en la segunda.
 */
export const CHECKS_PAGINAS_1 = [
  "checkNativeAccessLayer",
  "checkHomeDensity",
  "checkWorkshopScreen",
  "checkTestingDensity",
  "checkAjustes",
  "checkSectionTabs",
  "checkAccountDensity",
  "checkLauncherDensity",
  "checkSidebarProfiles",
  "checkDialogSafety",
  "checkResidentControls",
  "checkResidentRemoval",
  "checkResidentResults",
  "checkLauncherOrigin",
  "checkRoadmapDensity",
  "checkResidentAnswer",
  "checkResidentReview",
  "checkCalendarDensity",
  "checkCalendarDialogSafety",
  "checkCommandPalette",
  "checkNotificationFocus",
] as const;

/** Segunda mitad: acceso, cuenta, bienvenida y Studio. Parte por tiempo (~4,7 min cada una en CI). */
export const CHECKS_PAGINAS_2 = [
  "checkPrivacyGate",
  "checkAccessGate",
  "checkAccount",
  "checkAccessStates",
  "checkOnboarding",
  "checkOnboardingGuardedExit",
  "checkStudioPreview",
  "checkStudioCatalogPhotos",
  "checkStudioStates",
  "checkMainScreens",
  "checkLightContrast",
  "checkStudioCanvas",
  "checkStudioPlace",
  "checkStudioCatalogDrop",
] as const;

export const CHECKS_PAGINAS = [
  ...CHECKS_PAGINAS_1,
  ...CHECKS_PAGINAS_2,
] as const;

/** Análisis (contexto propio) y Estrategia (contextos propios): no usan la página principal. */
export const CHECKS_ANALISIS = [
  "checkAnalysisComparison",
  "checkAnalysisSessions",
  "checkAnalysisSectors",
  "checkRecordingStatus",
  "checkStrategyScreen",
] as const;

const PARTES = [
  "todo",
  "paginas",
  "paginas-1",
  "paginas-2",
  "analisis",
] as const;
export type Parte = (typeof PARTES)[number];

export function leerParte(argv: readonly string[]): Parte {
  const valor = argv.find((arg) => arg.startsWith("--parte="))?.slice(8);
  if (valor === undefined) return "todo";
  const parte = PARTES.find((nombre) => nombre === valor);
  if (parte) return parte;
  throw new Error(`--parte=${valor}: usa ${PARTES.join(", ")}`);
}

export function checksDe(parte: Parte): readonly string[] {
  if (parte === "paginas") return CHECKS_PAGINAS;
  if (parte === "paginas-1") return CHECKS_PAGINAS_1;
  if (parte === "paginas-2") return CHECKS_PAGINAS_2;
  if (parte === "analisis") return CHECKS_ANALISIS;
  return [...CHECKS_PAGINAS, ...CHECKS_ANALISIS];
}

/** Falla si la parte ejecutó otros `timed` que los suyos: una lista vieja no pasa en silencio. */
export function comprobarEjecutados(
  parte: Parte,
  ejecutados: Iterable<string>,
) {
  const esperados = new Set(checksDe(parte));
  const hechos = new Set(ejecutados);
  const sobran = [...hechos].filter((name) => !esperados.has(name));
  const faltan = [...esperados].filter((name) => !hechos.has(name));
  if (sobran.length > 0 || faltan.length > 0)
    throw new Error(
      `Parte «${parte}»: checks ejecutados distintos de la lista. Sobran: [${sobran}]. Faltan: [${faltan}].`,
    );
}
