import { openRoadmap } from "../nav.ts";
import type { VisualScene } from "./scenes.ts";
export const roadmapScenes: Record<string, VisualScene> = {
  "roadmap-publicado": {
    mock: "roadmap-published",
    async prepare(page) {
      await openRoadmap(page);
      await page.locator(".h-news-coming").waitFor();
    },
  },
  "roadmap-base": {
    mock: "roadmap-base",
    async prepare(page) {
      await openRoadmap(page);
      await page.locator(".h-news h1").waitFor();
    },
  },
};
