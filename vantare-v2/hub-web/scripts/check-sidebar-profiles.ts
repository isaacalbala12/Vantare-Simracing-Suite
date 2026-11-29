import assert from "node:assert/strict";
import type { Page } from "playwright-core";

/**
 * #2632. The sidebar carries more fixed rows than fit at 1280×720.
 *
 * Rules this pins, in Chromium (jsdom cannot measure):
 * - every navigation entry, «MÓDULOS» (Estrategia, Ingeniero) included, stays
 *   complete: the navigation never gives height away and never scrolls;
 * - «PERFILES» is the only scrollable zone and never paints over the footer;
 * - the «hay más» cue is on exactly while the profile list has something left
 *   to scroll and turns off at the end.
 *
 * #2649 adds the cue above: it hangs from the «PERFILES» title while the list
 * has scrolled away from the top, symmetric with the one below. Both are a
 * translucent edge shadow, so the profile under them stays readable even when
 * the cut falls exactly on a row edge.
 *
 * #2645 compacts the navigation and footer rows to 36 px only at window
 * heights of 767 px or less, so that «PERFILES» shows one whole profile at
 * 1280×720. Two more rules pin that:
 * - below the threshold (1280×800, 1440×900) the rows keep their 40 px height;
 * - at 1280×720 at least one profile is whole between the «PERFILES» title and
 *   «Contraer barra», with no clipping ancestor left to shave it.
 */
