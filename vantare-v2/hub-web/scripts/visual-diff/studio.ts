import assert from "node:assert/strict";
import { writeFile } from "node:fs/promises";
import { join } from "node:path";
import { studioText } from "../../src/renderer/i18n/studio.ts";
import type { VisualScene } from "./scenes.ts";
export const studioScenes: Record<string, VisualScene> = {
  "studio-base": {
    mock: "studio-base",
    async prepare(page) {
      await page
        .getByRole("button", {
          name: /^(Studio|Overlays Studio)$/,
          exact: true,
        })
        .click();
      await page
        .getByRole("heading", { name: /^Standings(?: 1)?$/, exact: true })
        .waitFor();
      const sidebar = page.locator(".v-sidebar");
      if (
        !(await sidebar.evaluate((node) =>
          node.classList.contains("v-sidebar--collapsed"),
        ))
      )
        await page.keyboard.press("Control+b");
    },
  },
};

studioScenes["studio-conservados"] = {
  mock: "studio-conservados",
  async prepare(page) {
    await studioScenes["studio-base"].prepare(page);
    const warning = page.getByText(studioText.conservedWidgets, {
      exact: true,
    });
    await warning.waitFor();
    assert.equal(await warning.count(), 1);
    assert.equal(await page.locator('[data-widget^="conserved-"]').count(), 2);
    const colors = await warning.evaluate((node) => {
      const backgrounds = [];
      for (
        let parent: Element | null = node;
        parent;
        parent = parent.parentElement
      )
        backgrounds.push({
          className: parent.className,
          color: getComputedStyle(parent).backgroundColor,
          image: getComputedStyle(parent).backgroundImage,
        });
      return {
        text: node.textContent,
        foreground: getComputedStyle(node).color,
        wash: getComputedStyle(node).getPropertyValue("--wash"),
        backgrounds,
      };
    });
    const output = process.argv.indexOf("--output");
    if (output >= 0) {
      const scheme = await page.evaluate(
        () => document.documentElement.dataset.scheme,
      );
      assert.ok(scheme);
      await writeFile(
        join(
          process.argv[output + 1],
          scheme,
          "studio-conservados",
          "notice-colors.json",
        ),
        JSON.stringify(colors, null, 2),
      );
    }
  },
};

studioScenes["studio-catalogo-teclado"] = {
  mock: "studio-base",
  async prepare(page) {
    await studioScenes["studio-base"].prepare(page);
    await page.getByRole("button", { name: "Añadir", exact: true }).click();
    await page
      .getByRole("searchbox", { name: "Buscar widget", exact: true })
      .waitFor();
    const groups = page.locator(".v-studio-catalog-grid");
    const index = await groups.evaluateAll((nodes) =>
      nodes.findIndex(
        (node) =>
          node.querySelectorAll("[data-kind]:not(:disabled)").length >= 4,
      ),
    );
    assert.ok(index >= 0, "Missing populated catalog group");
    const buttons = groups.nth(index).locator("[data-kind]:not(:disabled)");
    for (let count = 0; count < 80; count++) {
      if (
        await buttons
          .first()
          .evaluate((node) => node === document.activeElement)
      )
        break;
      await page.keyboard.press("Tab");
    }
    assert.equal(
      await buttons.first().evaluate((node) => node === document.activeElement),
      true,
    );
    const columns = await groups
      .nth(index)
      .evaluate(
        (node) =>
          getComputedStyle(node)
            .gridTemplateColumns.split(/\s+/)
            .filter(Boolean).length,
      );
    await page.keyboard.press("ArrowDown");
    assert.equal(
      await buttons
        .nth(columns)
        .evaluate((node) => node === document.activeElement),
      true,
    );
  },
};

studioScenes["studio-ayuda-teclado"] = {
  mock: "studio-base",
  async prepare(page) {
    await studioScenes["studio-base"].prepare(page);
    const hint = page.getByRole("group", {
      name: "Pronto podrás mover y cambiar el tamaño de los overlays sobre el juego.",
      exact: true,
    });
    for (let index = 0; index < 80; index++) {
      if (await hint.evaluate((node) => document.activeElement === node)) break;
      await page.keyboard.press("Tab");
    }
    assert.equal(
      await hint.evaluate((node) => document.activeElement === node),
      true,
    );
    await page
      .getByRole("tooltip")
      .filter({ hasText: "Pronto podrás mover" })
      .waitFor();
    assert.equal(
      await page
        .getByRole("button", { name: "Colocar en pantalla", exact: true })
        .isDisabled(),
      true,
    );
  },
};

