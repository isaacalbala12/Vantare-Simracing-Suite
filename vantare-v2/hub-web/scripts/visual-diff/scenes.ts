import type { Page } from "playwright-core";
import { accessScenes } from "./access.ts";
import { accountScenes } from "./account.ts";
import { calendarNoticeScenes } from "./calendar-notices.ts";
import { calendarScenes } from "./calendar-scenes.ts";
import { commandScenes } from "./commands.ts";
import { dialogTopbarScenes } from "./dialog-topbar.ts";
import { frameScenes } from "./frame.ts";
import { homeScenes } from "./home.ts";
import { launcherScenes } from "./launcher.ts";
import { launcherNoticeScenes } from "./launcher-notices.ts";
import { notificationHonestyScenes } from "./notification-honesty.ts";
import { notificationScenes } from "./notifications.ts";
import { onboardingScenes } from "./onboarding.ts";
import { palettePreviewScenes } from "./palette-previews.ts";
import { pilotScenes } from "./pilot.ts";
import { privacyScenes } from "./privacy.ts";
import { questionnaireNoteScenes } from "./questionnaire-note.ts";
import { residentAnswerScenes } from "./resident-answer.ts";
import { residentControlScenes } from "./resident-control.ts";
import { residentRemovalScenes } from "./resident-removal.ts";
import { residentResultsScenes } from "./resident-results.ts";
import { residentReviewScenes } from "./resident-review.ts";
import { roadmapScenes } from "./roadmap.ts";
import { settingsSearchScenes } from "./settings-search.ts";
import { studioScenes } from "./studio.ts";
import { studioAlertFieldScenes } from "./studio-alert-fields.ts";
import { studioCanvasScenes } from "./studio-canvas.ts";
import { studioCatalogScenes } from "./studio-catalog.ts";
import { studioCatalogDropScenes } from "./studio-catalog-drop.ts";
import { studioContentScenes } from "./studio-content.ts";
import { studioFrequencyScenes } from "./studio-frequency.ts";
import { studioStateScenes } from "./studio-states.ts";
import { studioWidgetFieldScenes } from "./studio-widget-fields.ts";
import { sweepScenes } from "./sweep.ts";
import { testingScenes } from "./testing-scenes.ts";
import { upcomingScenes } from "./upcoming.ts";

export interface VisualScene {
  mock: string;
  prepare(page: Page): Promise<void>;
  cleanup?(page: Page): Promise<void>;
}
const settingsTabs: Record<string, string> = {
  "ajustes-cuenta": "Cuenta",
  "ajustes-aplicacion": "General",
  "ajustes-apariencia": "Apariencia",
  "ajustes-rendimiento": "En pista",
  "ajustes-atajos": "Atajos",
  "ajustes-actualizaciones": "Versión y ayuda",
  "ajustes-privacidad": "Privacidad",
  "ajustes-diagnostico": "Versión y ayuda",
};
// Each screen worker adds its own module, imported here. No fallback to another scene.
export const visualScenes: Record<string, VisualScene> = {
  ...studioFrequencyScenes,
  ...studioAlertFieldScenes,
  ...studioWidgetFieldScenes,
  ...studioContentScenes,
  ...settingsSearchScenes,
  ...questionnaireNoteScenes,
  ...launcherNoticeScenes,
  ...residentRemovalScenes,
  ...residentControlScenes,
  ...residentResultsScenes,
  ...residentAnswerScenes,
  ...residentReviewScenes,
  ...accountScenes,
  ...dialogTopbarScenes,
  ...accessScenes,
  ...frameScenes,
  ...homeScenes,
  ...calendarScenes,
  ...commandScenes,
  ...onboardingScenes,
  ...pilotScenes,
  ...privacyScenes,
  ...testingScenes,
  ...upcomingScenes,
  ...roadmapScenes,
  ...notificationScenes,
  ...launcherScenes,
  ...studioScenes,
  ...studioCanvasScenes,
  ...studioCatalogDropScenes,
  ...studioStateScenes,
  ...studioCatalogScenes,
  ...sweepScenes,
  ...Object.fromEntries(
    Object.entries(settingsTabs).map(([scene, tab]) => [
      scene,
      {
        mock: "ajustes-con-diseno",
        async prepare(page: Page) {
          await page.getByRole("tab", { name: tab, exact: true }).click();
          await page.getByRole("tabpanel").waitFor();
        },
      },
    ]),
  ),
  ...palettePreviewScenes,
  ...notificationHonestyScenes,
  ...calendarNoticeScenes,
};
