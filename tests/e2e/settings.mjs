import { expect, expectNoHorizontalOverflow, openHome, test } from "./fixtures.mjs";

test("设置标签可切换，无修改保存正常完成", async ({ page }) => {
  await openHome(page);
  await page.locator("#btnSettings").click();
  await expect(page.locator("#drawer")).toBeVisible();
  const originalDirs = await page.locator("#cfgDirs").inputValue();
  expect(originalDirs.trim()).not.toBe("");

  await page.locator('[data-dtab="appearance"]').click();
  await expect(page.locator('[data-dpanel="appearance"]')).toBeVisible();
  await expect(page.locator("#cfgLang")).toHaveValue("zh-CN");
  await page.locator('[data-dtab="library"]').click();
  await expect(page.locator('[data-dpanel="library"]')).toBeVisible();

  const saved = page.waitForResponse(response =>
    new URL(response.url()).pathname === "/api/config" && response.request().method() === "POST");
  await page.locator("#cfgSave").click();
  const response = await saved;
  expect(response.status()).toBe(200);
  expect(response.request().postDataJSON().music_dirs).toEqual(originalDirs.split("\n").filter(Boolean));
  await expect(page.locator("#drawer")).toBeHidden();
  await expect(page.locator("#toasts")).toContainText("设置已保存");
});

test("设置面板拆分后缓存、自动刮削与通知入口仍可用", async ({ page }) => {
  await openHome(page);
  await page.locator("#btnSettings").click();
  await expect(page.locator("#drawer")).toBeVisible();

  await page.locator('[data-dtab="library"]').click();
  await expect(page.locator("#cacheInfo")).not.toBeEmpty();

  await page.locator('[data-dtab="automation"]').click();
  await expect(page.locator('[data-dpanel="automation"]')).toBeVisible();
  await expect(page.locator("#autoScrapeState")).not.toBeEmpty();

  await page.locator('[data-dtab="notify"]').click();
  await expect(page.locator('[data-dpanel="notify"]')).toBeVisible();
  await expect(page.locator("#btnNotifyTestEmail")).toBeVisible();
  await expect(page.locator("#btnNotifyTestWecom")).toBeVisible();
});

test("390px 窄屏设置抽屉和主要按钮不溢出", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await openHome(page);
  await page.locator("#btnSettings").click();
  await expect(page.locator("#drawer")).toBeVisible();
  await expectNoHorizontalOverflow(page);

  for (const selector of ["#drawerClose", "#cfgSave"]) {
    const box = await page.locator(selector).boundingBox();
    expect(box, `${selector} 应有可见布局`).not.toBeNull();
    expect(box.x, `${selector} 左边界`).toBeGreaterThanOrEqual(0);
    expect(box.x + box.width, `${selector} 右边界`).toBeLessThanOrEqual(390);
  }
  await expect(page.locator("#cfgSave")).toBeInViewport();
});