for (const scene of [
  "studio-vacio",
  "studio-oculto",
  "studio-error",
  "studio-protegido",
  "studio-mostrando",
  "studio-pro-bloqueado",
]) {
  studioScenes[scene] = {
    mock: scene,
    async prepare(page) {
      await page
        .getByRole("button", {
          name: /^(Studio|Overlays Studio)$/,
          exact: true,
        })
        .click();
      await page
        .getByRole("heading", { name: "OVERLAYS STUDIO", exact: true })
        .waitFor();
    },
  };
}
studioScenes["studio-catalogo"] = {
  mock: "studio-base",
  async prepare(page) {
    await studioScenes["studio-base"].prepare(page);
    await page.getByRole("button", { name: "Añadir", exact: true }).click();
    await page
      .getByRole("searchbox", { name: "Buscar widget", exact: true })
      .waitFor();
  },
};
studioScenes["studio-en-pista"] = {
  mock: "studio-base",
  async prepare(page) {
    await studioScenes["studio-base"].prepare(page);
    await page.getByRole("tab", { name: "En pista", exact: true }).click();
    await page.getByRole("switch", { name: "Visible", exact: true }).waitFor();
  },
};

// The 10b gallery matrix reuses the same closed mock data, without new wire methods.
for (const count of [4, 30]) {
  for (const collapsed of [false, true]) {
    studioScenes[
      `studio-galeria-${count}-${collapsed ? "cerrado" : "abierto"}`
    ] = {
      mock: count === 4 ? "studio-base" : "studio-muchos",
      async prepare(page) {
        await studioScenes["studio-base"].prepare(page);
        const toggle = page.getByRole("button", {
          name: "Mostrar u ocultar la columna de ayuda",
          exact: true,
        });
        if ((await toggle.getAttribute("aria-expanded")) !== String(!collapsed))
          await toggle.click();
        if (collapsed) {
          await page.getByRole("button", { name: /^Añadir widget/ }).click();
          const search = page.getByRole("searchbox", {
            name: "Buscar widget",
            exact: true,
          });
          await search.waitFor();
          assert.equal(
            await search.evaluate((node) => node === document.activeElement),
            true,
            "Add must focus the reopened catalog",
          );
          await page.locator(".v-studio-overlay-select").first().click();
          await page
            .getByRole("heading", { name: /^Standings(?: 1)?$/, exact: true })
            .waitFor();
          await toggle.click();
        }
        await page.evaluate(
          () =>
            new Promise<void>((resolve) =>
              requestAnimationFrame(() => resolve()),
            ),
        );
        const previewChecks = await page
          .locator(".v-widget-preview")
          .evaluateAll((nodes) =>
            nodes.map((node) => {
              const image = node.querySelector<SVGElement>(
                'svg[data-fallback="true"]',
              );
              const css = getComputedStyle(node);
              const usefulHeight =
                node.clientHeight -
                parseFloat(css.paddingTop) -
                parseFloat(css.paddingBottom);
              return (
                !image ||
                image.getBoundingClientRect().height >= usefulHeight * 0.6
              );
            }),
          );
        assert.ok(
          previewChecks.every(Boolean),
          "SVG fallback must occupy at least 60% of useful height",
        );
        const borders = await page
          .locator(".v-studio-obs-button,.v-studio-edit-button")
          .evaluateAll((nodes) =>
            nodes.map((node) => getComputedStyle(node).borderTopWidth),
          );
        assert.deepEqual(borders, ["1px", "1px"]);
        const cards = page.locator(".v-studio-overlay");
        await cards.first().waitFor();
        if ((await cards.count()) !== count)
          throw new Error("Studio QA instance count differs");
        if (
          collapsed &&
          (await page
            .getByRole("complementary", { name: "Inspector de widgets" })
            .count())
        )
          throw new Error("Collapsed Studio inspector is still mounted");
      },
    };
  }
}

for (const mock of [
  "studio-muchos",
  "studio-pocos",
  "studio-bloqueado",
  "studio-miniatura-ausente",
]) {
  studioScenes[mock] = {
    mock,
    async prepare(page) {
      await studioScenes["studio-base"].prepare(page);
      await page.locator(".v-studio-grid").waitFor();
    },
  };
}

for (const count of [4, 30]) {
  for (const collapsed of [false, true]) {
    const base = `studio-galeria-${count}-${collapsed ? "cerrado" : "abierto"}`;
    studioScenes[`${base}-sidebar`] = {
      mock: count === 4 ? "studio-base" : "studio-muchos",
      async prepare(page) {
        await studioScenes[base].prepare(page);
        await page.keyboard.press("Control+b");
        await page
          .locator(".v-sidebar--collapsed")
          .waitFor({ state: "detached" });
        assert.equal(
          await page
            .locator(".v-sidebar")
            .evaluate((node) => node.getBoundingClientRect().width),
          272,
        );
      },
    };
  }
}

