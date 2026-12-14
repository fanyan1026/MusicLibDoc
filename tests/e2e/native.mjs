import { expect, test } from "./fixtures.mjs";
import { assertNamespaces } from "./ns-check.mjs";

// 原生 ES module 形态（web/native.html）：每段一个真模块、靠 import 图加载。
// 它和拼接产物 app.js 并存，这条用例就是「切 module 之后主流程还能不能跑」的实测。
test("原生 ES module 形态：登录态下主界面、设置抽屉与关闭都可用", async ({ page }) => {
  await page.goto("/native.html");
  await expect(page.locator("#btnSettings")).toBeVisible();

  // 模块图真的把状态层建起来了：state.config 有曲库目录，lib 已加载
  await page.waitForFunction(() =>
    typeof window.MLD?.state !== "undefined" &&
    Array.isArray(window.MLD.state.config?.music_dirs) &&
    window.MLD.state.config.music_dirs.length > 0 &&
    !!window.MLD.state.lib);

  // 入口段 99-boot 确实跑过：主视图的选择区渲染出来了
  await expect(page.locator("#filterChips .menu-tab").first()).toBeVisible();

  // 和拼接产物共用同一份命名空间清单：每段的 @export 都必须真的挂到 MLD 上
  await assertNamespaces(page);

  await page.locator("#btnSettings").click();
  await expect(page.locator("#drawer")).toBeVisible();
  await expect(page.locator("#cfgDirs")).not.toBeEmpty();
  await page.locator('[data-dtab="appearance"]').click();
  await expect(page.locator('[data-dpanel="appearance"]')).toBeVisible();
  await page.locator("#drawerClose").click();
  await expect(page.locator("#drawer")).toBeHidden();
});
