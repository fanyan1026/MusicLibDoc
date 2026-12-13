import { expect, test as base } from "@playwright/test";

export const test = base.extend({
  page: async ({ page }, use) => {
    const pageErrors = [];
    page.on("pageerror", error => pageErrors.push(error.message));
    await use(page);
    expect(pageErrors, "页面不应产生未捕获的 JavaScript 异常").toEqual([]);
  },
});

export { expect };

export async function openHome(page) {
  await page.goto("/");
  await expect(page.locator("#btnSettings")).toBeVisible();
  await page.waitForFunction(() => typeof S !== "undefined" &&
    Array.isArray(S.config?.music_dirs) && S.config.music_dirs.length > 0 && !!S.lib);
}

export async function expectNoHorizontalOverflow(page) {
  const dimensions = await page.evaluate(() => ({
    viewport: window.innerWidth,
    document: document.documentElement.scrollWidth,
    body: document.body.scrollWidth,
  }));
  expect(dimensions.document, "页面不应出现横向溢出").toBeLessThanOrEqual(dimensions.viewport);
  expect(dimensions.body, "body 不应出现横向溢出").toBeLessThanOrEqual(dimensions.viewport);
}