studioScenes["studio-eliminado"] = {
  mock: "studio-base",
  async prepare(page) {
    await studioScenes["studio-base"].prepare(page);
    const card = page.getByRole("button", { name: "Delta", exact: true });
    await card.focus();
    await page.keyboard.press("Delete");
    const dialog = page.getByRole("dialog", {
      name: "Eliminar widget",
      exact: true,
    });
    await dialog
      .getByRole("button", { name: "Eliminar widget", exact: true })
      .click();
    await dialog.waitFor({ state: "hidden" });
    await page.getByText("Delta eliminado", { exact: true }).waitFor();
    await page
      .getByRole("heading", { name: "Standings", exact: true })
      .waitFor();
    assert.equal(
      await page
        .getByRole("button", { name: "Deshacer", exact: true })
        .isEnabled(),
      true,
    );
  },
};

// Common Appearance controls; the image is deliberately a static illustration.
studioScenes["studio-apariencia"] = {
  mock: "studio-base",
  async prepare(page) {
    await studioScenes["studio-base"].prepare(page);
    await page.getByRole("tab", { name: "Apariencia", exact: true }).click();
    await page.getByRole("combobox", { name: "Look", exact: true }).waitFor();
    await page
      .getByText(
        "Solo lectura. Cambiar la marca está pendiente de la decisión sobre licencias.",
        { exact: true },
      )
      .waitFor();
  },
};

studioScenes["studio-a-ilustraciones"] = {
  mock: "studio-base",
  async prepare(page) {
    await studioScenes["studio-base"].prepare(page);
    await page.getByRole("button", { name: "Delta", exact: true }).click();
    await page.getByRole("tab", { name: "Apariencia", exact: true }).click();
    await page
      .getByRole("combobox", { name: "Formato Delta", exact: true })
      .click();
    await page.getByRole("option", { name: "Barra", exact: true }).click();
    await page.getByRole("tab", { name: "Apariencia", exact: true }).click();
  },
};

studioScenes["studio-fondo-delta"] = {
  mock: "studio-base",
  async prepare(page) {
    await studioScenes["studio-base"].prepare(page);
    await page.getByRole("button", { name: "Delta", exact: true }).click();
    await page.getByRole("tab", { name: "Apariencia", exact: true }).click();
    await page
      .getByRole("switch", { name: "Fondo transparente", exact: true })
      .waitFor();
  },
};

studioScenes["studio-formato-delta"] = {
  mock: "studio-base",
  async prepare(page) {
    await studioScenes["studio-base"].prepare(page);
    await page.getByRole("button", { name: "Delta", exact: true }).click();
    await page.getByRole("tab", { name: "Apariencia", exact: true }).click();
    await page
      .getByRole("combobox", { name: "Formato Delta", exact: true })
      .click();
    await page.getByRole("option", { name: "Ampliado", exact: true }).click();
    await page
      .getByRole("switch", { name: "Barra de diferencia", exact: true })
      .waitFor();
    // Global Ctrl+B intentionally ignores events from a combobox.
    await page.getByRole("tab", { name: "Apariencia", exact: true }).click();
  },
};

studioScenes["studio-formato-fuel"] = {
  mock: "studio-base",
  async prepare(page) {
    await studioScenes["studio-base"].prepare(page);
    await page
      .getByRole("button", { name: "Fuel y stint", exact: true })
      .click();
    await page.getByRole("tab", { name: "Apariencia", exact: true }).click();
    await page
      .getByRole("combobox", { name: "Formato Fuel y stint", exact: true })
      .waitFor();
  },
};

for (const [scene, widget] of [
  ["studio-diseno-standings", "Standings"],
  ["studio-diseno-delta", "Delta"],
] as const) {
  studioScenes[scene] = {
    mock: "studio-base",
    async prepare(page) {
      await studioScenes["studio-base"].prepare(page);
      await page.getByRole("button", { name: widget, exact: true }).click();
      await page.getByRole("tab", { name: "Apariencia", exact: true }).click();
      await page.getByRole("combobox", { name: "Look", exact: true }).click();
      await page
        .getByRole("option", { name: "Eficiencia", exact: true })
        .click();
      await page
        .getByRole("combobox", { name: "Diseño", exact: true })
        .waitFor();
      // Global Ctrl+B intentionally ignores events from a combobox.
      await page.getByRole("tab", { name: "Apariencia", exact: true }).click();
    },
  };
}

