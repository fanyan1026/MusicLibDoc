import { expect, test } from "./fixtures.mjs";

test.use({ storageState: { cookies: [], origins: [] } });

test("错误密码留在登录页，正确密码进入主界面", async ({ page }) => {
  await page.goto("/login.html");
  const loginButton = page.locator("#go");
  await expect(loginButton).toBeEnabled();

  await page.locator("#pwd").fill("wrong-password");
  await loginButton.click();
  await expect(page.locator("#msg")).toHaveText("账号或密码不正确");
  await expect(page).toHaveURL(/\/login\.html$/);
  await expect(loginButton).toBeEnabled();

  await page.locator("#pwd").fill("e2e-test-password");
  await loginButton.click();
  await expect(page).toHaveURL(/\/$/);
  await expect(page.locator("#btnSettings")).toBeVisible();
  await page.waitForFunction(() => typeof window.MLD?.state !== "undefined" &&
    Array.isArray(window.MLD.state.config?.music_dirs) && window.MLD.state.config.music_dirs.length > 0);
});
