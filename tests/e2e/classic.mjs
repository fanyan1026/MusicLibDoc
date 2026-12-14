import { expect, test } from "./fixtures.mjs";
import { assertNamespaces } from "./ns-check.mjs";

// 拼接产物形态（/classic.html）：默认入口已经切到原生 ESM，这条页面保留作
// 回滚与对照，确保 app.js 这条老路径不会因为在别处改动而悄悄烂掉。
test("拼接产物形态：classic 页面主界面与命名空间清单同样可用", async ({ page }) => {
  await page.goto("/classic.html");
  await expect(page.locator("#btnSettings")).toBeVisible();

  await page.waitForFunction(() =>
    typeof window.MLD?.state !== "undefined" &&
    Array.isArray(window.MLD.state.config?.music_dirs) &&
    window.MLD.state.config.music_dirs.length > 0 &&
    !!window.MLD.state.lib);

  await expect(page.locator("#filterChips .menu-tab").first()).toBeVisible();
  await assertNamespaces(page);

  // 拼接形态里命令表、启动注册表都是点号形态；原生形态的模块必须能被它驱动
  await expect(page.locator("#drawer")).toBeHidden();
  await page.locator("#btnSettings").click();
  await expect(page.locator("#drawer")).toBeVisible();
  await page.locator("#drawerClose").click();
  await expect(page.locator("#drawer")).toBeHidden();
});