interface Cue {
  content: string;
  display: string;
  background: string;
}
const painted = (cue: Cue) => cue.content !== "none" && cue.display === "block";
/** Highest alpha among the colours of a computed gradient (1 if opaque). */
function maxAlpha(background: string) {
  const colours = background.match(/rgba?\([^)]*\)|color\([^)]*\)/g) ?? [];
  assert.ok(colours.length > 0, `cue without colours: ${background}`);
  return Math.max(
    ...colours.map((colour) => {
      const alpha = /(?:,|\/)\s*([\d.]+)\s*\)$/.exec(colour);
      if (colour.startsWith("rgb(") && !colour.includes("/")) return 1;
      return alpha ? Number(alpha[1]) : 1;
    }),
  );
}
export async function checkSidebarProfiles(page: Page, base: string) {
  const viewport = page.viewportSize();
  try {
    for (const [width, height] of [
      [1440, 900],
      [1280, 800],
      [1280, 720],
    ]) {
      await page.setViewportSize({ width, height });
      await page.goto(`${base}?escena=visual-dark:launcher-base`);
      const sidebar = page.locator(".v-sidebar");
      if (
        (await sidebar.evaluate((node) =>
          node.classList.contains("v-sidebar--collapsed"),
        )) === true
      )
        await page
          .getByRole("button", {
            name: /^(Contraer o ampliar navegación|Contraer barra)$/,
            exact: true,
          })
          .first()
          .click();
      // Profiles only load while the sidebar is expanded; navigate afterwards.
      await page.locator(".v-sidebar-profiles").waitFor({ state: "attached" });
      await page.getByRole("button", { name: /^Launcher(, ?\d+)?$/ }).click();
      await page.locator(".v-launcher-page").waitFor({ state: "attached" });
      await page.evaluate(async () => {
        await document.fonts.ready;
        await new Promise<void>((done) =>
          requestAnimationFrame(() => requestAnimationFrame(() => done())),
        );
      });

      const measure = () =>
        page.evaluate(() => {
          const sidebar = document.querySelector<HTMLElement>(".v-sidebar");
          const footer =
            document.querySelector<HTMLElement>(".v-sidebar-footer");
          const section = document.querySelector<HTMLElement>(
            ".v-sidebar-profiles",
          );
          const list = document.querySelector<HTMLElement>(
            ".v-sidebar-profile-list",
          );
          const title = section?.querySelector<HTMLElement>(".v-nav-heading");
          if (!sidebar || !footer || !section || !list || !title)
            throw new Error("Sidebar profiles missing");
          /** Height of `node` that survives every clipping ancestor. */
          const visibleHeight = (node: HTMLElement) => {
            const rect = node.getBoundingClientRect();
            let top = rect.top;
            let bottom = rect.bottom;
            for (
              let parent = node.parentElement;
              parent && parent !== sidebar;
              parent = parent.parentElement
            ) {
              const style = getComputedStyle(parent);
              if (
                style.overflowY === "visible" &&
                style.overflowX === "visible"
              )
                continue;
              const bounds = parent.getBoundingClientRect();
              top = Math.max(top, bounds.top);
              bottom = Math.min(bottom, bounds.bottom);
            }
            return Math.max(0, bottom - top);
          };
          const box = (node: Element) => {
            const rect = node.getBoundingClientRect();
            return {
              top: Math.round(rect.top * 10) / 10,
              bottom: Math.round(rect.bottom * 10) / 10,
              height: Math.round(rect.height * 10) / 10,
            };
          };
          const scrolls = (node: HTMLElement) => {
            const style = getComputedStyle(node);
            return (
              (style.overflowY === "auto" || style.overflowY === "scroll") &&
              node.scrollHeight > node.clientHeight + 1
            );
          };
          const nav = [
            ...document.querySelectorAll<HTMLElement>(
              ".v-nav-group button[data-nav]",
            ),
          ];
          const rows = [
            ...document.querySelectorAll<HTMLElement>(".v-sidebar-profile"),
          ];
          const footerRows = [
            ...document.querySelectorAll<HTMLElement>(
              ".v-sidebar-expanded-footer .v-sidebar-footer-row",
            ),
          ];
          const palette = document.querySelector<HTMLElement>(
            ".v-sidebar-expanded-footer .v-sidebar-palette",
          );
          return {
            sidebar: box(sidebar),
            footer: box(footer),
            section: box(section),
            title: box(title),
            list: {
              ...box(list),
              clientHeight: list.clientHeight,
              scrollHeight: list.scrollHeight,
              scrollTop: list.scrollTop,
            },
            nav: nav.map((node) => ({
              label: node.textContent?.replace(/\s+/g, " ").trim() ?? "",
              ...box(node),
              visible: Math.round(visibleHeight(node) * 10) / 10,
            })),
            rows: rows.map((node) => ({
              label: node.textContent?.replace(/\s+/g, " ").trim() ?? "",
              ...box(node),
              visible: Math.round(visibleHeight(node) * 10) / 10,
            })),
            footerRows: footerRows.map((node) => ({
              label: node.textContent?.replace(/\s+/g, " ").trim() ?? "",
              ...box(node),
            })),
            palette: palette ? box(palette) : null,
            scrollers: [...sidebar.querySelectorAll<HTMLElement>("*")]
              .filter(scrolls)
              .map((node) => (node.getAttribute("class") ?? "").slice(0, 40)),
            more: section.dataset.more === "true",
            above: section.dataset.moreAbove === "true",
            cue: (() => {
              const style = getComputedStyle(section, "::after");
              return {
                content: style.content,
                display: style.display,
                background: style.backgroundImage,
              };
            })(),
            topCue: (() => {
              const style = getComputedStyle(title, "::after");
              return {
                content: style.content,
                display: style.display,
                background: style.backgroundImage,
              };
            })(),
          };
        });

      const at = `${width}×${height}`;
      const first = await measure();
      assert.equal(
        (await page.locator(".v-sidebar-profile").count()) > 0,
        true,
        `Positive control: sidebar profiles must exist at ${at}`,
      );
      assert.ok(
        first.nav.length >= 8,
        `Positive control: the navigation must list every section at ${at}`,
      );
      for (const label of ["Estrategia", "Ingeniero"])
        assert.ok(
          first.nav.some((item) => item.label.startsWith(label)),
          `Positive control: «${label}» must be in the navigation at ${at}`,
        );

      const lastNav = first.nav.at(-1);
      assert.ok(lastNav, `Positive control: navigation entries at ${at}`);
      // (a) Navigation stays complete: no entry clipped, out of the sidebar or
      // under the footer, at any size.
      assert.equal(
        first.section.top >= lastNav.bottom - 0.5,
        true,
        `${at}: «PERFILES» must start below the whole navigation`,
      );
      for (const item of first.nav) {
        assert.equal(
          item.visible,
          item.height,
          `${at}: navigation entry «${item.label}» is clipped (${item.visible} of ${item.height} px)`,
        );
        assert.ok(
          item.top >= first.sidebar.top - 0.5 &&
            item.bottom <= first.sidebar.bottom + 0.5,
          `${at}: navigation entry «${item.label}» leaves the sidebar`,
        );
        assert.ok(
          item.bottom <= first.footer.top + 0.5,
          `${at}: navigation entry «${item.label}» runs into the footer`,
        );
      }

      // (b) Only the profile list scrolls, and it never paints over the footer.
      for (const scroller of first.scrollers)
        assert.ok(
          scroller.includes("v-sidebar-profile-list"),
          `${at}: only the profile list may scroll inside the sidebar, found «${scroller}»`,
        );
      assert.ok(
        first.list.bottom <= first.footer.top + 0.5,
        `${at}: the profile list reaches into the footer (${first.list.bottom} > ${first.footer.top})`,
      );
      // (a2) #2645: the compact rows belong to `max-height: 767px` only, so the
      // sizes above the threshold must keep the 40 px rows of the expanded bar.
      if (height > 767) {
        assert.ok(
          first.footerRows.length >= 2,
          `Positive control: footer rows (Contraer barra, Ajustes) at ${at}`,
        );
        for (const item of first.nav)
          assert.equal(
            item.height,
            40,
            `${at}: navigation entry «${item.label}» must keep the 40 px row above 767 px (${item.height} px)`,
          );
        for (const row of first.footerRows)
          assert.equal(
            row.height,
            40,
            `${at}: footer row «${row.label}» must keep the 40 px row above 767 px (${row.height} px)`,
          );
        assert.equal(
          first.palette?.height,
          40,
          `${at}: the themes selector must keep its 40 px row above 767 px (${first.palette?.height} px)`,
        );
      }

      const rowHeight = first.rows[0]?.height ?? 0;
      // #2645: «PERFILES» must show at least one whole profile at every size,
      // 1280×720 included: the row between the «PERFILES» title and «Contraer
      // barra», with no clipping ancestor shaving it.
      const wholeRows = first.rows.filter(
        (row) => Math.abs(row.visible - row.height) <= 0.5,
      );
      assert.ok(
        wholeRows.length >= 1,
        `${at}: «PERFILES» must show at least one whole profile (${wholeRows.length} of ${first.rows.length}; list ${first.list.clientHeight} px, row ${rowHeight} px)`,
      );
      for (const row of wholeRows) {
        assert.ok(
          row.top >= first.title.bottom - 0.5,
          `${at}: the whole profile «${row.label}» starts above the «PERFILES» title`,
        );
        assert.ok(
          row.bottom <= first.footer.top + 0.5,
          `${at}: the whole profile «${row.label}» runs into the footer`,
        );
      }
      // Whenever the lane has room for a row, the first profile is whole.
      const wholeRowsFit = first.list.clientHeight >= rowHeight - 0.5;
      if (wholeRowsFit)
        assert.equal(
          first.rows[0].visible,
          rowHeight,
          `${at}: the first profile must be whole at rest (${first.rows[0].visible} of ${rowHeight} px)`,
        );

      // (c) The «hay más» cue is on exactly while there is more to scroll.
      const overflowing = first.list.scrollHeight > first.list.clientHeight + 1;
      assert.equal(
        first.more,
        overflowing,
        `${at}: the profile cue must match the overflow (${first.more} with ${first.list.scrollHeight}/${first.list.clientHeight})`,
      );
      const cuePainted =
        first.cue.content !== "none" && first.cue.display === "block";
      assert.equal(
        cuePainted,
        overflowing,
        `${at}: the profile cue gradient must be painted only with overflow (${first.cue.display}/${first.cue.content})`,
      );

      // #2649: at rest nothing is above, so the top cue is off.
      assert.equal(first.above, false, `${at}: no cue above at rest`);
      assert.equal(
        painted(first.topCue),
        false,
        `${at}: the top cue must not be painted at rest`,
      );
      for (const [name, cue] of [
        ["below", first.cue],
        ["above", first.topCue],
      ] as const)
        assert.ok(
          maxAlpha(cue.background) <= 0.25,
          `${at}: the cue ${name} must stay translucent so the profile under it is readable (${cue.background})`,
        );

      if (overflowing) {
        // Half way: something on both sides, both cues on.
        await page.evaluate(() => {
          const list = document.querySelector<HTMLElement>(
            ".v-sidebar-profile-list",
          );
          if (list)
            list.scrollTop = Math.round(
              (list.scrollHeight - list.clientHeight) / 2,
            );
        });
        await page.waitForFunction(
          () =>
            document.querySelector<HTMLElement>(".v-sidebar-profiles")?.dataset
              .moreAbove === "true",
        );
        const middle = await measure();
        assert.equal(middle.more, true, `${at}: cue below half way`);
        assert.equal(
          painted(middle.cue),
          true,
          `${at}: gradient below half way`,
        );
        assert.equal(
          painted(middle.topCue),
          true,
          `${at}: gradient above half way`,
        );
        await page.evaluate(() => {
          const list = document.querySelector<HTMLElement>(
            ".v-sidebar-profile-list",
          );
          if (list) list.scrollTop = list.scrollHeight;
        });
        await page.waitForFunction(() => {
          const section = document.querySelector<HTMLElement>(
            ".v-sidebar-profiles",
          );
          return section?.dataset.more !== "true";
        });
        const end = await measure();
        assert.equal(
          end.more,
          false,
          `${at}: the profile cue must disappear once the list ends`,
        );
        assert.equal(
          end.cue.content !== "none" && end.cue.display === "block",
          false,
          `${at}: the cue gradient must disappear once the list ends`,
        );
        // #2649: at the end the first profile sits cut under «PERFILES»: the
        // cue above says so.
        assert.equal(end.above, true, `${at}: cue above at the end`);
        assert.equal(
          painted(end.topCue),
          true,
          `${at}: the top cue must be painted at the end of the list`,
        );
        if (wholeRowsFit)
          assert.equal(
            end.rows.at(-1)?.visible,
            rowHeight,
            `${at}: the last profile must be whole at the end of the list`,
          );
      }
    }
  } finally {
    if (viewport) await page.setViewportSize(viewport);
  }
}