studioScenes["studio-a-estructura"] = {
  mock: "studio-base",
  async prepare(page) {
    await studioScenes["studio-base"].prepare(page);
    await page
      .getByRole("button", { name: /^Relative (?:Visible|Oculto)/ })
      .click();
    await page.getByRole("switch", { name: "Visible", exact: true }).click();
    await page.getByRole("button", { name: /^Relative Oculto/ }).waitFor();
    await page
      .getByRole("button", { name: /^Fuel y stint (?:Visible|Oculto)/ })
      .click();
    for (const name of ["Mostrar en práctica", "Mostrar en qualy"]) {
      const toggle = page.getByRole("switch", { name, exact: true });
      await toggle.click();
      await page
        .getByRole("switch", { name, exact: true, checked: false })
        .waitFor();
      assert.equal(await toggle.getAttribute("aria-checked"), "false");
    }
    await page
      .getByRole("button", { name: /^Delta (?:Visible|Oculto)/ })
      .click();
    const opacity = page.getByRole("slider", { name: "Opacidad", exact: true });
    await opacity.focus();
    for (let value = 99; value >= 85; value--) {
      await page.keyboard.press("ArrowLeft");
      await page
        .getByRole("button", {
          name: new RegExp(`^Delta Visible · ${value} %`),
        })
        .waitFor();
    }
    await page.getByRole("tab", { name: "Apariencia", exact: true }).click();
    await page
      .getByRole("combobox", { name: "Formato Delta", exact: true })
      .click();
    await page.getByRole("option", { name: "Barra", exact: true }).click();
    await page.getByRole("tab", { name: "Apariencia", exact: true }).click();
  },
};

// Appearance cards use the real controls and the same sample layout as the prototype.
studioScenes["studio-a-apariencia"] = {
  mock: "studio-base",
  async prepare(page) {
    await studioScenes["studio-base"].prepare(page);
    await page
      .getByRole("button", { name: /^Relative (?:Visible|Oculto)/ })
      .click();
    await page.getByRole("tab", { name: "En pista", exact: true }).click();
    await page
      .getByRole("switch", { name: "Visible en pista", exact: true })
      .click();
    await page.getByRole("button", { name: /^Relative Oculto/ }).waitFor();
    await page
      .getByRole("button", { name: /^Fuel y stint (?:Visible|Oculto)/ })
      .click();
    await page.getByRole("tab", { name: "En pista", exact: true }).click();
    for (const name of ["Práctica", "Qualy"]) {
      await page.getByRole("button", { name, exact: true }).click();
      await page
        .getByRole("button", { name, exact: true, pressed: false })
        .waitFor();
    }
    await page
      .getByRole("button", { name: /^Delta (?:Visible|Oculto)/ })
      .click();
    await page.getByRole("tab", { name: "En pista", exact: true }).click();
    await page.getByRole("slider", { name: "Opacidad", exact: true }).focus();
    for (let value = 99; value >= 85; value--) {
      await page.keyboard.press("ArrowLeft");
      await page
        .getByRole("button", {
          name: new RegExp(`^Delta Visible · ${value} %`),
        })
        .waitFor();
    }
    await page.getByRole("tab", { name: "Apariencia", exact: true }).click();
    await page.getByRole("radio", { name: "Barra", exact: true }).click();
    await page
      .getByRole("radio", { name: "Barra", exact: true, checked: true })
      .waitFor();
    await page.getByRole("tab", { name: "Apariencia", exact: true }).click();
  },
};
for (const [scene, widget, look] of [
  ["studio-a-tabla", "Standings", "Vantare"],
  ["studio-a-clasico", "Standings", "Eficiencia"],
  ["studio-a-fuel", "Fuel y stint", "Vantare"],
] as const) {
  studioScenes[scene] = {
    mock: "studio-base",
    async prepare(page) {
      await studioScenes["studio-a-apariencia"].prepare(page);
      await page
        .getByRole("button", {
          name: new RegExp(`^${widget} (?:Visible|Oculto)`),
        })
        .click();
      await page.getByRole("radio", { name: look, exact: true }).click();
      await page
        .getByRole("radio", { name: look, exact: true, checked: true })
        .waitFor();
      if (widget === "Fuel y stint") {
        await page
          .getByRole("radio", { name: "Estándar", exact: true })
          .click();
        await page
          .getByRole("radio", { name: "Estándar", exact: true, checked: true })
          .waitFor();
      }
      await page.getByRole("tab", { name: "Apariencia", exact: true }).click();
    },
  };
}

studioScenes["studio-a-pista"] = {
  mock: "studio-base",
  async prepare(page) {
    await studioScenes["studio-a-apariencia"].prepare(page);
    await page.getByRole("tab", { name: "En pista", exact: true }).click();
    await page
      .getByRole("region", { name: "Visibilidad", exact: true })
      .getByText("Visible · 85 %", { exact: true })
      .waitFor();
  },
};
